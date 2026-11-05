package report

import (
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// Plot is present for clean measured medians and sound one-sided bounds.
// Bimodal, under-load, saturated and below-floor cells have no Plot.

// TestPlotEligibilityMixedStatus asserts Plot is present exactly for OK-clean and sound-bound
// cells, absent for bimodal, under-load, and server-saturated cells
func TestPlotEligibilityMixedStatus(t *testing.T) {
	const m = "msgs_per_sec" // higher is better
	cols := []string{"maws-engine", "gws", "nbio", "maws-conn", "gorilla"}

	bimodal := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
		N: 3, Median: 155563, Bimodal: true,
		ModeLo: 21514, ModeHi: 155563, ModeLoN: 2, ModeHiN: 3,
	}}}
	// client_bound with a retained under-load median but no sound bound for m
	underLoad := CellSummary{
		Status:           "client_bound",
		UnderLoadMetrics: map[string]stat.Summary{m: {Median: 200000}},
	}
	saturated := CellSummary{Status: "server_saturated"}

	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 100000, 98000, 102000, false), // OK clean
		"gws":          cbCellCI(m, 90000, 85000, 95000, false),   // sound bound (floor)
		"nbio":         bimodal,                                   // bimodal
		"maws-conn":   underLoad,                                 // under-load
		"gorilla":      saturated,                                 // saturated
	}}

	cells := projectRowCells(r, cols, m, false)

	// OK clean median: Plot present, no bound tag, CI from trustInterval
	ok := cells["maws-engine"]
	if ok.Plot == nil {
		t.Fatal("OK clean cell must carry a Plot")
	}
	if ok.Plot.Value != 100000 || ok.Plot.CILo != 98000 || ok.Plot.CIHi != 102000 {
		t.Errorf("OK Plot = %+v, want v=100000 lo=98000 hi=102000", *ok.Plot)
	}
	if ok.Plot.Bound != "" {
		t.Errorf("OK Plot must have no bound tag, got %q", ok.Plot.Bound)
	}

	// Sound bound: Plot present, tagged floor (higher-better bound)
	bd := cells["gws"]
	if bd.Plot == nil {
		t.Fatal("sound-bound cell must carry a Plot")
	}
	if bd.Plot.Bound != "floor" {
		t.Errorf("sound bound Plot must be tagged floor, got %q", bd.Plot.Bound)
	}

	// Bimodal / under-load / saturated: no Plot, on any table
	if c := cells["nbio"]; c.Plot != nil {
		t.Error("bimodal cell must not carry a Plot")
	}
	if c := cells["maws-conn"]; c.Plot != nil {
		t.Error("under-load cell must not carry a Plot")
	}
	if c := cells["gorilla"]; c.Plot != nil {
		t.Error("server-saturated cell must not carry a Plot")
	}
}

// TestPlotEligibilityAllTables pins that Plot is populated on every table with the same gate,
// while a below-measurement-floor per-op cell (the table shows ~0) carries none
func TestPlotEligibilityAllTables(t *testing.T) {
	const m = "p99_ns" // lower is better (a typical supporting metric)
	cols := []string{"maws-engine", "gws"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 1000, 950, 1050, false),
		"gws":          okCellCI(m, 2000, 1950, 2050, false),
	}}

	cells := projectRowCells(r, cols, m, true)
	if cells["maws-engine"].Plot == nil || cells["gws"].Plot == nil {
		t.Error("OK cells must carry a Plot on a supporting metric table")
	}
	if cells["maws-engine"].Value == nil {
		t.Error("OK cell must still carry a Value")
	}

	// Below the measurement floor: allocsPerOpFloorCnt(600) / ops(1000) = 0.6 per
	// op; a 0.1 median is under it, renders ≈0, and must not plot
	floor := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			"allocs_per_op": {N: 5, Median: 0.1},
			"ops":           {Median: 1000},
		}},
	}}
	fc := projectRowCells(floor, []string{"maws-engine"}, "allocs_per_op", true)["maws-engine"]
	if fc.Core != "≈0" {
		t.Fatalf("fixture must be below the measurement floor, got Core %q", fc.Core)
	}
	if fc.Plot != nil {
		t.Error("below-measurement-floor cell must NOT carry a Plot")
	}
	if fc.Value == nil {
		t.Error("below-floor cell still carries its raw Value for sort/CSV")
	}
}

// TestPlotViaFullProjection pins the wiring end-to-end: Project produces a headline table and
// supporting tables whose OK cells all carry Plot, so every metric table can drive its own chart
func TestPlotViaFullProjection(t *testing.T) {
	subs := []CellSummary{
		{
			Cell:   result.Cell{Lib: "maws-engine", Workload: "echo"},
			Status: "ok",
			Metrics: map[string]stat.Summary{
				"mb_per_sec":    {Median: 1000, CILo: 990, CIHi: 1010, N: 5},
				"allocs_per_op": {Median: 5000, CILo: 4900, CIHi: 5100, N: 5}, // supporting, above floor
				"ops":           {Median: 1000},
			},
		},
	}
	m := projectDefault(subs)
	wv := m.Workloads[0]
	if wv.Tables[0].Metric.Metric != "mb_per_sec" {
		t.Fatalf("Tables[0] must be the headline metric, got %q", wv.Tables[0].Metric.Metric)
	}
	head := wv.Tables[0].Rows[0].Cells["maws-engine"]
	if head.Plot == nil {
		t.Error("headline OK cell must carry a Plot after full projection")
	}
	// Find the allocs_per_op supporting table and assert its OK cell carries a Plot
	var found bool
	for _, tbl := range wv.Tables[1:] {
		if tbl.Metric.Metric == "allocs_per_op" {
			found = true
			if tbl.Rows[0].Cells["maws-engine"].Plot == nil {
				t.Error("supporting-metric OK cell must carry a Plot (per-table charts)")
			}
		}
	}
	if !found {
		t.Fatal("expected an allocs_per_op supporting table")
	}
}

// TestPlotIdleTables pins the idle chart plane: every table plots its absolute median with
// the cell's own CI - the relative view divides those numbers in the browser, so nothing
// pre-divided is baked into the model
func TestPlotIdleTables(t *testing.T) {
	subs := []CellSummary{
		{
			Cell: result.Cell{Lib: "maws-engine", Workload: "idle"}, Status: "ok", Reps: 5,
			Metrics: map[string]stat.Summary{
				"bytes_per_conn":      {N: 5, Median: 2000, CILo: 1900, CIHi: 2100},
				"goroutines_per_conn": {N: 5, Median: 0},
			},
		},
		{
			Cell: result.Cell{Lib: "maws-conn", Workload: "idle"}, Status: "ok", Reps: 5,
			Metrics: map[string]stat.Summary{
				"bytes_per_conn":      {N: 5, Median: 1000, CILo: 950, CIHi: 1050},
				"goroutines_per_conn": {N: 5, Median: 2},
			},
		},
	}
	m := projectDefault(subs)
	wv := m.Workloads[0]
	if wv.Key != "idle" || len(wv.Tables) < 2 {
		t.Fatalf("expected the idle workload with ratio+goroutines tables, got %q", wv.Key)
	}

	// The bytes/conn headline plots absolutes: maws-engine's own median and CI
	head := wv.Tables[0]
	if head.Metric.Metric != "bytes_per_conn" {
		t.Fatalf("Tables[0] must be the bytes/conn headline, got %+v", head.Metric)
	}
	rc := head.Rows[0].Cells["maws-engine"]
	if rc.Plot == nil {
		t.Fatal("idle OK cell must carry a Plot")
	}
	if rc.Plot.Value != 2000 || rc.Plot.CILo != 1900 || rc.Plot.CIHi != 2100 {
		t.Errorf("idle Plot = %+v, want the absolute v=2000 lo=1900 hi=2100", *rc.Plot)
	}
	if rc.Value == nil || *rc.Value != 2000 {
		t.Errorf("idle cell Value = %v, want the raw absolute 2000", rc.Value)
	}
	// The multiple lives in the per-baseline Rel strings, not in the plotted numbers
	if got := rc.Rel["maws-conn"]; got != "" {
		t.Errorf("cross-group ratio = %q, want none (groups are normalised separately)", got)
	}

	// goroutines/conn: a plain absolute table; a legit 0 plots as 0
	var gtbl *MetricTable
	for i := range wv.Tables {
		if wv.Tables[i].Metric.Metric == "goroutines_per_conn" {
			gtbl = &wv.Tables[i]
		}
	}
	if gtbl == nil {
		t.Fatal("no goroutines_per_conn table")
	}
	gc := gtbl.Rows[0].Cells["maws-engine"]
	if gc.Plot == nil || gc.Plot.Value != 0 {
		t.Errorf("goroutines cell must plot its absolute 0, got %+v", gc.Plot)
	}
}
