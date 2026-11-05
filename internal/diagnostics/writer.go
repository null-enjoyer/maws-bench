// Package diagnostics collects bounded external benchmark observations
package diagnostics

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

// MaxBytes is the decimal byte limit for one run's diagnostics file
const MaxBytes int64 = 250_000_000

// MaxRecordBytes limits each encoded observation
const MaxRecordBytes = 64 * 1024

var (
	// ErrCapped means the final truncation marker has been written
	ErrCapped = errors.New("diagnostics byte limit reached")
	// ErrRecordTooLarge means a record exceeds MaxRecordBytes
	ErrRecordTooLarge = errors.New("diagnostics record too large")
)

type recordFile interface {
	Write([]byte) (int, error)
	Truncate(int64) error
	Seek(int64, int) (int64, error)
	Close() error
}

// Writer appends complete records and reserves space for a truncation marker
type Writer struct {
	mu     sync.Mutex
	file   recordFile
	limit  int64
	marker []byte
	bytes  int64
	capped bool
	closed bool
	err    error
}

// WriterStatus describes persisted output and collection failures
type WriterStatus struct {
	BytesWritten int64  `json:"bytes_written"`
	Capped       bool   `json:"capped"`
	Error        string `json:"error,omitempty"`
}

// Open creates a diagnostics file without overwriting an existing run
func Open(path string) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open diagnostics: %w", err)
	}
	return newWriter(f, MaxBytes), nil
}

func newWriter(f recordFile, limit int64) *Writer {
	marker := []byte(fmt.Sprintf("{\"type\":\"diagnostics_truncated\",\"limit_bytes\":%d,\"reason\":\"byte_limit\"}\n", limit))
	return &Writer{file: f, limit: limit, marker: marker}
}

// Append encodes and writes one record, or writes the final marker if it cannot fit
func (w *Writer) Append(record any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return w.err
	}
	if w.closed {
		return os.ErrClosed
	}
	if w.capped {
		return ErrCapped
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode diagnostics: %w", err)
	}
	if len(encoded)+1 > MaxRecordBytes {
		return ErrRecordTooLarge
	}
	if int64(len(encoded)+1) > w.limit-int64(len(w.marker))-w.bytes {
		if err := w.writeRecord(w.marker); err != nil {
			return err
		}
		w.capped = true
		return ErrCapped
	}
	return w.writeRecord(append(encoded, '\n'))
}

func (w *Writer) writeRecord(record []byte) error {
	written := 0
	for written < len(record) {
		n, err := w.file.Write(record[written:])
		written += n
		if err == nil && n == 0 {
			err = io.ErrShortWrite
		}
		if err != nil {
			truncateErr := w.file.Truncate(w.bytes)
			_, seekErr := w.file.Seek(w.bytes, io.SeekStart)
			w.err = fmt.Errorf("write diagnostics: %w", errors.Join(err, truncateErr, seekErr))
			return w.err
		}
	}
	w.bytes += int64(written)
	return nil
}

// Status returns a consistent output status without reading the file
func (w *Writer) Status() WriterStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := WriterStatus{BytesWritten: w.bytes, Capped: w.capped}
	if w.err != nil {
		s.Error = w.err.Error()
	}
	return s
}

// Close closes the file and returns any earlier write failure
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.closed = true
		w.err = errors.Join(w.err, w.file.Close())
	}
	return w.err
}
