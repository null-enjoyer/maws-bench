package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestRunHealthCountsAllPlannedOutcomes(t *testing.T) {
	h := newRunHealth([]plan{{reps: 6}})
	statuses := []result.Status{result.OK, result.OK, result.Fail, result.ClientBound, result.ServerSaturated, result.Skip}
	for _, status := range statuses {
		h.record(result.Result{Cell: result.Cell{Lib: "maws-engine", Workload: "echo"}, Status: status, Reason: "observed reason"})
	}
	h.finish(nil)
	want := runTotals{Planned: 6, Recorded: 6, OK: 2, Fail: 1, ClientBound: 1, ServerSaturated: 1, Skip: 1}
	if h.Totals != want || h.Status != "failed" || !h.failed() || h.Diagnostics.Status != "disabled" {
		t.Fatalf("health = %+v, want counts %+v and failed", h, want)
	}
	var console bytes.Buffer
	h.print(&console)
	for _, text := range []string{"planned=6", "recorded=6", "ok=2", "fail=1", "client_bound=1", "server_saturated=1", "skip=1", "diagnostics=disabled"} {
		if !strings.Contains(console.String(), text) {
			t.Errorf("console missing %q: %s", text, &console)
		}
	}
}

func TestRunHealthDistinguishesOverloadFromExecutionFailure(t *testing.T) {
	h := newRunHealth([]plan{{reps: 2}})
	h.record(result.Result{Status: result.ClientBound})
	h.record(result.Result{Status: result.ServerSaturated})
	h.finish(nil)
	if h.Status != "diagnostic" || h.failed() {
		t.Fatalf("overload health = %q failed=%t", h.Status, h.failed())
	}
	h.Totals.Planned++
	h.finish(nil)
	if h.Status != "incomplete" || !h.failed() {
		t.Fatalf("missing row health = %q failed=%t", h.Status, h.failed())
	}
}

func TestRunHealthBoundsAddressBearingReasonGroups(t *testing.T) {
	h := newRunHealth([]plan{{reps: 1000}})
	for n := range 1000 {
		h.record(result.Result{Cell: result.Cell{Lib: "maws-engine", Workload: "churn"}, Status: result.Fail,
			Reason: fmt.Sprintf("dial tcp 127.0.0.1:%d: %s", n, strings.Repeat("x", 1024))})
	}
	h.finish(nil)
	if len(h.AffectedGroups) != 1 || h.AffectedGroups[0].Count != 1000 || len(h.AffectedGroups[0].Reasons) != 3 {
		t.Fatalf("reason groups not bounded: %+v", h.AffectedGroups)
	}
	for _, reason := range h.AffectedGroups[0].Reasons {
		if len(reason) > 512+len(" [truncated]") {
			t.Fatalf("reason length = %d", len(reason))
		}
	}
}

func TestRunHealthKeepsCleanupFailureWhenDiagnosticsUnavailable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.jsonl")
	if err := os.WriteFile(path, []byte("preserve"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := openRunDiagnostics(path, true)
	for n := range 10 {
		d.issue(result.Cell{Lib: "maws-conn", Workload: "churn"}, "cleanup", fmt.Sprintf("live remains %d", n))
	}
	d.close()
	h := newRunHealth([]plan{{reps: 1}})
	h.record(result.Result{Status: result.OK})
	h.finish(d)
	if !h.failed() || h.Diagnostics.Status != "error" || h.Totals.OK != 1 || h.Totals.Fail != 0 {
		t.Fatalf("diagnostics erased measurement outcome: %+v", h)
	}
	if len(h.RuntimeIssues) != 1 || h.RuntimeIssues[0].Count != 10 || len(h.RuntimeIssues[0].Reasons) != 3 {
		t.Fatalf("runtime issues = %+v", h.RuntimeIssues)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "preserve" {
		t.Fatalf("existing diagnostics overwritten: %q, %v", b, err)
	}
}

func TestInitialDiagnosticsFailureKeepsIncompleteRunHealth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "diagnostics.jsonl")
	d := openRunDiagnostics(path, true)
	d.close()
	h := newRunHealth([]plan{{reps: 4}})
	h.finish(d)
	if h.Status != "incomplete" || !h.failed() || h.Totals.Recorded != 0 || h.Totals.Planned != 4 || h.Diagnostics.Status != "error" {
		t.Fatalf("initial diagnostics error lost run health: %+v", h)
	}
}

func TestRunHealthDisclosesFailedChurnCyclesInValidMeasurement(t *testing.T) {
	h := newRunHealth([]plan{{reps: 1}})
	h.record(result.Result{
		Cell: result.Cell{Lib: "maws-engine", Workload: "churn"}, Status: result.OK, Ops: 100, Fails: 3,
		Churn: &result.ChurnAccounting{Attempts: 107, DialFailures: 1, WriteFailures: 1, ReadFailures: 1,
			ErrorSamples: []result.ChurnErrorSample{
				{Stage: "dial", Message: "refused"}, {Stage: "write", Message: "closed"},
				{Stage: "read", Message: "EOF"}, {Stage: "read", Message: "reset"},
			}},
	})
	h.finish(nil)
	want := churnCycleTotals{Succeeded: 100, Failed: 3, AttemptsLowerBound: 107, ObservedUnfinished: 4}
	if h.Status != "diagnostic" || h.failed() || h.Totals.OK != 1 || h.Totals.Fail != 0 || h.ChurnCycles == nil || *h.ChurnCycles != want {
		t.Fatalf("failed churn cycles were hidden or changed the metric outcome: %+v", h)
	}
	if len(h.ChurnGroups) != 1 || h.ChurnGroups[0].Cycles != want || h.ChurnGroups[0].RepetitionsWithFailedCycles != 1 || len(h.ChurnGroups[0].Reasons) != 3 {
		t.Fatalf("churn evidence missing or unbounded: %+v", h.ChurnGroups)
	}
	var console bytes.Buffer
	h.print(&console)
	for _, text := range []string{"health: diagnostic", "ok=1 fail=0", "churn_cycles_succeeded=100", "churn_cycles_failed=3", "churn_cycle_attempts_lower_bound=107", "churn_cycles_unfinished_observed=4"} {
		if !strings.Contains(console.String(), text) {
			t.Errorf("console missing %q: %s", text, &console)
		}
	}
}

func TestRunHealthKeepsUnfinishedAndUnknownChurnAttemptsExplicit(t *testing.T) {
	cases := []struct {
		name       string
		accounting *result.ChurnAccounting
		want       churnCycleTotals
		status     string
	}{
		{name: "clean", accounting: &result.ChurnAccounting{Attempts: 1}, want: churnCycleTotals{Succeeded: 1, AttemptsLowerBound: 1}, status: "ok"},
		{name: "unfinished", accounting: &result.ChurnAccounting{Attempts: 3}, want: churnCycleTotals{Succeeded: 1, AttemptsLowerBound: 3, ObservedUnfinished: 2}, status: "diagnostic"},
		{name: "legacy_unknown", want: churnCycleTotals{Succeeded: 1, AttemptsLowerBound: 1, RepetitionsWithoutAttemptAccounting: 1}, status: "diagnostic"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newRunHealth([]plan{{reps: 1}})
			h.record(result.Result{Cell: result.Cell{Workload: "churn"}, Status: result.OK, Ops: 1, Churn: tc.accounting})
			h.finish(nil)
			if h.Status != tc.status || h.failed() || h.ChurnCycles == nil || *h.ChurnCycles != tc.want {
				t.Fatalf("unfinished or unknown attempts misclassified: %+v", h)
			}
		})
	}
}

func TestRunHealthAggregatesChurnCyclesOncePerRecordedRow(t *testing.T) {
	h := newRunHealth([]plan{{reps: 5}})
	rows := []result.Result{
		{Cell: result.Cell{Lib: "maws-engine", Workload: "churn"}, Status: result.OK, Ops: 10, Fails: 2, Churn: &result.ChurnAccounting{Attempts: 13}},
		{Cell: result.Cell{Lib: "maws-engine", Workload: "churn"}, Status: result.OK, Ops: 5, Churn: &result.ChurnAccounting{Attempts: 5}},
		{Cell: result.Cell{Lib: "gws", Workload: "churn"}, Status: result.OK, Ops: 2, Fails: 1},
		{Cell: result.Cell{Lib: "gws", Workload: "echo"}, Status: result.OK, Ops: 999, Fails: 999},
		{Cell: result.Cell{Lib: "gws", Workload: "churn"}, Status: result.Skip, Ops: 999, Fails: 999},
	}
	for _, r := range rows {
		h.record(r)
	}
	h.finish(nil)
	h.finish(nil)
	want := churnCycleTotals{Succeeded: 17, Failed: 3, AttemptsLowerBound: 21, ObservedUnfinished: 1, RepetitionsWithoutAttemptAccounting: 1}
	if h.ChurnCycles == nil || *h.ChurnCycles != want || len(h.ChurnGroups) != 2 {
		t.Fatalf("churn totals counted unrelated rows or repeats: %+v", h)
	}
	if h.ChurnGroups[0].Lib != "gws" || h.ChurnGroups[0].Cycles.Succeeded != 2 || h.ChurnGroups[1].Lib != "maws-engine" || h.ChurnGroups[1].Cycles.Succeeded != 15 {
		t.Fatalf("churn counts lost library ownership: %+v", h.ChurnGroups)
	}
}
