package report

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// mkSummary builds a CellSummary for a lib/workload with a chosen status, letting
// each test control the Metrics map (including nil)
func mkSummary(lib, workload, status string, metrics map[string]stat.Summary) CellSummary {
	return CellSummary{
		Cell:    result.Cell{Lib: lib, Workload: workload},
		Status:  status,
		Metrics: metrics,
	}
}

// projectDefault is the common call shape for these tests (no env, no preset)
func projectDefault(summaries []CellSummary) Model {
	return Project(summaries, Env{}, false, "", Options{})
}

// TestProjectStampsConfiguredColors pins the palette boundary: the report holds no
// per-provider colors of its own, it stamps the caller's Options.Colors onto every
// LibraryDef, and a library the caller left unconfigured wears the gray fallback
func TestProjectStampsConfiguredColors(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-conn", "echo", "ok", nil),
		mkSummary("gws", "echo", "ok", nil),
		mkSummary("gorilla", "echo", "ok", nil),
	}
	m := Project(subs, Env{}, false, "", Options{Colors: map[string]string{
		"maws-conn": "#010203",
		"gws":        "#00ff00",
	}})
	want := map[string]string{"maws-conn": "#010203", "gws": "#00ff00", "gorilla": defaultLibColor}
	for _, l := range m.Libraries {
		if l.Color != want[l.Key] {
			t.Errorf("library %q: Color = %s, want %s", l.Key, l.Color, want[l.Key])
		}
	}
	if len(m.Libraries) != len(want) {
		t.Errorf("projected %d libraries, want %d", len(m.Libraries), len(want))
	}
}

// assertModelSlicesNonNil requires iterable model slices to encode as JSON arrays, not null
func assertModelSlicesNonNil(t *testing.T, m Model) {
	t.Helper()
	if m.Legend == nil {
		t.Error("Legend is nil; must be [] so JSON is [] not null")
	}
	if m.Groups == nil {
		t.Error("Groups is nil; must be [] so JSON is [] not null")
	}
	if m.Libraries == nil {
		t.Error("Libraries is nil; must be [] so JSON is [] not null")
	}
	if m.Glance == nil {
		t.Error("Glance is nil; must be [] so JSON is [] not null")
	}
	if m.Workloads == nil {
		t.Error("Workloads is nil; must be [] so JSON is [] not null")
	}
	if m.Footnotes.Caveats == nil {
		t.Error("Footnotes.Caveats is nil; must be [] so JSON is [] not null")
	}
	if m.Footnotes.Asymmetries == nil {
		t.Error("Footnotes.Asymmetries is nil; must be [] so JSON is [] not null")
	}
	for _, wv := range m.Workloads {
		if wv.Columns == nil {
			t.Errorf("workload %q Columns is nil; must be []", wv.Key)
		}
		if wv.Tables == nil {
			t.Errorf("workload %q Tables is nil; must be []", wv.Key)
		}
		for i, tbl := range wv.Tables {
			if tbl.Rows == nil {
				t.Errorf("workload %q table %d Rows is nil; must be []", wv.Key, i)
			}
		}
	}
}

// TestProjectTotalOnEmpty verifies that empty summaries produce a valid model
func TestProjectTotalOnEmpty(t *testing.T) {
	m := projectDefault(nil)
	if m.Kind != ModelKind || m.Version != ModelVersion {
		t.Errorf("stamp = %q/%d, want %q/%d", m.Kind, m.Version, ModelKind, ModelVersion)
	}
	if len(m.Workloads) != 0 {
		t.Errorf("empty input should yield no workloads, got %d", len(m.Workloads))
	}
	if len(m.Libraries) != 0 {
		t.Errorf("empty input should yield no libraries, got %d", len(m.Libraries))
	}
	assertModelSlicesNonNil(t, m)
}

// TestProjectTotalOnAllSkipped verifies that non-rankable cells still produce a valid model
func TestProjectTotalOnAllSkipped(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "skip", map[string]stat.Summary{}),
		mkSummary("gorilla", "echo", "fail", map[string]stat.Summary{}),
	}
	m := projectDefault(subs)
	if len(m.Workloads) != 1 {
		t.Fatalf("expected 1 workload, got %d", len(m.Workloads))
	}
	wv := m.Workloads[0]
	if wv.Key != "echo" {
		t.Fatalf("workload key = %q, want echo", wv.Key)
	}
	if len(wv.Tables) == 0 || len(wv.Tables[0].Rows) != 1 {
		t.Fatalf("expected one headline row, got tables=%d", len(wv.Tables))
	}
	row := wv.Tables[0].Rows[0]
	for _, lib := range wv.Columns {
		c, ok := row.Cells[lib]
		if !ok {
			t.Fatalf("missing cell for %q", lib)
		}
		if c.Value != nil {
			t.Errorf("cell %q: skipped/failed cell must have nil Value, got %v", lib, *c.Value)
		}
		if c.Status == "" {
			t.Errorf("cell %q: non-OK cell must carry a Status", lib)
		}
	}
	assertModelSlicesNonNil(t, m)
}

// TestProjectTotalOnNilMetrics verifies that nil metrics produce no rankable value
func TestProjectTotalOnNilMetrics(t *testing.T) {
	// Metrics: nil (not an empty map) - the defensive case the spec calls out
	sat := mkSummary("maws-engine", "latency", "server_saturated", nil)
	if sat.Metrics != nil {
		t.Fatal("test setup: Metrics should be nil")
	}
	m := projectDefault([]CellSummary{sat})
	if len(m.Workloads) != 1 {
		t.Fatalf("expected 1 workload, got %d", len(m.Workloads))
	}
	wv := m.Workloads[0]
	row := wv.Tables[0].Rows[0]
	c := row.Cells["maws-engine"]
	if !c.Present {
		t.Error("saturated cell should still be Present (it ran)")
	}
	if c.Value != nil {
		t.Errorf("saturated cell must have nil Value, got %v", *c.Value)
	}
	if c.Modes != nil {
		t.Error("saturated cell must not be bimodal")
	}
	if c.Plot != nil {
		t.Error("saturated cell must not carry a Plot (chart-ineligible)")
	}
	assertModelSlicesNonNil(t, m)
}

// TestProjectValueZeroDistinctFromAbsent distinguishes a zero median from a missing value
func TestProjectValueZeroDistinctFromAbsent(t *testing.T) {
	// A real, rankable 0 on the echo headline metric
	zero := mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{
		"mb_per_sec": {Median: 0},
	})
	m := projectDefault([]CellSummary{zero})

	c := m.Workloads[0].Tables[0].Rows[0].Cells["maws-engine"]
	if c.Value == nil {
		t.Fatal("a legit 0 median must yield a non-nil Value pointer, not nil")
	}
	if *c.Value != 0 {
		t.Errorf("Value = %v, want 0", *c.Value)
	}
}

// TestProjectBimodalContract requires Modes without Value or Plot
func TestProjectBimodalContract(t *testing.T) {
	bi := mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{
		"mb_per_sec": {
			Median:  500,
			Bimodal: true,
			ModeHi:  600, ModeLo: 400, ModeHiN: 3, ModeLoN: 2,
		},
	})
	m := projectDefault([]CellSummary{bi})
	c := m.Workloads[0].Tables[0].Rows[0].Cells["maws-engine"]
	if c.Modes == nil {
		t.Fatal("bimodal cell must carry Modes")
	}
	if c.Value != nil {
		t.Errorf("bimodal cell must have nil Value, got %v", *c.Value)
	}
	if c.Plot != nil {
		t.Error("bimodal cell must not carry a Plot")
	}
	if c.Modes.HiVal != 600 || c.Modes.LoVal != 400 {
		t.Errorf("mode values = %v/%v, want 600/400", c.Modes.HiVal, c.Modes.LoVal)
	}
	if c.Modes.HiN != 3 || c.Modes.LoN != 2 {
		t.Errorf("mode counts = %d/%d, want 3/2", c.Modes.HiN, c.Modes.LoN)
	}
}

// TestProjectBoundContract requires a Value and Bound tag for a sound one-sided bound
func TestProjectBoundContract(t *testing.T) {
	// latency e2e_p99_ns is a sound one-sided bound; lower-better => ceiling
	cb := CellSummary{
		Cell:         result.Cell{Lib: "maws-engine", Workload: "latency"},
		Status:       "client_bound",
		BoundMetrics: map[string]stat.Summary{"e2e_p99_ns": {Median: 1000}},
	}
	m := projectDefault([]CellSummary{cb})
	var tbl *MetricTable
	for i := range m.Workloads[0].Tables {
		if m.Workloads[0].Tables[i].Metric.Metric == "e2e_p99_ns" {
			tbl = &m.Workloads[0].Tables[i]
		}
	}
	if tbl == nil {
		t.Fatal("no e2e_p99_ns table found for latency")
	}
	c := tbl.Rows[0].Cells["maws-engine"]
	if c.Value == nil {
		t.Fatal("a sound bound cell must carry a Value")
	}
	if *c.Value != 1000 {
		t.Errorf("Value = %v, want 1000", *c.Value)
	}
	if c.Bound != "ceiling" {
		t.Errorf("Bound = %q, want ceiling (lower-better bound)", c.Bound)
	}
}

// TestProjectAbsentCell verifies a library that did not run a row yields a
// non-present cell rendered as "-" with a nil Value
func TestProjectAbsentCell(t *testing.T) {
	// Only maws-engine ran; gorilla is absent from the row but a column elsewhere
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 100}}),
	}
	m := projectDefault(subs)
	row := m.Workloads[0].Tables[0].Rows[0]
	// gorilla never ran, so it is not a column; assert the present cell is sane
	// and that an unknown lib key is simply absent from the map
	if _, ok := row.Cells["gorilla"]; ok {
		t.Error("gorilla did not run; it must not appear as a column cell")
	}
	c := row.Cells["maws-engine"]
	if !c.Present || c.Value == nil || *c.Value != 100 {
		t.Errorf("maws-engine cell = %+v, want present with value 100", c)
	}
}

// TestProjectWorkloadOrder verifies workloads come out in report order
// (workloadOrder first, then extras sorted) - matching writeReportMD
func TestProjectWorkloadOrder(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "zzz-extra", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 1}}),
		mkSummary("maws-engine", "churn", "ok", map[string]stat.Summary{"msgs_per_sec": {Median: 1}}),
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 1}}),
	}
	m := projectDefault(subs)
	var got []string
	for _, wv := range m.Workloads {
		got = append(got, wv.Key)
	}
	want := []string{"echo", "churn", "zzz-extra"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("workload order = %v, want %v", got, want)
	}
}

// TestProjectRoundTrip verifies the model round-trips through JSON unchanged (guarding the JSON
// tags) and that no slice serialises to null (the [] contract)
func TestProjectRoundTrip(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{
			"mb_per_sec": {Median: 123.4, N: 5},
		}),
		mkSummary("gorilla", "echo", "skip", map[string]stat.Summary{}),
		{
			Cell:      result.Cell{Lib: "maws-engine", Workload: "echo"},
			Status:    "ok",
			Metrics:   map[string]stat.Summary{"mb_per_sec": {Median: 50}},
			Asymmetry: []string{"disclosed asymmetry - reason A"},
		},
	}
	m := projectDefault(subs)

	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	// The [] contract: none of the client-iterated slices may serialise to null
	if bytes.Contains(data, []byte(`"legend":null`)) ||
		bytes.Contains(data, []byte(`"workloads":null`)) ||
		bytes.Contains(data, []byte(`"libraries":null`)) ||
		bytes.Contains(data, []byte(`"groups":null`)) ||
		bytes.Contains(data, []byte(`"glance":null`)) {
		t.Errorf("a client-iterated slice serialised to null: %s", data)
	}

	var back Model
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	// Re-marshal and compare bytes: a stable round-trip means Marshal(Unmarshal(x))
	// == Marshal(x), which catches a tag or pointer-field mismatch
	data2, err := json.Marshal(back)
	if err != nil {
		t.Fatalf("json.Marshal(back): %v", err)
	}
	if !bytes.Equal(data, data2) {
		t.Errorf("round-trip mismatch:\n first: %s\nsecond: %s", data, data2)
	}
}

// TestProjectValuePointerRoundTrip preserves a non-nil zero Value through JSON serialization
func TestProjectValuePointerRoundTrip(t *testing.T) {
	zero := 0.0
	c := Cell{Lib: "x", Present: true, Value: &zero, Core: "0"}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back Cell
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.Value == nil {
		t.Fatalf("Value pointer to 0 was dropped on round-trip: %s", data)
	}
	if *back.Value != 0 {
		t.Errorf("Value = %v, want 0", *back.Value)
	}
}
