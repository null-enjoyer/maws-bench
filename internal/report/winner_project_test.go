package report

import (
	"reflect"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// Projected winner, tie and bound annotations must match groupBests

// projectRowCells runs one rowEntry through projectTable for a metric and returns the per-library
// cells - every table is projected identically, Plot eligibility included
func projectRowCells(r rowEntry, cols []string, metric string, lowerBetter bool) map[string]Cell {
	md := MetricDef{Metric: metric, LowerBetter: lowerBetter}
	tbl := projectTable(md, cols, []rowEntry{r}, map[string]bool{})
	return tbl.Rows[0].Cells
}

// projectedIsBest extracts the projected IsBest set for a row+metric so it can be
// compared against groupBests directly
func projectedIsBest(r rowEntry, cols []string, metric string, lowerBetter bool) map[string]bool {
	got := map[string]bool{}
	for lib, c := range projectRowCells(r, cols, metric, lowerBetter) {
		if c.IsBest {
			got[lib] = true
		}
	}
	return got
}

// assertIsBestMatchesGroupBests is the core single-source assertion: the projected
// IsBest set equals what groupBests returns for the same row+metric
func assertIsBestMatchesGroupBests(t *testing.T, r rowEntry, cols []string, metric string, lowerBetter bool) {
	t.Helper()
	want := groupBests(r, cols, metric, lowerBetter)
	got := projectedIsBest(r, cols, metric, lowerBetter)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("projected IsBest = %v, groupBests = %v (metric=%s)", got, want, metric)
	}
}

// TestProjectedTwoGroupBolding mirrors TestGroupBoldingTwoGroups: each concurrency
// group bolds its own best independently, so a row carries two IsBest cells
func TestProjectedTwoGroupBolding(t *testing.T) {
	const m = "mb_per_sec" // higher is better
	mk := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Metrics: map[string]stat.Summary{m: {Median: v}}}
	}
	cols := []string{"maws-engine", "nbio", "maws-conn", "gorilla", "coder", "gws", "gobwas"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": mk(1000), // best in Event-loop group
		"nbio":         mk(800),
		"maws-conn":   mk(500),
		"gorilla":      mk(700), // best in Goroutine-per-connection group
		"coder":        mk(600),
		"gws":          mk(650),
		"gobwas":       mk(400),
	}}

	assertIsBestMatchesGroupBests(t, r, cols, m, false)

	got := projectedIsBest(r, cols, m, false)
	if len(got) != 2 || !got["maws-engine"] || !got["gorilla"] {
		t.Errorf("expected exactly two group bests (maws-engine, gorilla), got %v", got)
	}
	if got["gws"] {
		t.Error("gws is not its group best and must not be IsBest")
	}
}

// TestProjectedOverlappingCITie mirrors TestOverlappingCITie: CI-overlapping cells share the
// projected bold, a disjoint contender does not, and a disjoint leader is the sole bold
func TestProjectedOverlappingCITie(t *testing.T) {
	const m = "mb_per_sec" // higher is better
	cols := []string{"maws-conn", "gorilla", "coder"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(m, 4487, 4400, 4560, false),
		"gorilla":    okCellCI(m, 4371, 4300, 4450, false),
		"coder":      okCellCI(m, 3940, 3900, 3980, false),
	}}
	assertIsBestMatchesGroupBests(t, r, cols, m, false)
	got := projectedIsBest(r, cols, m, false)
	if !got["maws-conn"] || !got["gorilla"] {
		t.Errorf("overlapping-CI contenders must both be IsBest, got %v", got)
	}
	if got["coder"] {
		t.Errorf("disjoint-CI loser must not be IsBest, got %v", got)
	}

	solo := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(m, 4487, 4450, 4520, false),
		"gorilla":    okCellCI(m, 4000, 3950, 4060, false),
	}}
	assertIsBestMatchesGroupBests(t, solo, cols, m, false)
	got = projectedIsBest(solo, cols, m, false)
	if !got["maws-conn"] || got["gorilla"] || len(got) != 1 {
		t.Errorf("disjoint leader must be the sole IsBest, got %v", got)
	}
}

// TestProjectedNoisyLeaderNoSoleBold mirrors TestNoisyLeaderNeverSoleBold: a noisy
// sole leader is not bolded; a noisy leader in a CI tie still shares the bold
func TestProjectedNoisyLeaderNoSoleBold(t *testing.T) {
	const m = "msgs_per_sec" // higher is better
	cols := []string{"maws-engine", "nbio"}
	sole := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 100000, 98000, 102000, true), // noisy, disjoint
		"nbio":         okCellCI(m, 50000, 49000, 51000, false),
	}}
	assertIsBestMatchesGroupBests(t, sole, cols, m, false)
	if got := projectedIsBest(sole, cols, m, false); len(got) != 0 {
		t.Errorf("noisy sole leader must yield no projected bold, got %v", got)
	}
	// The noisy leader still carries a Value and a noisy flag (it just is not best)
	c := projectRowCells(sole, cols, m, false)["maws-engine"]
	if c.Value == nil || *c.Value != 100000 {
		t.Errorf("noisy leader still carries its ranking Value, got %+v", c)
	}
	if !hasFlag(c, "noisy") {
		t.Errorf("noisy cell must carry the noisy flag, got flags %v", c.Flags)
	}

	tie := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 100000, 95000, 105000, true),
		"nbio":         okCellCI(m, 96000, 94000, 99000, false),
	}}
	assertIsBestMatchesGroupBests(t, tie, cols, m, false)
	got := projectedIsBest(tie, cols, m, false)
	if !got["maws-engine"] || !got["nbio"] {
		t.Errorf("noisy leader overlapping a contender must share the bold, got %v", got)
	}
}

// TestProjectedBimodalWidenedInterval mirrors TestBimodalLeaderWidenedInterval: a
// bimodal leader ties a contender inside its mode span, and is never a sole bold
// against a contender below both modes. The bimodal winner is IsBest without a Plot.
func TestProjectedBimodalWidenedInterval(t *testing.T) {
	const m = "msgs_per_sec" // higher is better
	cols := []string{"maws-engine", "gws", "nbio"}
	bimodal := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
		N: 3, Dropped: 2, Median: 155563, CILo: 154456, CIHi: 156847,
		RawMin: 21409, RawMax: 156847,
		CIKind: stat.CIKindOrderStat, Filtered: true, Noisy: true,
		Bimodal: true, ModeLo: 21514, ModeHi: 155563, ModeLoN: 2, ModeHiN: 3,
	}}}

	// Contender inside the mode span: a tie, both bold
	inSpan := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": bimodal,
		"nbio":         okCellCI(m, 78000, 76000, 80000, false),
	}}
	assertIsBestMatchesGroupBests(t, inSpan, cols, m, false)
	got := projectedIsBest(inSpan, cols, m, false)
	if !got["maws-engine"] || !got["nbio"] {
		t.Errorf("contender inside the bimodal mode span must tie, got %v", got)
	}
	// A bimodal winner has IsBest without Value or Plot
	bc := projectRowCells(inSpan, cols, m, false)["maws-engine"]
	if !bc.IsBest {
		t.Error("bimodal leader tying a contender must be IsBest")
	}
	if bc.Value != nil {
		t.Errorf("bimodal cell must have nil Value, got %v", *bc.Value)
	}
	if bc.Plot != nil {
		t.Error("bimodal cell (even when IsBest) must NOT carry a Plot")
	}
	if bc.Modes == nil {
		t.Error("bimodal cell must carry Modes")
	}
	if !hasFlag(bc, "bimodal") {
		t.Errorf("bimodal cell must carry the bimodal flag, got %v", bc.Flags)
	}

	// Contender below both modes: bimodal leader must not be a sole bold
	below := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": bimodal,
		"nbio":         okCellCI(m, 15000, 14500, 15500, false),
	}}
	assertIsBestMatchesGroupBests(t, below, cols, m, false)
	if got := projectedIsBest(below, cols, m, false); len(got) != 0 {
		t.Errorf("bimodal leader must never be a sole projected bold, got %v", got)
	}
}

// TestProjectedBoundVsOkOverlapTie mirrors TestBoundVsOkOverlapTie: a client-bound
// bound and OK medians rank together; an overlapping bound shares the projected bold
// and carries a bound-tagged Plot on the headline table
func TestProjectedBoundVsOkOverlapTie(t *testing.T) {
	const m = "msgs_per_sec" // higher is better
	cols := []string{"maws-engine", "gws", "nbio"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": cbCellCI(m, 86500, 82000, 90000, false), // bound leader
		"gws":          okCellCI(m, 85000, 83000, 88000, false), // overlaps: tie
		"nbio":         okCellCI(m, 70000, 69000, 71000, false), // disjoint: loses
	}}
	assertIsBestMatchesGroupBests(t, r, cols, m, false)
	got := projectedIsBest(r, cols, m, false)
	if !got["maws-engine"] || !got["gws"] || got["nbio"] {
		t.Errorf("bound leader overlapping an OK contender must tie, got %v", got)
	}

	// A sound-bound winner has IsBest and a bound-tagged Plot
	bc := projectRowCells(r, cols, m, false)["maws-engine"]
	if !bc.IsBest {
		t.Error("tied bound cell must be IsBest")
	}
	if bc.Bound != "floor" {
		t.Errorf("higher-better bound => floor, got %q", bc.Bound)
	}
	if bc.Value == nil || *bc.Value != 86500 {
		t.Errorf("sound bound cell must carry its Value, got %+v", bc)
	}
	if bc.Plot == nil {
		t.Fatal("sound bound headline cell must carry a Plot")
	}
	if bc.Plot.Bound != "floor" {
		t.Errorf("bound Plot must be tagged floor, got %q", bc.Plot.Bound)
	}
}

// TestProjectedSupportingIsBest verifies that supporting metrics select winners
// using their own values and direction through Project
func TestProjectedSupportingIsBest(t *testing.T) {
	// One row: maws-engine wins throughput (higher mb_per_sec) but gws wins allocations
	// (lower b_per_op) - so headline and a supporting metric bold different libs
	mk := func(lib string, mb, bpo float64) CellSummary {
		return mkSummary(lib, "echo", "ok", map[string]stat.Summary{
			"mb_per_sec": {Median: mb},
			"b_per_op":   {Median: bpo},
		})
	}
	subs := []CellSummary{
		mk("maws-engine", 1000, 900),
		mk("gws", 800, 100),
		mk("nbio", 700, 500),
	}
	m := projectDefault(subs)
	if len(m.Workloads) != 1 {
		t.Fatalf("expected 1 workload, got %d", len(m.Workloads))
	}
	wv := m.Workloads[0]

	// Find the b_per_op supporting table (echo has it) and its MetricDef
	var supp *MetricTable
	for i := range wv.Tables {
		if wv.Tables[i].Metric.Metric == "b_per_op" {
			supp = &wv.Tables[i]
		}
	}
	if supp == nil {
		t.Fatal("no b_per_op supporting table found for echo")
	}
	if !supp.Metric.LowerBetter {
		t.Fatalf("b_per_op MetricDef must be lower-better, got %+v", supp.Metric)
	}

	// Rebuild the same rowEntry to compute the oracle groupBests on b_per_op
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": subs[0], "gws": subs[1], "nbio": subs[2],
	}}
	want := groupBests(r, wv.Columns, "b_per_op", true) // lower-better direction

	got := map[string]bool{}
	for lib, c := range supp.Rows[0].Cells {
		if c.IsBest {
			got[lib] = true
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("supporting b_per_op IsBest = %v, groupBests = %v", got, want)
	}
	// Concretely: gws wins allocations (lowest b_per_op), not the throughput winner
	// maws-engine - proving the supporting table bolds on its own direction
	if !got["gws"] || got["maws-engine"] {
		t.Errorf("b_per_op bold set = %v, want gws (lowest) not maws-engine (throughput winner)", got)
	}
	// Supporting tables use the same chart-eligibility rules as headline tables
	for lib, c := range supp.Rows[0].Cells {
		if c.Value != nil && c.Plot == nil {
			t.Errorf("supporting OK cell %q must carry a Plot (per-table charts)", lib)
		}
	}
}

// hasFlag reports whether a cell carries a given honesty flag
func hasFlag(c Cell, flag string) bool {
	for _, f := range c.Flags {
		if f == flag {
			return true
		}
	}
	return false
}

// TestBimodalSoleLeaderNeedsNoNoisyFlagToBeSuppressed pins the suppression to bimodality
// itself rather than to two flags agreeing. A real bimodal summary is always Noisy, so only a
// hand-built fixture reaches the other state - and a fixture that bolds a sole bimodal leader
// asserts a rendering the pipeline cannot emit.
func TestBimodalSoleLeaderNeedsNoNoisyFlagToBeSuppressed(t *testing.T) {
	const m = "b_per_op" // lower is better
	cols := []string{"maws-conn", "gws"}
	bimodalOnly := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
		m:     {N: 5, Median: 200000, Bimodal: true, ModeHi: 400000, ModeLo: 100000, ModeHiN: 3, ModeLoN: 2},
		"ops": {N: 5, Median: 1e6},
	}}
	if bimodalOnly.Metrics[m].Noisy {
		t.Fatal("fixture invariant broken: this fixture is exactly the state where Noisy is not set")
	}
	r := rowEntry{byLib: map[string]CellSummary{"gws": bimodalOnly}}
	if !rankNoisy(bimodalOnly, m) {
		t.Error("rankNoisy must count bimodality on its own, the way stat.Summarize does")
	}
	if got := groupBests(r, cols, m, true); len(got) != 0 {
		t.Errorf("bold set = %v, want none: a sole bimodal leader is not crowned, and that cannot depend "+
			"on a second flag having been set beside Bimodal", got)
	}
}
