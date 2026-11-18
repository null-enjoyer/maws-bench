package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

func churnTestMethod(timing, client string, warmup, duration time.Duration) *result.ChurnMethod {
	w, d := int64(warmup), int64(duration)
	return &result.ChurnMethod{Version: 1, Timing: timing, Client: client, WarmupNs: &w, DurationNs: &d}
}

func TestChurnMethodsSeparateGroupingAndProjection(t *testing.T) {
	base := result.Cell{Lib: "fib", Workload: "churn", Size: 256, Conns: 1000}
	var runs []result.Result
	for _, m := range []*result.ChurnMethod{
		churnTestMethod(result.ChurnAdmissionWindow, "gorilla", 0, 3*time.Second),
		churnTestMethod(result.ChurnAdmissionWindow, "gorilla", 0, 20*time.Second),
		churnTestMethod(result.ChurnAdmissionWindow, "gorilla", time.Second, 20*time.Second),
		churnTestMethod(result.ChurnAdmissionWindow, "maws", 0, 20*time.Second),
		churnTestMethod(result.ChurnReadyWorkers, "gorilla", 0, 20*time.Second),
		nil,
	} {
		c := base
		c.ChurnMethod = m
		runs = append(runs, result.Result{Cell: c})
	}
	summaries := aggregate(runs)
	rows, varying := buildRows(summaries)
	if len(summaries) != len(runs) || len(rows) != len(runs) || !varying["churn_method"] {
		t.Fatalf("merged methods: summaries=%d rows=%d varying=%v", len(summaries), len(rows), varying)
	}
	labels := map[string]bool{}
	for _, r := range rows {
		label := rowLabel(r.cell, varying)
		if labels[label] {
			t.Fatalf("ambiguous label %q", label)
		}
		labels[label] = true
	}
	if !projectWorkload("churn", summaries).MixedMethods {
		t.Fatal("mixed churn methods pooled in overview curves")
	}
}

func TestHistoricalChurnDurationSeparatesKnownCollisions(t *testing.T) {
	for _, lib := range []string{"fib", "maws-engine"} {
		c := result.Cell{Lib: lib, Workload: "churn", Conns: 1000, Size: 256}
		durations := []time.Duration{3 * time.Second, 20 * time.Second}
		if lib == "maws-engine" {
			c.Engine = &result.EngineMethod{Admission: "direct", Acceptors: 2, Workers: 16, Spin: "disabled"}
			durations = []time.Duration{20 * time.Second, 600 * time.Second}
		}
		var runs []result.Result
		for _, d := range durations {
			runs = append(runs, result.Result{Cell: c, DurationNs: int64(d)})
		}
		ss := aggregate(runs)
		if len(ss) != 2 {
			t.Fatalf("%s historical collision: %+v", lib, ss)
		}
		for _, s := range ss {
			if m := s.Cell.ChurnMethod; m.DurationNs == nil || m.WarmupNs != nil || m.Client != "" || m.Version != 0 || m.Timing != "" {
				t.Fatalf("invented history %+v", m)
			}
		}
	}
	// Ordinary HTTP and SO_REUSEPORT 1 remain different topology methods.
	a := result.Cell{Lib: "maws-engine", Workload: "churn", Engine: &result.EngineMethod{Admission: "http", Spin: "default"}}
	b := a
	b.Engine = &result.EngineMethod{Admission: "http", Acceptors: 1, Spin: "default"}
	if cellKey(a) == cellKey(b) {
		t.Fatal("merged HTTP 0/1 acceptors")
	}
}

func TestChurnHistoryRoundTripAndExplicitPlanRecovery(t *testing.T) {
	dir := t.TempDir()
	raw := `{"lib":"fib","workload":"churn","size":256,"conns":1000,"duration_ns":3000000000,"ops":1,"status":"ok"}` + "\n"
	manifest := `{"load_client":"gorilla","plans":[{"cell":{"lib":"fib","workload":"churn","size":256,"conns":1000},"duration":"3s","warmup":"0s"}]}`
	if err := os.WriteFile(filepath.Join(dir, "raw.jsonl"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	runs, err := readRaw(filepath.Join(dir, "raw.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	history := readArchivedMethods(dir)
	recoverChurnDuration(&runs[0])
	history.recoverChurn(&runs[0].Cell)
	m := runs[0].ChurnMethod
	if m.Client != "gorilla" || m.WarmupNs == nil || *m.WarmupNs != 0 || m.DurationNs == nil || *m.DurationNs != int64(3*time.Second) || m.Version != 0 || m.Timing != "" {
		t.Fatalf("recovery: %+v", m)
	}
	data, err := json.Marshal(runs[0])
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip result.Result
	if err := json.Unmarshal(data, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if cellKey(roundTrip.Cell) != cellKey(runs[0].Cell) {
		t.Fatal("raw roundtrip changed method")
	}
	path := filepath.Join(dir, "summary.json")
	if err := writeSummaryJSON(path, aggregate(runs)); err != nil {
		t.Fatal(err)
	}
	ss, err := loadSummaries(path)
	if err != nil {
		t.Fatal(err)
	}
	if cellKey(ss[0].Cell) != cellKey(runs[0].Cell) {
		t.Fatal("summary roundtrip changed method")
	}
	// Missing zero is unknown, not a zero warmup inferred from duration.
	history.Plans[0].Warmup = ""
	c := result.Cell{Lib: "fib", Workload: "churn", Size: 256, Conns: 1000}
	history.recoverChurn(&c)
	if c.ChurnMethod.WarmupNs != nil {
		t.Fatal("invented historical warmup")
	}
}

func TestChurnRegressOnlyComparesCompleteIdenticalMethods(t *testing.T) {
	write := func(m *result.ChurnMethod, rate float64) string {
		path := filepath.Join(t.TempDir(), "summary.json")
		s := CellSummary{Cell: result.Cell{Lib: "fib", Workload: "churn", ChurnMethod: m}, Metrics: map[string]stat.Summary{"msgs_per_sec": {Median: rate, CILo: rate, CIHi: rate}}}
		if err := writeSummaryJSON(path, []CellSummary{s}); err != nil {
			t.Fatal(err)
		}
		return path
	}
	original := churnTestMethod(result.ChurnAdmissionWindow, "gorilla", 0, 20*time.Second)
	for _, tc := range []struct {
		name       string
		method     *result.ChurnMethod
		comparable bool
	}{
		{"same", original, true},
		{"duration", churnTestMethod(result.ChurnAdmissionWindow, "gorilla", 0, 600*time.Second), false},
		{"client", churnTestMethod(result.ChurnAdmissionWindow, "maws", 0, 20*time.Second), false},
		{"warmup", churnTestMethod(result.ChurnAdmissionWindow, "gorilla", time.Second, 20*time.Second), false},
		{"clock", churnTestMethod(result.ChurnReadyWorkers, "gorilla", 0, 20*time.Second), false},
		{"unknown", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			regressed, msg, err := Regress(write(original, 100), write(tc.method, 50), 5)
			if err != nil || regressed != tc.comparable || (!tc.comparable && !strings.Contains(msg, "no comparable cells")) {
				t.Fatalf("%v %s %v", regressed, msg, err)
			}
		})
	}
	regressed, msg, err := Regress(write(nil, 100), write(nil, 50), 5)
	if err != nil || regressed || !strings.Contains(msg, "no comparable cells") {
		t.Fatalf("unknown methods compared: %v %s %v", regressed, msg, err)
	}
}
