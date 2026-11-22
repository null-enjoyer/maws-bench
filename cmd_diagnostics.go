package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/diagnostics"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

const diagnosticsInterval = 10 * time.Second

type diagnosticsArchive struct {
	Enabled    bool   `json:"enabled"`
	File       string `json:"file,omitempty"`
	LimitBytes int64  `json:"limit_bytes"`
	Interval   string `json:"interval"`
	ProcessFDs string `json:"process_fds"`
	Cleanup    string `json:"cleanup"`
}

func archiveDiagnostics(enabled bool) diagnosticsArchive {
	d := diagnosticsArchive{Enabled: enabled, LimitBytes: diagnostics.MaxBytes, Interval: diagnosticsInterval.String(),
		ProcessFDs: "lifecycle boundaries only", Cleanup: "churn duration >= 1m, after clients join"}
	if enabled {
		d.File = "diagnostics.jsonl"
	}
	return d
}

type diagnosticsState struct {
	Enabled             bool   `json:"enabled"`
	Status              string `json:"status"`
	File                string `json:"file,omitempty"`
	LimitBytes          int64  `json:"limit_bytes"`
	Interval            string `json:"interval"`
	BytesWritten        int64  `json:"bytes_written"`
	Capped              bool   `json:"capped"`
	ReadErrors          int    `json:"read_errors"`
	ExpectedExitMissing int    `json:"expected_exit_missing_reads"`
	Error               string `json:"error,omitempty"`
}

type runDiagnostics struct {
	mu                  sync.Mutex
	writer              *diagnostics.Writer
	path                string
	writeError          string
	readErrors          int
	expectedExitMissing int
	unsupported         bool
	issues              map[runtimeIssueKey]*runtimeIssue
	stopSamples         chan struct{}
	stopOnce            sync.Once
	warned              bool
	closed              bool
}

func openRunDiagnostics(path string, enabled bool) *runDiagnostics {
	if !enabled {
		return nil
	}
	d := &runDiagnostics{path: path, issues: make(map[runtimeIssueKey]*runtimeIssue), stopSamples: make(chan struct{})}
	writer, err := diagnostics.Open(path)
	if err != nil {
		d.writeError = err.Error()
		d.stopCollection()
		d.warnLocked("unavailable: " + err.Error())
	} else {
		d.writer = writer
		ticks, ok := diagnostics.ClockTicksPerSecond()
		config := archiveDiagnostics(true)
		config.File = path
		metadata := struct {
			Type                string             `json:"type"`
			Timestamp           time.Time          `json:"timestamp"`
			Config              diagnosticsArchive `json:"config"`
			TickUnit            string             `json:"cpu_tick_unit"`
			ClockTicksPerSecond *uint64            `json:"clock_ticks_per_second,omitempty"`
			ClockTicksAvailable bool               `json:"clock_ticks_available"`
			CPUTickFields       []string           `json:"cpu_tick_fields"`
			KernelCPUAccounting map[string]string  `json:"kernel_cpu_accounting"`
		}{Type: "diagnostics_start", Timestamp: time.Now().UTC(), Config: config, TickUnit: "ticks", ClockTicksAvailable: ok,
			CPUTickFields: diagnostics.CPUTickFields, KernelCPUAccounting: diagnostics.KernelCPUAccounting()}
		if ok {
			metadata.ClockTicksPerSecond = &ticks
		}
		d.append(metadata)
	}
	return d
}

func (d *runDiagnostics) writable() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.writableLocked()
}

func (d *runDiagnostics) writableLocked() bool {
	return d.writer != nil && !d.closed && d.writeError == "" && !d.writer.Status().Capped
}

func (d *runDiagnostics) append(record any) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.writableLocked() {
		return
	}
	err := d.writer.Append(record)
	if errors.Is(err, diagnostics.ErrCapped) {
		d.stopCollection()
		d.warnLocked(fmt.Sprintf("capped at %d bytes; further samples are disabled", diagnostics.MaxBytes))
	} else if err != nil {
		d.stopCollection()
		d.writeError = err.Error()
		d.warnLocked("write failed: " + err.Error())
	}
}

func (d *runDiagnostics) stopCollection() {
	d.stopOnce.Do(func() { close(d.stopSamples) })
}

func (d *runDiagnostics) warnLocked(message string) {
	if d.warned {
		return
	}
	d.warned = true
	fmt.Fprintf(os.Stderr, "maws-bench: diagnostics %s\n", oneLine(message))
}

func (d *runDiagnostics) close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	d.stopCollection()
	if d.writer != nil {
		if err := d.writer.Close(); err != nil {
			d.writeError = appendReason(d.writeError, err.Error())
			d.warnLocked("close failed: " + err.Error())
		}
	}
}

func (d *runDiagnostics) issue(c result.Cell, phase, reason string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	key := runtimeIssueKey{lib: c.Lib, workload: c.Workload, phase: phase}
	issue := d.issues[key]
	if issue == nil {
		issue = &runtimeIssue{Lib: c.Lib, Workload: c.Workload, Phase: phase}
		d.issues[key] = issue
	}
	issue.Count++
	issue.Reasons = addReasonSample(issue.Reasons, reason)
}

func (d *runDiagnostics) state() (diagnosticsState, []runtimeIssue) {
	s := diagnosticsState{Status: "disabled", LimitBytes: diagnostics.MaxBytes, Interval: diagnosticsInterval.String()}
	if d == nil {
		return s, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s.Enabled, s.Status, s.File = true, "ok", d.path
	s.ReadErrors, s.ExpectedExitMissing, s.Error = d.readErrors, d.expectedExitMissing, d.writeError
	if d.writer != nil {
		written := d.writer.Status()
		s.BytesWritten, s.Capped = written.BytesWritten, written.Capped
		if s.Error == "" {
			s.Error = written.Error
		}
	}
	switch {
	case s.Error != "":
		s.Status = "error"
	case s.Capped:
		s.Status = "capped"
	case d.unsupported:
		s.Status = "unsupported"
	case s.ReadErrors > 0:
		s.Status = "partial"
	}
	issues := make([]runtimeIssue, 0, len(d.issues))
	for _, issue := range d.issues {
		issues = append(issues, *issue)
	}
	sort.Slice(issues, func(i, j int) bool {
		a, b := issues[i], issues[j]
		return fmt.Sprintf("%s\x00%s\x00%s", a.Lib, a.Workload, a.Phase) < fmt.Sprintf("%s\x00%s\x00%s", b.Lib, b.Workload, b.Phase)
	})
	return s, issues
}

type diagnosticRecord struct {
	Type          string      `json:"type"`
	Timestamp     time.Time   `json:"timestamp"`
	ElapsedNS     int64       `json:"elapsed_ns"`
	Cell          result.Cell `json:"cell"`
	Rep           int         `json:"rep"`
	Phase         string      `json:"phase"`
	PhaseAt       *time.Time  `json:"phase_at,omitempty"`
	Role          string      `json:"role,omitempty"`
	PID           int         `json:"pid,omitempty"`
	PIDStartTicks uint64      `json:"pid_start_ticks,omitempty"`
	Details       any         `json:"details,omitempty"`
}

type cellDiagnostics struct {
	mu                  sync.Mutex
	run                 *runDiagnostics
	cell                result.Cell
	rep                 int
	start               time.Time
	phase               string
	phaseAt             *time.Time
	sampler             *diagnostics.Sampler
	processes           []diagnostics.Process
	starts              map[string]uint64
	pids                map[string]int
	missingProcessReads map[string]int
	normalExits         map[string]bool
	firstSample         *diagnostics.Sample
	lastSample          *diagnostics.Sample
	stop                chan struct{}
	done                chan struct{}
}

func (d *runDiagnostics) begin(c result.Cell, rep int) *cellDiagnostics {
	if d == nil {
		return nil
	}
	s := &cellDiagnostics{run: d, cell: c, rep: rep, start: time.Now(), phase: "preflight",
		sampler: diagnostics.NewSampler(), starts: make(map[string]uint64), pids: make(map[string]int),
		missingProcessReads: make(map[string]int), normalExits: make(map[string]bool), stop: make(chan struct{}), done: make(chan struct{})}
	s.event("cell_start", "", nil)
	s.snapshot("cell_start", false)
	go s.samplePeriodically()
	return s
}

func (s *cellDiagnostics) samplePeriodically() {
	defer close(s.done)
	if !s.run.writable() {
		return
	}
	ticker := time.NewTicker(diagnosticsInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-s.run.stopSamples:
			return
		case <-ticker.C:
			if !s.run.writable() {
				return
			}
			s.snapshot("periodic", false)
		}
	}
}

func (s *cellDiagnostics) recordLocked(kind, role string, details any) {
	r := diagnosticRecord{Type: kind, Timestamp: time.Now().UTC(), ElapsedNS: time.Since(s.start).Nanoseconds(),
		Cell: s.cell, Rep: s.rep, Phase: s.phase, PhaseAt: s.phaseAt, Role: role, Details: details}
	r.PID, r.PIDStartTicks = s.pids[role], s.starts[role]
	s.run.append(r)
}

func (s *cellDiagnostics) event(kind, role string, details any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordLocked(kind, role, details)
}

func (s *cellDiagnostics) setPhase(phase string, at time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.phase, s.phaseAt = phase, &at
	s.recordLocked("phase", "load", nil)
	s.mu.Unlock()
	if phase == "measure_start" || phase == "measure_end" || phase == "teardown" {
		s.snapshot(phase, false)
	}
}

func (s *cellDiagnostics) snapshot(kind string, includeFD bool) {
	if s == nil || !s.run.writable() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sample := s.sampler.Sample(s.processes, includeFD)
	if s.firstSample == nil {
		s.firstSample = &sample
	}
	s.lastSample = &sample
	for _, p := range sample.Processes {
		if p.PIDStartTicks != 0 {
			s.starts[p.Role] = p.PIDStartTicks
		}
	}
	s.observeReadErrors(sample)
	s.recordLocked("snapshot", "", struct {
		Reason string             `json:"reason"`
		Sample diagnostics.Sample `json:"sample"`
	}{Reason: kind, Sample: sample})
}

func (s *cellDiagnostics) observeReadErrors(sample diagnostics.Sample) {
	ending := make(map[string]bool)
	readErrors := 0
	for _, p := range sample.Processes {
		if p.Status == "missing" || p.Exiting {
			ending[p.Role] = true
		}
		if p.Status == "pid_reused" {
			readErrors++
		}
	}
	for _, failure := range sample.Errors {
		role, _, _ := strings.Cut(failure.Source, ".")
		if failure.Status == "missing" && ending[role] {
			s.missingProcessReads[role]++
		} else {
			readErrors++
		}
	}
	s.run.mu.Lock()
	s.run.readErrors += readErrors
	s.run.unsupported = s.run.unsupported || sample.Unsupported
	s.run.mu.Unlock()
}

func (s *cellDiagnostics) track(role string, pid int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.processes = append(s.processes, diagnostics.Process{Role: role, PID: pid})
	s.pids[role] = pid
	s.mu.Unlock()
	s.snapshot("process_start", role == "serve")
	s.event("process_start", role, nil)
}

func (s *cellDiagnostics) exited(role string, details childExit) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordLocked("process_exit", role, details)
	s.normalExits[role] = details.Expected && !details.Forced && details.Error == ""
	for i, p := range s.processes {
		if p.Role == role {
			s.processes = append(s.processes[:i], s.processes[i+1:]...)
			break
		}
	}
}

func (s *cellDiagnostics) finish(r result.Result, err error) {
	if s == nil {
		return
	}
	close(s.stop)
	<-s.done
	s.snapshot("cell_end", false)
	s.mu.Lock()
	if s.firstSample != nil && s.lastSample != nil {
		s.recordLocked("host_delta", "", struct {
			Scope    string                              `json:"scope"`
			From     time.Time                           `json:"from"`
			To       time.Time                           `json:"to"`
			Counters map[string]diagnostics.CounterDelta `json:"counters"`
		}{Scope: "whole_cell_observed_interval", From: s.firstSample.Timestamp, To: s.lastSample.Timestamp,
			Counters: diagnostics.HostDelta(s.firstSample.Host, s.lastSample.Host)})
	}
	s.run.mu.Lock()
	for role, count := range s.missingProcessReads {
		if s.normalExits[role] {
			s.run.expectedExitMissing += count
		} else {
			s.run.readErrors += count
		}
	}
	s.run.mu.Unlock()
	s.mu.Unlock()
	details := struct {
		Status result.Status `json:"status"`
		Reason string        `json:"reason,omitempty"`
		Error  string        `json:"error,omitempty"`
	}{Status: r.Status, Reason: r.Reason}
	if err != nil {
		details.Error = err.Error()
	}
	s.event("cell_end", "", details)
}

type loadPhase struct {
	Ack   bool      `json:"ack,omitempty"`
	Phase string    `json:"phase"`
	At    time.Time `json:"at"`
}

type loadPhasePipe struct {
	ackRead, ackWrite *os.File
	tracked           chan struct{}
	read              *os.File
	write             *os.File
	done              chan struct{}
}

func attachLoadPhases(cmd *exec.Cmd, s *cellDiagnostics) (*loadPhasePipe, error) {
	if s == nil || runtime.GOOS == "windows" {
		return nil, nil
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.ExtraFiles = append(cmd.ExtraFiles, w)
	cmd.Args = append(cmd.Args, "--phase-fd", fmt.Sprint(3+len(cmd.ExtraFiles)-1))
	p := &loadPhasePipe{read: r, write: w, done: make(chan struct{})}
	if s.cell.ChurnMethod != nil && s.cell.ChurnMethod.Timing == result.ChurnReadyWorkers {
		ar, aw, err := os.Pipe()
		if err != nil {
			_ = r.Close()
			_ = w.Close()
			return nil, err
		}
		p.ackRead, p.ackWrite, p.tracked = ar, aw, make(chan struct{})
		cmd.ExtraFiles = append(cmd.ExtraFiles, ar)
		cmd.Args = append(cmd.Args, "--phase-ack-fd", fmt.Sprint(3+len(cmd.ExtraFiles)-1))
	}
	go func() {
		defer close(p.done)
		scan := bufio.NewScanner(r)
		for scan.Scan() {
			var phase loadPhase
			if err := json.Unmarshal(scan.Bytes(), &phase); err != nil {
				s.event("phase_error", "load", err.Error())
				continue
			}
			if p.tracked != nil {
				<-p.tracked
			}
			s.setPhase(phase.Phase, phase.At)
			if phase.Ack && p.ackWrite != nil {
				_, _ = p.ackWrite.Write([]byte{1})
			}
		}
		if err := scan.Err(); err != nil {
			s.event("phase_error", "load", err.Error())
		}
	}()
	return p, nil
}

func (p *loadPhasePipe) started() {
	if p != nil {
		_ = p.write.Close()
		if p.tracked != nil {
			close(p.tracked)
			_ = p.ackRead.Close()
		}
	}
}

func (p *loadPhasePipe) close() {
	if p == nil {
		return
	}
	_ = p.write.Close()
	<-p.done
	_ = p.read.Close()
	if p.ackWrite != nil {
		_ = p.ackWrite.Close()
		_ = p.ackRead.Close()
	}
}

func appendReason(before, after string) string {
	if before == "" {
		return after
	}
	if after == "" || before == after {
		return before
	}
	return before + "; " + after
}
