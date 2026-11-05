package diagnostics

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestWriterReservesCompleteTruncationMarker(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "diagnostics.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	const limit = 300
	w := newWriter(f, limit)
	// The first record leaves exactly the reserved marker's bytes available
	payload := strings.Repeat("x", limit-len(w.marker)-3)
	if err := w.Append(payload); err != nil {
		t.Fatal(err)
	}
	if err := w.Append(map[string]string{"type": "sample"}); !errors.Is(err, ErrCapped) {
		t.Fatalf("cap error = %v", err)
	}
	if err := w.Append("ignored"); !errors.Is(err, ErrCapped) {
		t.Fatalf("repeated cap error = %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != limit || w.Status().BytesWritten != limit || !w.Status().Capped {
		t.Fatalf("size/status = %d/%+v", len(data), w.Status())
	}
	lines := validLines(t, data)
	if len(lines) != 2 || !bytes.Equal(lines[1], bytes.TrimSuffix(w.marker, []byte{'\n'})) {
		t.Fatalf("records = %q", lines)
	}
}

func TestWriterRejectsOversizeAndInvalidRecordsWithoutLosingOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics.jsonl")
	w, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Append(strings.Repeat("x", MaxRecordBytes)); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("oversize error = %v", err)
	}
	if err := w.Append(make(chan int)); err == nil {
		t.Fatal("unencodable record accepted")
	}
	if err := w.Append(map[string]int{"zero": 0}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if lines := validLines(t, data); len(lines) != 1 {
		t.Fatalf("record count = %d", len(lines))
	}
}

type failingFile struct {
	*os.File
	fail bool
}

func (f *failingFile) Write(data []byte) (int, error) {
	if !f.fail {
		return f.File.Write(data)
	}
	n, err := f.File.Write(data[:min(5, len(data))])
	return n, errors.Join(err, io.ErrClosedPipe)
}

func TestWriterRollsBackPartialIOFailure(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "diagnostics.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	broken := &failingFile{File: f}
	w := newWriter(broken, MaxBytes)
	if err := w.Append(map[string]string{"type": "header"}); err != nil {
		t.Fatal(err)
	}
	before := w.Status().BytesWritten
	broken.fail = true
	if err := w.Append(map[string]string{"type": "sample"}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write error = %v", err)
	}
	if err := w.Append("later"); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("sticky error = %v", err)
	}
	if err := w.Close(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("close error = %v", err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(data)) != before || w.Status().BytesWritten != before || w.Status().Error == "" {
		t.Fatalf("size/status = %d/%+v", len(data), w.Status())
	}
	if lines := validLines(t, data); len(lines) != 1 {
		t.Fatalf("partial record retained: %q", data)
	}
}

func TestOpenPreservesExistingRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics.jsonl")
	if err := os.WriteFile(path, []byte("existing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w, err := Open(path); err == nil {
		w.Close()
		t.Fatal("existing run overwritten")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "existing\n" {
		t.Fatalf("existing output = %q, %v", data, err)
	}
}

func TestWriterConcurrentAppendsStayValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics.jsonl")
	w, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 20 {
				if err := w.Append(map[string]int{"worker": i, "sample": j}); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if count := len(validLines(t, data)); count != 160 {
		t.Fatalf("record count = %d", count)
	}
}

func validLines(t *testing.T, data []byte) [][]byte {
	t.Helper()
	if len(data) == 0 || data[len(data)-1] != '\n' {
		t.Fatalf("missing final newline: %q", data)
	}
	lines := bytes.Split(data[:len(data)-1], []byte{'\n'})
	for _, line := range lines {
		if !json.Valid(line) {
			t.Fatalf("invalid json record: %q", line)
		}
	}
	return lines
}
