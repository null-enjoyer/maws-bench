package report

import (
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// Glance projection must preserve the ranking decisions asserted by the glance fixtures

// evLoop returns the event-loop comparison group
func evLoop() libGroup { return groupNamed(groupEpoll) }

// gpcLoop returns the goroutine-per-connection group used by three-member fixtures
func gpcLoop() libGroup { return groupNamed(groupGPC) }

// groupNamed returns the comparison group carrying this label. A test says which group it is
// about. An index into comparisonGroups says which position that group happens to sit at, and
// reads as an assertion about the order of that slice instead.
func groupNamed(label string) libGroup {
	for _, grp := range comparisonGroups {
		if grp.label == label {
			return grp
		}
	}
	panic("no comparison group labelled " + label)
}

// glanceCell projects one group's summary cell for a row+glance-metric, the same way
// projectGlanceRows wires it (via the MetricDef the catalog carries)
func glanceCell(r rowEntry, cols []string, grp libGroup, md MetricDef, base string) Cell {
	return projectGlanceCell(r, cols, grp, md, base)
}

// TestGlanceProjectedSubjectAndVerdict verifies the projected summary cell: the subject
// is the group's baseline (not its leader), the verdict is the signed percent against
// its nearest measured rival, no absolute value is displayed, and there is no Plot
func TestGlanceProjectedSubjectAndVerdict(t *testing.T) {
	const mb = "mb_per_sec" // higher is better
	cols := []string{"maws-engine", "nbio"}
	md := MetricDef{Metric: mb, LowerBetter: false}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCell(mb, 2292.6),
		"nbio":         okCell(mb, 2028.0),
	}}

	// The baseline is the subject even when it trails: nbio reads -12% vs the leader
	c := glanceCell(r, cols, evLoop(), md, "nbio")
	if c.Lib != "nbio" {
		t.Errorf("cell subject = %q, want the baseline nbio (not the leader)", c.Lib)
	}
	if !c.Present {
		t.Error("a baseline with a rankable value must yield a present cell")
	}
	if c.Core != "-13%" {
		t.Errorf("trailing baseline Core = %q, want -13%%", c.Core)
	}
	if c.Suffix != " (maws-engine)" {
		t.Errorf("Suffix = %q, want ' (maws-engine)' (the comparison target)", c.Suffix)
	}
	// The summary states a gap, not a value: no absolute, and no payload for one
	if c.Core == "2028.0 MB/s" || c.Suffix == "2028.0 MB/s" {
		t.Errorf("the summary cell must carry no absolute value, got %q%q", c.Core, c.Suffix)
	}
	if c.Value != nil {
		t.Errorf("a summary cell must carry no Value (nothing reads it), got %v", *c.Value)
	}
	if c.Plot != nil {
		t.Error("glance cells carry no Plot (the glance section has no chart)")
	}

	// The leading baseline is compared to the runner-up instead
	lead := glanceCell(r, cols, evLoop(), md, "maws-engine")
	if lead.Core != "+13%" || lead.Suffix != " (nbio)" {
		t.Errorf("leading baseline = %q%q, want '+13%%' vs nbio", lead.Core, lead.Suffix)
	}
}

// TestGlanceProjectedLoadLimited verifies a baseline with no measured (non-client-bound)
// value projects to a non-present "load-limited" cell, not a percent off a bound
func TestGlanceProjectedLoadLimited(t *testing.T) {
	const mb = "mb_per_sec"
	cols := []string{"maws-engine", "nbio"}
	md := MetricDef{Metric: mb, LowerBetter: false}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": cbCell(mb, 1500),
		"nbio":         okCell(mb, 1800),
	}}
	c := glanceCell(r, cols, evLoop(), md, "maws-engine")
	if c.Present {
		t.Error("a client-bound baseline is load-limited (not present)")
	}
	if c.Core != "load-limited" {
		t.Errorf("load-limited Core = %q, want %q", c.Core, "load-limited")
	}
	if c.Lib != "" {
		t.Errorf("load-limited cell must name no subject, got %q", c.Lib)
	}
	if c.Value != nil {
		t.Errorf("load-limited cell must carry no Value, got %v", *c.Value)
	}
}

// TestGlanceCaptionDoesNotDenyTheFigureTheTablePrints holds the Results caption to the table
// it captions. A client-bound baseline reads "load-limited" in Results while the table one
// section down prints the bound it measured, bolds it and ranks it, so a caption whose escape
// clause is keyed on the baseline having produced nothing states the opposite of what the
// reader sees. What is missing is a point to state a gap from, not a figure, and the caption
// has to say the one the legend's own bound row says.
func TestGlanceCaptionDoesNotDenyTheFigureTheTablePrints(t *testing.T) {
	const mb = "mb_per_sec"
	ci := func(v float64) stat.Summary {
		return stat.Summary{N: 5, Median: v, CILo: v * 0.98, CIHi: v * 1.02, CIKind: stat.CIKindOrderStat}
	}
	base := mkSummary("maws-engine", "echo", "client_bound", nil)
	base.Reps, base.BoundMetrics = 5, map[string]stat.Summary{mb: ci(1500)}
	rival := mkSummary("nbio", "echo", "ok", map[string]stat.Summary{mb: ci(1800)})
	rival.Reps = 5
	m := Project([]CellSummary{base, rival}, Env{}, false, "", Options{BaseEpoll: "maws-engine"})

	gc := m.Glance[0].Cells[groupEpoll].Cell(m.Baselines[groupEpoll])
	if gc.Present || gc.Core != "load-limited" {
		t.Fatalf("Results cell = %+v, want the non-present load-limited token", gc)
	}
	// Fixture invariant: the table really does print a ranked figure for that same
	// baseline, or a caption denying one could not contradict anything
	tc := m.Workloads[0].Tables[0].Rows[0].Cells["maws-engine"]
	if !tc.Present || tc.Core == "" || tc.Bound == "" || !tc.IsBest {
		t.Fatalf("fixture invariant broken: want the table to print and rank a bound for the "+
			"load-limited baseline, got %+v", tc)
	}

	if !strings.Contains(m.GlanceCaption, "no gap to state") {
		t.Errorf("the Results caption must key its escape clause on the missing gap, got %q", m.GlanceCaption)
	}
	// The phrasings that deny the figure. Not exhaustive - what it pins is that the clause
	// is not written as a claim about what the baseline measured.
	for _, denied := range []string{"produced no", "no figure", "produced nothing", "measured nothing"} {
		if strings.Contains(m.GlanceCaption, denied) {
			t.Errorf("the Results caption says %q, but the table prints %q for the load-limited "+
				"baseline: %q", denied, tc.Core+tc.Suffix, m.GlanceCaption)
		}
	}
}

// TestGlanceProjectedBimodalBaseline verifies a bimodal baseline states no percent - the
// mixture median it would divide by can sit between the modes - and states it in the one
// form every blocked baseline uses, so a reader decoding "(no gap: ...)" from the legend
// finds a rule that covers this cell too
func TestGlanceProjectedBimodalBaseline(t *testing.T) {
	const m = "msgs_per_sec" // churn cycles/s, higher is better
	cols := []string{"maws-engine", "nbio"}
	md := MetricDef{Metric: m, LowerBetter: false}
	bimodal := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
		N: 3, Dropped: 2, Median: 155563, CILo: 154456, CIHi: 156847,
		RawMin: 21409, RawMax: 156847,
		CIKind: stat.CIKindOrderStat, Filtered: true, Noisy: true,
		Bimodal: true, ModeLo: 21514, ModeHi: 155563, ModeLoN: 2, ModeHiN: 3,
	}}}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": bimodal,
		"nbio":         okCellCI(m, 78000, 76000, 80000, false),
	}}
	c := glanceCell(r, cols, evLoop(), md, "maws-engine")
	if c.Core != "" || c.Suffix != " ⚠noisy (no gap: bimodal)" {
		t.Errorf("bimodal baseline = core %q suffix %q, want no percent and ' ⚠noisy (no gap: bimodal)'", c.Core, c.Suffix)
	}
	if c.Value != nil {
		t.Errorf("bimodal baseline must carry no single Value, got %v", *c.Value)
	}
	if !hasFlag(c, "bimodal") || !hasFlag(c, "noisy") {
		t.Errorf("bimodal cell must carry the bimodal + noisy flags, got %v", c.Flags)
	}
}

// TestGlanceProjectedTieAndNoise verifies the CI-aware verdict: overlapping intervals
// render ~tie instead of a percent, and a noisy cell on either side carries a ⚠
func TestGlanceProjectedTieAndNoise(t *testing.T) {
	const mb = "mb_per_sec" // higher is better
	cols := []string{"maws-engine", "nbio"}
	md := MetricDef{Metric: mb, LowerBetter: false}

	overlap := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 2292.6, 2250, 2340, false),
		"nbio":         okCellCI(mb, 2028.0, 2000, 2260, false),
	}}
	if c := glanceCell(overlap, cols, evLoop(), md, "maws-engine"); c.Core != "~tie" {
		t.Errorf("overlapping-CI Core = %q, want ~tie", c.Core)
	}

	noisy := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 2292.6, 2250, 2340, true),
		"nbio":         okCellCI(mb, 2028.0, 2000, 2050, false),
	}}
	c := glanceCell(noisy, cols, evLoop(), md, "maws-engine")
	if c.Core != "+13%" || c.Suffix != "⚠ (nbio)" {
		t.Errorf("noisy verdict = %q%q, want '+13%%' + '⚠ (nbio)'", c.Core, c.Suffix)
	}
	if !hasFlag(c, "noisy") {
		t.Errorf("noisy baseline must carry the noisy flag, got %v", c.Flags)
	}

	clean := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 2292.6, 2250, 2340, false),
		"nbio":         okCellCI(mb, 2028.0, 2000, 2050, false),
	}}
	if c := glanceCell(clean, cols, evLoop(), md, "maws-engine"); c.Suffix != " (nbio)" {
		t.Errorf("clean Suffix = %q, want ' (nbio)' with no ⚠", c.Suffix)
	}
}

// TestGlanceProjectedBoundTargetIsOneSided verifies the comparison target is the best
// other member on the run's own ranking - bounds included - and that a bound target never
// backs a two-sided verdict: the cell carries the bound's tag and an "or worse"
func TestGlanceProjectedBoundTargetIsOneSided(t *testing.T) {
	const mb = "mb_per_sec" // higher is better
	cols := []string{"maws-conn", "gorilla", "coder"}
	md := MetricDef{Metric: mb, LowerBetter: false}

	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 2292.6),
		"gorilla":    cbCell(mb, 2280.0), // out-ranks coder, and can only be higher
		"coder":      okCell(mb, 2000.0),
	}}
	c := glanceCell(r, cols, gpcLoop(), md, "maws-conn")
	if c.Core != "~tie or worse" || c.Suffix != " (gorilla, floor)" {
		t.Errorf("bound-rival verdict = %q%q, want a one-sided verdict against gorilla", c.Core, c.Suffix)
	}
	if strings.Contains(c.Core, "+15%") {
		t.Errorf("verdict = %q, but a bound cannot back a definite lead over the third member", c.Core)
	}

	// Only a bound rival present: it is still the rival, one-sided
	solo := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 2292.6),
		"gorilla":    cbCell(mb, 2280.0),
	}}
	if c := glanceCell(solo, cols, gpcLoop(), md, "maws-conn"); c.Core != "~tie or worse" || c.Suffix != " (gorilla, floor)" {
		t.Errorf("sole bound rival = %q%q, want the one-sided verdict, not a bare name", c.Core, c.Suffix)
	}
}

// TestGlanceProjectedNoiseIsVisible verifies the noise decision reaches the reader on
// every shape of summary cell: the compact ⚠ beside a stated gap, and the long marker
// when there is no rival to hang it on. A noisy cell must never present as clean.
func TestGlanceProjectedNoiseIsVisible(t *testing.T) {
	const m = "msgs_per_sec" // higher is better
	cols := []string{"maws-engine", "nbio"}
	md := MetricDef{Metric: m, LowerBetter: false}

	// Noisy baseline with a rival: the ⚠ rides with the rival's name
	withRival := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 100000, 98000, 102000, true),
		"nbio":         okCellCI(m, 50000, 49000, 51000, false),
	}}
	c := glanceCell(withRival, cols, evLoop(), md, "maws-engine")
	if !strings.Contains(c.Suffix, "⚠") {
		t.Errorf("noisy baseline Suffix = %q, want a ⚠", c.Suffix)
	}
	if !hasFlag(c, "noisy") {
		t.Errorf("noisy baseline must carry the noisy flag, got %v", c.Flags)
	}

	// Noisy baseline alone: the marker must survive the missing rival
	alone := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 100000, 98000, 102000, true),
	}}
	if a := glanceCell(alone, cols, evLoop(), md, "maws-engine"); a.Suffix != " ⚠noisy" {
		t.Errorf("sole noisy baseline Suffix = %q, want ' ⚠noisy'", a.Suffix)
	}
}

// TestGlanceRowsWiredThroughProject verifies the end-to-end wiring: Project emits one
// GlanceRow per (workload,params) with the catalog's glance MetricDef and, per group,
// one cell per candidate baseline with the configured one named
func TestGlanceRowsWiredThroughProject(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "idle", "ok", map[string]stat.Summary{"bytes_per_conn": {Median: 1283}}),
		mkSummary("nbio", "idle", "ok", map[string]stat.Summary{"bytes_per_conn": {Median: 14137}}),
	}
	m := Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	if len(m.Glance) != 1 {
		t.Fatalf("expected 1 glance row, got %d", len(m.Glance))
	}
	gr := m.Glance[0]
	if gr.Workload != "idle" {
		t.Errorf("glance workload = %q, want idle", gr.Workload)
	}
	if gr.Metric.Metric != "bytes_per_conn" || !gr.Metric.LowerBetter {
		t.Errorf("idle glance metric = %+v, want bytes_per_conn lower-better", gr.Metric)
	}
	gc, ok := gr.Cells[groupEpoll]
	if !ok {
		t.Fatalf("missing %s group cells", groupEpoll)
	}
	if gc.Base != "maws-engine" {
		t.Errorf("configured Base = %q, want maws-engine", gc.Base)
	}
	c := gc.Cell(gc.Base)
	// lower-is-better: the leaner baseline reads a positive percent
	if c.Lib != "maws-engine" || c.Core != "+1002%" {
		t.Errorf("event-loop cell = %q core %q, want maws-engine with a positive percent", c.Lib, c.Core)
	}
	if c.Plot != nil {
		t.Error("glance cells carry no Plot")
	}
	// The group that never ran has no cells and falls back to the did-not-run token
	if got := gr.Cells[groupGPC].Cell(""); got.Core != "-" {
		t.Errorf("absent group cell = %q, want -", got.Core)
	}
}

// TestLibFamily pins the family decision site: variants share the base library
// name, everything else is its own family (never gray-area guessing in a view)
func TestLibFamily(t *testing.T) {
	want := map[string]string{
		"maws-engine": "maws", "maws-conn": "maws", "maws-stream": "maws",
		"gorilla": "gorilla", "gorilla-stream": "gorilla",
		"coder": "coder", "coder-stream": "coder",
		"gws": "gws", "nbio": "nbio", "gobwas": "gobwas",
	}
	for key, fam := range want {
		if got := libFamily(key); got != fam {
			t.Errorf("libFamily(%q) = %q, want %q", key, got, fam)
		}
	}
}
