package report

import (
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

// Server GC and heap fields are optional: historical reps without them are
// left out of the summary instead of counting as zero, and a cell with none
// recorded has no such metric or CSV row
func TestServerHeapMetricsOptional(t *testing.T) {
	cell := result.Cell{Lib: "maws-engine", Workload: "echo", Payload: "json", Size: 65536, Conns: 1000}
	var legacy result.Result
	if err := json.Unmarshal([]byte(`{"lib":"maws-engine","workload":"echo","payload":"json","size":65536,"conns":1000,"status":"ok","ops":10,"mb_per_sec":5}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.ServerGCs != nil || legacy.HeapInuseEnd != nil || legacy.HeapAllocEnd != nil || legacy.HeapGoalEnd != nil {
		t.Fatal("historical result decoded with server heap fields set")
	}
	zero, inuse := int64(0), uint64(8<<20)
	current := result.Result{Cell: cell, Status: result.OK, Ops: 10, MBPerSec: 5, ServerGCs: &zero, HeapInuseEnd: &inuse}

	mixed := aggregate([]result.Result{legacy, current, legacy})
	if len(mixed) != 1 {
		t.Fatalf("legacy and current reps split into %d cells; these fields must not change the method", len(mixed))
	}
	gcs, ok := mixed[0].Metrics["server_gcs"]
	if !ok || gcs.N != 1 || gcs.Median != 0 {
		t.Fatalf("server_gcs = %+v (present %t), want one recorded zero", gcs, ok)
	}
	if h := mixed[0].Metrics["heap_inuse_end"]; h.N != 1 || h.Median != float64(inuse) {
		t.Fatalf("heap_inuse_end = %+v", h)
	}
	if _, ok := mixed[0].Metrics["heap_goal_end"]; ok {
		t.Fatal("unrecorded heap_goal_end summarised")
	}

	old := aggregate([]result.Result{legacy, legacy})
	for _, m := range serverHeapMetrics {
		if _, ok := old[0].Metrics[m]; ok {
			t.Fatalf("historical-only cell reports %s", m)
		}
	}
	path := filepath.Join(t.TempDir(), "summary.csv")
	if err := writeSummaryCSV(path, old); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := -1
	for i, h := range rows[0] {
		if h == "metric" {
			col = i
		}
	}
	for _, row := range rows[1:] {
		for _, m := range serverHeapMetrics {
			if row[col] == m {
				t.Fatalf("historical CSV has a %s row", m)
			}
		}
	}
	if got := metricText("heap_inuse_end", float64(inuse)); got != "8388608 B" {
		t.Fatalf("heap_inuse_end text %q", got)
	}
}
