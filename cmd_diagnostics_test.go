package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/diagnostics"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestDisabledDiagnosticsCreatesNoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics.jsonl")
	d := openRunDiagnostics(path, false)
	if d != nil || d.begin(result.Cell{}, 0) != nil {
		t.Fatal("disabled diagnostics retained a session")
	}
	d.close()
	state, issues := d.state()
	if state.Enabled || state.Status != "disabled" || len(issues) != 0 {
		t.Fatalf("disabled state = %+v, issues %+v", state, issues)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("disabled diagnostics created a file: %v", err)
	}
}

func TestCellDiagnosticsPersistsLifecycleAndObservedHostDelta(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics.jsonl")
	d := openRunDiagnostics(path, true)
	c := result.Cell{Lib: "maws-engine", Workload: "echo"}
	s := d.begin(c, 2)
	s.track("load", os.Getpid())
	phaseAt := time.Now().UTC().Add(-time.Millisecond)
	s.setPhase("measure_start", phaseAt)
	s.setPhase("measure_end", time.Now().UTC())
	s.exited("load", childExit{ExitCode: 0, Expected: true})
	s.finish(result.Result{Status: result.OK}, nil)
	select {
	case <-s.done:
	default:
		t.Fatal("cell sampler was not joined")
	}
	d.close()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	seen := map[string]bool{}
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		var record diagnosticRecord
		if err := json.Unmarshal(scan.Bytes(), &record); err != nil {
			t.Fatalf("invalid diagnostics row: %v", err)
		}
		seen[record.Type] = true
		if record.Type == "diagnostics_start" {
			continue
		}
		if record.Cell != c || record.Rep != 2 || record.Timestamp.Location() != time.UTC || record.ElapsedNS < 0 {
			t.Fatalf("lifecycle identity lost: %+v", record)
		}
		if record.Type == "process_exit" && record.PID != os.Getpid() {
			t.Fatalf("exit lost process identity: %+v", record)
		}
		if record.Type == "phase" && record.Phase == "measure_start" && (record.PhaseAt == nil || !record.PhaseAt.Equal(phaseAt)) {
			t.Fatalf("child phase timestamp lost: %+v", record)
		}
		if record.Type == "host_delta" {
			delta := record.Details.(map[string]any)
			if delta["scope"] != "whole_cell_observed_interval" || delta["from"] == nil || delta["to"] == nil || delta["counters"] == nil {
				t.Fatalf("host delta scope/boundaries lost: %+v", delta)
			}
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"diagnostics_start", "cell_start", "snapshot", "process_start", "phase", "process_exit", "host_delta", "cell_end"} {
		if !seen[kind] {
			t.Errorf("diagnostics missing %s", kind)
		}
	}
}

func TestLoadPhasePipeDrainsAfterCollectionStops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics.jsonl")
	d := openRunDiagnostics(path, true)
	s := d.begin(result.Cell{}, 0)
	d.append(make(chan int))
	p, err := attachLoadPhases(&exec.Cmd{}, s)
	if err != nil {
		t.Fatal(err)
	}
	if p == nil {
		s.finish(result.Result{}, nil)
		d.close()
		t.Skip("descriptor inheritance unavailable")
	}
	enc := json.NewEncoder(p.write)
	for range 1000 {
		if err := enc.Encode(loadPhase{Phase: "measure_end", At: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	p.close()
	s.finish(result.Result{}, nil)
	d.close()
	state, _ := d.state()
	if state.Status != "error" {
		t.Fatalf("failed collection state = %+v", state)
	}
}

func TestProcessMissingFieldsRequireVerifiedExpectedExit(t *testing.T) {
	cases := []struct {
		name            string
		status          string
		exiting         bool
		normal          bool
		readErrors      int
		expectedMissing int
	}{
		{name: "live", status: "ok", normal: true, readErrors: 2},
		{name: "unverified_exiting", status: "exiting", normal: true, readErrors: 2},
		{name: "verified_exiting", status: "exiting", exiting: true, normal: true, expectedMissing: 2},
		{name: "verified_dead", status: "dead", exiting: true, normal: true, expectedMissing: 2},
		{name: "abnormal_exit", status: "exiting", exiting: true, readErrors: 2},
		{name: "missing_pid", status: "missing", normal: true, expectedMissing: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &runDiagnostics{stopSamples: make(chan struct{})}
			s := d.begin(result.Cell{}, 0)
			s.observeReadErrors(diagnostics.Sample{
				Processes: []diagnostics.ProcessSample{{Role: "load", Status: tc.status, Exiting: tc.exiting}},
				Errors: []diagnostics.ReadError{
					{Source: "load.VmRSS", Status: "missing"},
					{Source: "load.VmSwap", Status: "missing"},
					{Source: "TcpExt.TCPTimeouts", Status: "missing"},
				},
			})
			exit := childExit{Expected: true}
			if !tc.normal {
				exit.Error = "exit status 1"
			}
			s.exited("load", exit)
			s.finish(result.Result{}, nil)
			state, _ := d.state()
			if state.ReadErrors != tc.readErrors+1 || state.ExpectedExitMissing != tc.expectedMissing {
				t.Fatalf("missing observations misclassified: %+v", state)
			}
		})
	}
}
