package report

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// This file pins the relative notation: every value is a multiple of its own group's
// baseline and no other's, the projection precomputes one string per candidate baseline,
// and both renderers switch notation without recomputing anything

// ungroupedLib is a library key no comparison group holds. Every provider the harness
// ships belongs to one, so the ungrouped column a report still has to render honestly is
// the one an archived run carries when its provider left the catalog - which is what a
// fixture needing that column has to name.
const ungroupedLib = "unknown-lib"

// TestRelPerGroupNormalisation pins that a cell is normalised against its own group's
// baseline only: a library never carries a ratio against a member of another group,
// because two groups' multiples are not comparable
func TestRelPerGroupNormalisation(t *testing.T) {
	const mb = "mb_per_sec" // higher is better
	cols := []string{"maws-engine", "nbio", "maws-conn", "gorilla", "maws-stream", "gorilla-stream", ungroupedLib}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine":   okCell(mb, 1000),
		"nbio":           okCell(mb, 500),
		"maws-conn":     okCell(mb, 800),
		"gorilla":        okCell(mb, 400),
		"maws-stream":   okCell(mb, 900),
		"gorilla-stream": okCell(mb, 450),
		ungroupedLib:     okCell(mb, 600),
	}}
	cells := projectRowCells(r, cols, mb, false)

	// Within the event-loop group: nbio against maws-engine and against itself
	if got := cells["nbio"].Rel["maws-engine"]; got != "x0.50" {
		t.Errorf("nbio vs maws-engine = %q, want x0.50", got)
	}
	if got := cells["nbio"].Rel["nbio"]; got != "x1.00" {
		t.Errorf("a cell against itself = %q, want x1.00", got)
	}
	// Across groups: no ratio at all
	if got, ok := cells["nbio"].Rel["maws-conn"]; ok {
		t.Errorf("cross-group ratio nbio vs maws-conn = %q, want none", got)
	}
	if got, ok := cells["gorilla"].Rel["maws-engine"]; ok {
		t.Errorf("cross-group ratio gorilla vs maws-engine = %q, want none", got)
	}
	// Within the goroutine group: gorilla against maws-conn
	if got := cells["gorilla"].Rel["maws-conn"]; got != "x0.50" {
		t.Errorf("gorilla vs maws-conn = %q, want x0.50", got)
	}
	// The streaming-API group normalises inside itself like any other, and its members
	// carry no ratio against the message-based libraries they are variants of
	if got := cells["gorilla-stream"].Rel["maws-stream"]; got != "x0.50" {
		t.Errorf("gorilla-stream vs maws-stream = %q, want x0.50", got)
	}
	if got, ok := cells["gorilla-stream"].Rel["gorilla"]; ok {
		t.Errorf("cross-group ratio gorilla-stream vs gorilla = %q, want none", got)
	}
	// A column in no group carries no ratio against anything, and anchors none either
	if len(cells[ungroupedLib].Rel) != 0 {
		t.Errorf("an ungrouped cell = %v, want no multiple at all", cells[ungroupedLib].Rel)
	}
	if got, ok := cells["maws-stream"].Rel[ungroupedLib]; ok {
		t.Errorf("ratio against an ungrouped column = %q, want none", got)
	}
}

// TestRelIsRawRatioNotGoodnessOriented pins that a table ratio is value/baseline, read
// with the caption's direction: on a lower-is-better metric a slower cell reads above
// 1.00, unlike the Results percent which is goodness-oriented
func TestRelIsRawRatioNotGoodnessOriented(t *testing.T) {
	const p99 = "p99_ns" // lower is better
	cols := []string{"maws-engine", "nbio"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCell(p99, 100),
		"nbio":         okCell(p99, 166),
	}}
	cells := projectRowCells(r, cols, p99, true)
	if got := cells["nbio"].Rel["maws-engine"]; got != "x1.66" {
		t.Errorf("slower cell = %q, want x1.66 (1.66x the p99, i.e. worse)", got)
	}
}

// TestRelKeepsBoundTagAndSuppressedCells pins what survives the notation switch: the
// (floor)/(ceiling) tag rides with the multiple, while a floored, bimodal or unrankable
// cell offers no ratio and keeps its absolute text in either mode. (The bimodal arm is
// exercised here as well as by TestRelBaseSkipsBimodal and the model invariants.)
func TestRelKeepsBoundTagAndSuppressedCells(t *testing.T) {
	const m = "msgs_per_sec" // higher is better -> a bound is a floor
	cols := []string{"maws-engine", "nbio"}
	bnd := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 100000, 98000, 102000, false),
		"nbio":         cbCellCI(m, 50000, 49000, 51000, false),
	}}
	cells := projectRowCells(bnd, cols, m, false)
	if got := cells["nbio"].Rel["maws-engine"]; got != "x0.50 (floor)" {
		t.Errorf("bound cell = %q, want the multiple plus its (floor) tag", got)
	}

	// Below the measurement floor: ≈0 is harness noise, so it anchors and offers nothing
	floored := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			"ops":           {Median: 1000},
			"allocs_per_op": {N: 5, Median: 0.1},
		}},
		"nbio": okCell("allocs_per_op", 50),
	}}
	fc := projectRowCells(floored, cols, "allocs_per_op", true)
	if fc["maws-engine"].Core != "≈0" {
		t.Fatalf("fixture must be below the measurement floor, got Core %q", fc["maws-engine"].Core)
	}
	if len(fc["maws-engine"].Rel) != 0 {
		t.Errorf("a floored cell must offer no ratio, got %v", fc["maws-engine"].Rel)
	}
	if got := fc["nbio"].Rel["maws-engine"]; got != "" {
		t.Errorf("a floored baseline must anchor nothing, got %q", got)
	}
	// It still renders in relative mode - as its absolute
	if got := mdCell(fc["maws-engine"], "maws-engine", false); !strings.Contains(got, "≈0") {
		t.Errorf("floored cell in relative mode = %q, want the ≈0 absolute", got)
	}

	// A bimodal cell offers no ratio in either direction: its median belongs to neither mode
	bi := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
			N: 5, Median: 80000, Bimodal: true, ModeLo: 20000, ModeHi: 140000, ModeLoN: 2, ModeHiN: 3,
		}}},
		"nbio": okCell(m, 50000),
	}}
	bc := projectRowCells(bi, cols, m, false)
	if len(bc["maws-engine"].Rel) != 0 {
		t.Errorf("a bimodal cell must offer no ratio, got %v", bc["maws-engine"].Rel)
	}
	if got := bc["nbio"].Rel["maws-engine"]; got != "" {
		t.Errorf("a bimodal baseline must anchor nothing, got %q", got)
	}
}

// TestMarkdownValuesModeSwitch pins the md notation switch: the same model renders
// multiples by default and absolutes under --values absolute, with the bold scope, the
// CI suffix and the caption following the mode
func TestMarkdownValuesModeSwitch(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 1000, N: 5}}),
		mkSummary("nbio", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 500, N: 5}}),
	}
	rel := string(RenderMarkdown(Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine"})))
	abs := string(RenderMarkdown(Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine", Absolute: true})))

	if !strings.Contains(rel, "**x1.00**") || !strings.Contains(rel, "x0.50") {
		t.Errorf("relative render missing the multiples:\n%s", rel)
	}
	if strings.Contains(rel, "500.0 MB/s") {
		t.Errorf("relative render should not print the absolute:\n%s", rel)
	}
	if !strings.Contains(rel, "Multiples of each group's baseline where one could anchor (event loop - maws-engine)") {
		t.Errorf("relative render must state its baseline:\n%s", rel)
	}

	if !strings.Contains(abs, "**1000.0 MB/s**") || !strings.Contains(abs, "500.0 MB/s") {
		t.Errorf("absolute render missing the raw values:\n%s", abs)
	}
	if strings.Contains(abs, "x0.50") {
		t.Errorf("absolute render should not print multiples:\n%s", abs)
	}
	if !strings.Contains(abs, "Absolutes; `--values relative` divides") {
		t.Errorf("absolute render must state its notation:\n%s", abs)
	}

	// The Results section is a signed percent in both modes: it has no notation switch
	for _, out := range []string{rel, abs} {
		if !strings.Contains(out, "maws-engine +100% (nbio)") {
			t.Errorf("Results cell must be the signed percent in either mode:\n%s", out)
		}
	}
}

// TestHTMLCarriesNotationState pins what the client needs to open in the same notation
// as its report.md sibling and to switch without recomputing: the baselines, the mode,
// the per-baseline cell strings, and one relative chart spec per panel
func TestHTMLCarriesNotationState(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 1000, CILo: 990, CIHi: 1010, N: 5}}),
		mkSummary("nbio", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 500, CILo: 495, CIHi: 505, N: 5}}),
	}
	m := Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine", Absolute: true})
	if m.Baselines[groupEpoll] != "maws-engine" {
		t.Errorf("model baselines = %v, want the event-loop entry", m.Baselines)
	}
	if !m.Absolute {
		t.Error("the model must record the absolute mode the run was rendered in")
	}
	if m.ChartNote == "" {
		t.Error("the model must carry the relative-chart caveat for the client to print")
	}

	out, err := RenderHTML(m)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	html := string(out)

	body, ok := extractScriptBody(html, `<script type="application/json" id="report-model"`)
	if !ok {
		t.Fatal("no report-model script block found")
	}
	var back Model
	if err := json.Unmarshal([]byte(body), &back); err != nil {
		t.Fatalf("embedded model does not parse: %v", err)
	}
	if back.Baselines[groupEpoll] != "maws-engine" || !back.Absolute {
		t.Errorf("embedded notation state = %v/%v, want maws-engine/absolute", back.Baselines, back.Absolute)
	}
	cell := back.Workloads[0].Tables[0].Rows[0].Cells["nbio"]
	if cell.Rel["maws-engine"] != "x0.50" {
		t.Errorf("embedded cell must carry its per-baseline multiple, got %v", cell.Rel)
	}

	// Every panel ships both notations, so the browser never builds an axis or a format
	relSpec, ok := extractScriptBody(html, `<script type="application/json" class="chart-spec-rel"`)
	if !ok {
		t.Fatal("no relative chart spec emitted")
	}
	var spec map[string]any
	if err := json.Unmarshal([]byte(relSpec), &spec); err != nil {
		t.Fatalf("relative chart spec is not valid JSON: %v", err)
	}
	if !strings.Contains(relSpec, relativeUnit) {
		t.Errorf("relative spec must label its axis %q: %s", relativeUnit, relSpec)
	}
	absSpec, _ := extractScriptBody(html, `<script type="application/json" class="chart-spec" `)
	if strings.Contains(absSpec, relativeUnit) {
		t.Errorf("absolute spec must keep the metric's own unit: %s", absSpec)
	}
}

// TestRelativeChartSpecDropsDurationScaling pins that a relative duration panel carries
// no ns->ms calculate: the multiples are unitless, and dividing them again would state
// numbers a thousand times off
func TestRelativeChartSpecDropsDurationScaling(t *testing.T) {
	cols := []string{"maws-engine", "nbio"}
	wv := WorkloadView{Key: "latency", Columns: cols, Tables: []MetricTable{{
		Metric: MetricDef{Metric: "p99_ns", Label: "client-observed application RTT p99", LowerBetter: true},
		Rows: []TableRow{{Label: "1KiB", Cells: map[string]Cell{
			"maws-engine": {Lib: "maws-engine", Present: true, Value: ptrF(2e6), Plot: &PlotPoint{Value: 2e6, CILo: 1.9e6, CIHi: 2.1e6}},
			"nbio":         {Lib: "nbio", Present: true, Value: ptrF(4e6), Plot: &PlotPoint{Value: 4e6, CILo: 3.9e6, CIHi: 4.1e6}},
		}}},
	}}}

	abs, ok := chartFor(wv, wv.Tables[0], "", nil, nil, false)
	if !ok {
		t.Fatal("expected an absolute spec")
	}
	if len(abs.Transform) == 0 {
		t.Error("an absolute ns panel must scale to a readable time unit")
	}
	rel, ok := chartFor(wv, wv.Tables[0], "", nil, nil, true)
	if !ok {
		t.Fatal("expected a relative spec")
	}
	if len(rel.Transform) != 0 {
		t.Errorf("a relative panel must carry no time scaling, got %+v", rel.Transform)
	}
	if rel.Layer[0].Encoding.Y.Field != "value" {
		t.Errorf("relative y field = %q, want the raw pushed value", rel.Layer[0].Encoding.Y.Field)
	}
	if rel.Layer[0].Encoding.Y.Title != relativeUnit {
		t.Errorf("relative y title = %v, want %q", rel.Layer[0].Encoding.Y.Title, relativeUnit)
	}
	// A relative bar's hovered value is the cell's own multiple, echoed as text, so the panel
	// declares no number format at all - not on the tooltip and not on an axis, where a format
	// would state a precision the table never claims for a figure of its own
	got := rel.Layer[0].Encoding.Tooltip
	if len(got) == 0 {
		t.Fatal("relative bar layer carries no tooltip")
	}
	last := got[len(got)-1]
	if last.Field != relTextField || last.Type != "nominal" || last.Format != "" {
		t.Errorf("relative tooltip value field = %+v, want the nominal %q with no format", last, relTextField)
	}
	blob, err := json.Marshal(rel)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), `"format":`) {
		t.Errorf("a relative bar panel must declare no number format:\n%s", blob)
	}
}

// TestRelativeChartTitleDoesNotStateAUnitItDoesNotDraw pins the panel title against its
// own axis. A chart is one graphic: a title reading "client-observed application RTT p99" over bars whose
// axis reads "x baseline" states a unit the panel does not plot, and unlike a table the
// reader cannot see the two claims side by side to reconcile them.
func TestRelativeChartTitleDoesNotStateAUnitItDoesNotDraw(t *testing.T) {
	cols := []string{"maws-engine", "nbio"}
	pt := func(v float64) Cell {
		return Cell{Lib: "x", Present: true, Value: ptrF(v), Plot: &PlotPoint{Value: v, CILo: v * 0.95, CIHi: v * 1.05}}
	}
	row := func(label string, a, b float64) TableRow {
		return TableRow{Label: label, SizeLabel: label, Cells: map[string]Cell{
			"maws-engine": pt(a), "nbio": pt(b),
		}}
	}
	wv := WorkloadView{Key: "latency", Columns: cols, Tables: []MetricTable{{
		Metric: MetricDef{Metric: "p99_ns", Label: "client-observed application RTT p99", LowerBetter: true},
		Rows:   []TableRow{row("1KiB", 2e6, 4e6), row("64KiB", 3e6, 5e6)},
	}}}
	groups := map[string]string{"maws-engine": groupEpoll, "nbio": groupEpoll}

	for _, tc := range []struct {
		what string
		spec func(relative bool) (vlSpec, bool)
	}{
		{"detail", func(relative bool) (vlSpec, bool) {
			return chartFor(wv, wv.Tables[0], groupEpoll, groups, nil, relative)
		}},
		{"summary", func(relative bool) (vlSpec, bool) {
			s, _, ok := summaryChartFor(wv, groupEpoll, groups, nil, relative)
			return s, ok
		}},
	} {
		abs, ok := tc.spec(false)
		if !ok {
			t.Fatalf("%s: expected an absolute spec", tc.what)
		}
		if abs.Title != "Latency client-observed application RTT p99 — "+groupEpoll {
			t.Errorf("%s absolute title = %q, want the metric's own name", tc.what, abs.Title)
		}
		rel, ok := tc.spec(true)
		if !ok {
			t.Fatalf("%s: expected a relative spec", tc.what)
		}
		if !strings.Contains(rel.Title, "multiple of the baseline") {
			t.Errorf("%s relative title = %q, want it to say the panel plots multiples", tc.what, rel.Title)
		}
	}
}

// TestAbsentGroupHasNoColumn pins that a concurrency group nobody in the run belongs to
// gets no summary column and no cells - it is not a "load-limited" column implying a
// contest that never existed
func TestAbsentGroupHasNoColumn(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 1000}}),
		mkSummary("nbio", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 500}}),
	}
	m := Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	if len(m.Groups) != 1 || m.Groups[0].Label != groupEpoll {
		t.Fatalf("groups = %+v, want only the event-loop group", m.Groups)
	}
	if _, ok := m.Glance[0].Cells[groupGPC]; ok {
		t.Errorf("an absent group must carry no glance cells, got %v", m.Glance[0].Cells)
	}
	md := string(RenderMarkdown(m))
	// Scoped to the Results section: the footnotes name the goroutine group deliberately,
	// to say which side of the split gws is on
	results := md[strings.Index(md, "## Results"):]
	results = results[:strings.Index(results[len("## Results"):], "\n## ")]
	if strings.Contains(results, groupGPC) {
		t.Errorf("the Results table must not carry a column for a group nobody ran:\n%s", results)
	}
	if !strings.Contains(md, "| workload | params | event loop |") {
		t.Errorf("the Results header must be exactly the present group labels:\n%s", md)
	}
}

// TestPctTextSignAndZero pins the summary percent formatting: an explicit sign that a
// sub-half-percent gap never loses, "+0%" reserved for a genuine dead heat, and an
// extreme ratio still printable
func TestPctTextSignAndZero(t *testing.T) {
	cases := map[float64]string{
		30.4:  "+30%",
		-18.6: "-19%",
		0.4:   "+0.4%", // a real gap keeps its sign rather than rounding into a fake tie
		-0.4:  "-0.4%",
		0:     "+0%",
		1e12:  "+1000000000000%",
	}
	for pct, want := range cases {
		if got := pctText(pct); got != want {
			t.Errorf("pctText(%v) = %q, want %q", pct, got, want)
		}
	}
}

// printAsZeroRows has a baseline above the per-op measurement floor that rounds
// to "0.0" in the absolute view and cannot serve as a relative divisor
func printAsZeroRows() (cols []string, rows []rowEntry) {
	const m = "allocs_per_op"
	return []string{"maws-conn", "gorilla"}, []rowEntry{{
		cell: result.Cell{Size: 4096, Conns: 100},
		byLib: map[string]CellSummary{
			// ops is high enough that 0.000877 clears the control-plane floor (600/ops)
			"maws-conn": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
				"ops": {Median: 1e9}, m: {N: 5, Median: 0.000877, CILo: 0.0008, CIHi: 0.00095, CIKind: stat.CIKindOrderStat},
			}},
			"gorilla": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
				"ops": {Median: 1e6}, m: {N: 5, Median: 20.1, CILo: 20, CIHi: 20.2, CIKind: stat.CIKindOrderStat},
			}},
		},
	}}
}

// TestRelBaseRefusesAValueTheReportPrintsAsZero pins the magnitude guard on the
// denominator. The measurement floor is not the only threshold that matters: a value
// above it can still be one the report will only ever print as 0, and dividing by that
// manufactures a multiple out of a figure the reader cannot see - to seven significant
// digits, beside an absolute view that reads "0.0". Two cells of identical physical
// character then land on opposite sides of one threshold, one refused as noise and the
// other used as a precise reference point.
func TestRelBaseRefusesAValueTheReportPrintsAsZero(t *testing.T) {
	const m = "allocs_per_op"
	cols, rows := printAsZeroRows()
	r := rows[0]

	// The fixture really is above the floor: the floor rule alone would let it anchor
	su := r.byLib["maws-conn"].Metrics[m]
	if belowMeasurementFloor(r.byLib["maws-conn"], m, su) {
		t.Fatal("fixture invariant broken: the baseline must be above the measurement floor")
	}
	if !belowStatedResolution(m, su.Median) {
		t.Fatalf("fixture invariant broken: the baseline must sit under the metric's stated resolution, got %v", su.Median)
	}

	if _, ok := relBaseValue(r, "maws-conn", m); ok {
		t.Error("a baseline the report prints as 0 must anchor no ratio")
	}
	tbl := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols, rows, map[string]bool{})
	cell := tbl.Rows[0].Cells["gorilla"]
	if got, ok := cell.Rel["maws-conn"]; ok {
		t.Errorf("multiple against a print-as-zero baseline = %q, want none", got)
	}
	if got := mdCell(cell, "maws-conn", false); !strings.Contains(got, "20.1") {
		t.Errorf("relative-mode cell = %q, want the absolute it falls back to", got)
	}
	// The caption has to say which threshold was hit, in the reader's terms
	a := tbl.Anchors["maws-conn"]
	if a.Anchored || a.SoleBase {
		t.Errorf("anchor = %+v, want nothing anchored", a)
	}
	// ... in terms the table beneath it does not contradict. The absolute notation states
	// this same figure, widened to four digits, so a reason saying the figure is under the
	// resolution the metric is stated at collides with the cell right under the caption:
	// what it is under is the precision the column is ordinarily read at, and "ordinary
	// precision" is the legend's own name for exactly that, in the entry that documents the
	// widening. The two have to keep using one word for one thing.
	const precision = "ordinary precision"
	if !strings.Contains(a.Reason, precision) {
		t.Errorf("anchor reason = %q, want it to name the %s the figure rounds to nothing at", a.Reason, precision)
	}
	if abs := formatMetric(m, su.Median); abs == metricText(m, 0) {
		t.Fatalf("fixture invariant broken: the absolute notation must state this figure, and it "+
			"prints %q - with nothing stated the caption has nothing to collide with", abs)
	}
	explained := false
	for _, e := range projectLegend(legendFacts{multiples: true, results: true, bold: true}) {
		if strings.Contains(e.Meaning, precision) {
			explained = true
		}
	}
	if !explained {
		t.Errorf("no legend entry explains the %q the anchor reason leans on", precision)
	}
}

// TestRelFormatStatesOnlyWhatTheInputsBack pins how precise a multiple is allowed to
// look, at both ends. Two decimals carry about three significant digits only between
// x0.10 and x100: above it a five-figure ratio printed that way claims seven digits no
// cell's interval backs, below it they carry one, so "x0.03" would state a 29x gap and a
// 40x gap identically and "x0.00" would read as a zero, colliding with the report's own
// below-floor notation.
func TestRelFormatStatesOnlyWhatTheInputsBack(t *testing.T) {
	cases := []struct {
		v, base float64
		want    string
	}{
		{1000, 1000, "x1.00"}, // the anchor's own cell, the token every caption points at
		{500, 1000, "x0.50"},
		{166, 100, "x1.66"},
		{2758, 100, "x27.58"},
		{3.12, 100, "x0.0312"}, // two decimals here would round a 32x gap to a 33x one
		{20.1, 0.000877, "x2.29e+04"},
		{9982945, 3.73, "x2.68e+06"},
		{4, 9982945, "x4.01e-07"},
		{2.1, 1000, "x0.0021"},
	}
	for _, tc := range cases {
		got, ok := relText(tc.v, tc.base, "")
		if !ok || got != tc.want {
			t.Errorf("relText(%v, %v) = %q (ok=%v), want %q", tc.v, tc.base, got, ok, tc.want)
		}
	}
	// The bound tag still rides with the value, whatever the magnitude
	if got, _ := relText(20.1, 0.000877, " (floor)"); got != "x2.29e+04 (floor)" {
		t.Errorf("extreme multiple lost its bound tag: %q", got)
	}

	// The property behind the two branches, over nine decades either side of x1.00: a
	// reader may take a printed multiple at face value. It never sits further from the
	// true ratio than the coarsest point of the two-decimal window does (x0.10, where
	// two decimals are worth 4.7%). Widening that window downwards breaks this: at
	// x0.015 two decimals are 33% out, which is the difference between a 67x gap and a
	// 100x one.
	for exp := -9; exp <= 9; exp++ {
		for _, mant := range []float64{1.005, 1.049, 1.5, 2.5, 3.12, 5.67, 9.87} {
			ratio := mant * math.Pow(10, float64(exp))
			s := relFormat(ratio)
			got, err := strconv.ParseFloat(s, 64)
			if err != nil {
				t.Fatalf("relFormat(%g) = %q, which is not a number", ratio, s)
			}
			if off := math.Abs(got-ratio) / ratio; off > 0.05 {
				t.Errorf("relFormat(%g) = %q, off by %.1f%%", ratio, s, off*100)
			}
		}
	}
}

// TestRelBaseRefusesBound pins that a one-sided client-bound baseline anchors no ratio:
// dividing by a bound yields a bound, not the plain multiple it would read as. The
// Results cell already calls such a baseline load-limited, and the tables agree.
func TestRelBaseRefusesBound(t *testing.T) {
	const m = "msgs_per_sec" // higher is better, a sound one-sided bound metric
	cols := []string{"maws-engine", "nbio"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": cbCellCI(m, 100000, 98000, 102000, false), // client-bound floor
		"nbio":         okCellCI(m, 50000, 49000, 51000, false),
	}}
	if _, ok := relBaseValue(r, "maws-engine", m); ok {
		t.Error("a client-bound cell must not anchor a ratio")
	}
	cells := projectRowCells(r, cols, m, false)
	if got := cells["nbio"].Rel["maws-engine"]; got != "" {
		t.Errorf("ratio against a bound baseline = %q, want none", got)
	}
	// The bound cell itself still reads relative to a measured baseline, tag and all
	if got := cells["maws-engine"].Rel["nbio"]; got != "x2.00 (floor)" {
		t.Errorf("bound cell against a measured baseline = %q, want x2.00 (floor)", got)
	}
}

// TestGlanceDegenerateRivalHasNoPercent pins that a rival with a non-positive value
// yields no percent at all: "+0%" there would read as a measured dead heat, when in
// fact no ratio exists
func TestGlanceDegenerateRivalHasNoPercent(t *testing.T) {
	const mb = "mb_per_sec" // higher is better, so the rival is the denominator
	cols := []string{"maws-engine", "nbio"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCell(mb, 1000),
		"nbio":         okCell(mb, 0),
	}}
	c := projectGlanceCell(r, cols, evLoop(), MetricDef{Metric: mb}, "maws-engine")
	// No percent - and, since nbio is the ranked rival, the cell names it and what stands in
	// the way rather than reading as the sole-entrant cell
	if c.Core != "" || c.Suffix != " (nbio, measures 0)" {
		t.Errorf("degenerate rival = core %q suffix %q, want no verdict and the named cause", c.Core, c.Suffix)
	}
	if _, ok := marginPct(1000, 0, false); ok {
		t.Error("marginPct must report a non-positive denominator as having no percent")
	}
	if _, ok := marginPct(0, 1000, true); ok {
		t.Error("marginPct must report a non-positive subject as having no percent on a lower-better metric")
	}
}

// TestTableAnchorsDecideTheCaption pins the facts a caption is folded from, decided once
// in the projection: whether a group's cells really compare libraries, why they do not
// when they do not, and whether the anchor is itself noisy. A caption that re-derived
// this could claim a notation the cells do not use.
func TestTableAnchorsDecideTheCaption(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine", "nbio"}
	rows := []rowEntry{{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 1000, 900, 1100, true), // the anchor, and noisy
		"nbio":         okCell(m, 500),
	}}}
	tbl := projectTable(MetricDef{Metric: m}, cols, rows, map[string]bool{})

	a, ok := tbl.Anchors["maws-engine"]
	if !ok {
		t.Fatalf("no anchor recorded for maws-engine: %v", tbl.Anchors)
	}
	if !a.Anchored || a.SoleBase || a.Reason != "" {
		t.Errorf("anchor = %+v, want anchored with no reason", a)
	}
	if a.NoisyRows != 1 || a.AnchorRows != 1 {
		t.Errorf("anchor = %+v, want 1 noisy row out of 1 anchored: every multiple read against it carries that spread", a)
	}
	if tbl.Ungrouped {
		t.Error("no ungrouped column here, so Ungrouped must be false")
	}

}

// TestAnchorNoiseIsClaimedOnlyWhereItReachedAMultiple pins the noise disclosure to the rows
// that back it. The sentence says every multiple read against the anchor carries its spread,
// so a row where the anchor was noisy but divided nothing - it was itself load-limited there,
// or no other member ran - supports no such claim, and stating it anyway describes rows the
// reader can look up and find clean.
func TestAnchorNoiseIsClaimedOnlyWhereItReachedAMultiple(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine", "nbio"}
	// Row 1: the anchor is clean and a multiple is read against it. Row 2: the anchor is
	// noisy, but it is a one-sided bound there, so it anchors nothing.
	rows := []rowEntry{
		{cell: result.Cell{Conns: 1000}, byLib: map[string]CellSummary{
			"maws-engine": okCellCI(m, 1000, 990, 1010, false),
			"nbio":         okCell(m, 500),
		}},
		{cell: result.Cell{Conns: 5000}, byLib: map[string]CellSummary{
			"maws-engine": {Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{
				m: {N: 5, Median: 800, CILo: 400, CIHi: 1200, Noisy: true},
			}},
			"nbio": okCell(m, 400),
		}},
	}
	tbl := projectTable(MetricDef{Metric: m}, cols, rows, map[string]bool{"conns": true})
	if a := tbl.Anchors["maws-engine"]; a.NoisyRows != 0 {
		t.Errorf("anchor = %+v, want NoisyRows 0: it is noisy only in the row it could not anchor", a)
	}
	// The fixture really does carry a noisy baseline cell, or nothing was suppressed
	if !rankNoisy(rows[1].byLib["maws-engine"], m) {
		t.Fatal("fixture invariant broken: the non-anchoring row's baseline cell must be noisy")
	}
	var b strings.Builder
	b.WriteString(mdValuesCaption(cols, tbl, mdView{baselines: map[string]string{groupEpoll: "maws-engine"}}))
	if got := b.String(); strings.Contains(got, "⚠noisy in") {
		t.Errorf("caption = %q, want no noise claim: no multiple was divided by a noisy cell", got)
	}

	// Noisy in the row that did anchor: the claim is backed, so it is made
	rows[0].byLib["maws-engine"] = okCellCI(m, 1000, 900, 1100, true)
	tbl = projectTable(MetricDef{Metric: m}, cols, rows, map[string]bool{"conns": true})
	if a := tbl.Anchors["maws-engine"]; a.NoisyRows != 1 {
		t.Errorf("anchor = %+v, want NoisyRows 1: the multiples in that row carry its spread", a)
	}
}

// TestCaptionNamesNoGroupThatPrintsNothing pins the other half of "a caption may not claim a
// notation the cells do not use": a group whose every cell is a dash, a skip or a saturation
// is in no notation at all, so naming it as absolute points a reader at raw figures the table
// does not carry. The count that decides this is the group's, not any one baseline's, because
// the branch that needs it is the one where the baseline has no column here to read it from.
func TestCaptionNamesNoGroupThatPrintsNothing(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine", "maws-conn", "gorilla"}
	skipped := CellSummary{Status: "skip", Reason: "no TLS"}
	rows := []rowEntry{{byLib: map[string]CellSummary{
		"maws-engine": okCell(m, 1000),
		// the whole goroutine-per-conn group produces nothing: one skipped, one absent
		"gorilla": skipped,
	}}}
	tbl := projectTable(MetricDef{Metric: m}, cols, rows, map[string]bool{})
	if tbl.FigureRows[groupGPC] != 0 || tbl.FigureRows[groupEpoll] != 1 {
		t.Fatalf("fixture invariant broken: want the goroutine group printing nothing and the event "+
			"loop one printing a figure, got %v", tbl.FigureRows)
	}
	var b strings.Builder
	b.WriteString(mdValuesCaption(cols, tbl, mdView{baselines: map[string]string{groupEpoll: "maws-engine", groupGPC: "maws-conn"}}))
	got := b.String()
	if strings.Contains(got, groupGPC) {
		t.Errorf("caption = %q, want no mention of a group whose every cell prints nothing", got)
	}
	// ... and the group that does print is still named, or the suppression is just silence
	if !strings.Contains(got, groupEpoll) {
		t.Errorf("caption = %q, want the group that prints a figure named", got)
	}

	// The same group, once one of its cells prints: now there really are absolutes to point at
	rows[0].byLib["gorilla"] = okCell(m, 500)
	tbl = projectTable(MetricDef{Metric: m}, cols, rows, map[string]bool{})
	var b2 strings.Builder
	b2.WriteString(mdValuesCaption(cols, tbl, mdView{baselines: map[string]string{groupEpoll: "maws-engine", groupGPC: "maws-conn"}}))
	if got := b2.String(); !strings.Contains(got, "absolutes in "+groupGPC) {
		t.Errorf("caption = %q, want the group named once it prints a figure", got)
	}
}

// TestTableAnchorReasons pins that an unanchored group says what actually happened, in
// the reader's terms. "no comparable value" would be true of all of these and useful in
// none: a measured 0 is the event-loop win, not a missing measurement
func TestTableAnchorReasons(t *testing.T) {
	cols := []string{"maws-engine", "nbio"}
	cases := []struct {
		name   string
		metric string
		base   CellSummary
		want   string
	}{
		{"zero", "goroutines_per_conn", okCell("goroutines_per_conn", 0), "measures 0"},
		{"bound", "msgs_per_sec", cbCell("msgs_per_sec", 100), "is load-limited with a one-sided bound"},
		{"under-load", "p99_ns", CellSummary{Status: "client_bound", Reps: 5, UnderLoadMetrics: map[string]stat.Summary{
			"p99_ns": {N: 5, Median: 30000},
		}}, "is load-limited with an under-load figure"},
		{"bimodal", "mb_per_sec", CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{"mb_per_sec": {
			N: 5, Median: 3000, Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3,
		}}}, "is bimodal"},
		{"skipped", "mb_per_sec", CellSummary{Status: "skip", Reason: "no TLS"}, "produced no value"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows := []rowEntry{{byLib: map[string]CellSummary{
				"maws-engine": tc.base,
				"nbio":         okCell(tc.metric, 500),
			}}}
			tbl := projectTable(MetricDef{Metric: tc.metric}, cols, rows, map[string]bool{})
			a := tbl.Anchors["maws-engine"]
			if a.Anchored || a.SoleBase {
				t.Fatalf("anchor = %+v, want nothing anchored", a)
			}
			if a.Reason != tc.want {
				t.Errorf("reason = %q, want %q", a.Reason, tc.want)
			}
		})
	}

	// A baseline that is the only column with a value anchors only itself, and the
	// caption must say so rather than let a column of ones read as an even contest
	rows := []rowEntry{{byLib: map[string]CellSummary{"maws-engine": okCell("mb_per_sec", 1000)}}}
	tbl := projectTable(MetricDef{Metric: "mb_per_sec"}, []string{"maws-engine"}, rows, map[string]bool{})
	if a := tbl.Anchors["maws-engine"]; !a.SoleBase || a.Anchored {
		t.Errorf("sole-baseline anchor = %+v, want SoleBase", a)
	}
	var b strings.Builder
	b.WriteString(mdValuesCaption([]string{"maws-engine"}, tbl, mdView{baselines: map[string]string{groupEpoll: "maws-engine"}}))
	if got := b.String(); !strings.Contains(got, "Multiples of each group's baseline where one could anchor (event loop - maws-engine)") {
		t.Errorf("caption = %q, want it to name the baseline the column is read against", got)
	}
}

// TestTableAnchorSoleBaseDoesNotDenyOtherValues pins the wording of the sole-anchor
// caption against the case that falsifies "only one library produced a value": a rival
// that produced a value the projection bolds, but no ratio. The caption must claim only
// what it means - that nothing else could anchor.
func TestTableAnchorSoleBaseDoesNotDenyOtherValues(t *testing.T) {
	const m = "bytes_per_conn"
	cols := []string{"maws-conn", "gorilla"}
	rows := []rowEntry{{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(m, 1005, 1000, 1010, false),
		"gorilla": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
			N: 5, Median: 3000, Noisy: true, Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3,
		}}},
	}}}
	tbl := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols, rows, map[string]bool{})
	if a := tbl.Anchors["maws-conn"]; !a.SoleBase {
		t.Fatalf("anchor = %+v, want SoleBase (the bimodal rival anchors nothing)", a)
	}
	if !tbl.Rows[0].Cells["gorilla"].IsBest {
		t.Fatal("fixture invariant broken: the rival must be the group's best, so the caption sits above a bolded value")
	}
	var b strings.Builder
	b.WriteString(mdValuesCaption(cols, tbl, mdView{baselines: map[string]string{groupGPC: "maws-conn"}}))
	got := b.String()
	if strings.Contains(got, "produced a value") {
		t.Errorf("caption = %q, but gorilla did produce a value - it produced no ratio", got)
	}
	if !strings.Contains(got, "Multiples of each group's baseline where one could anchor (goroutine per conn - maws-conn)") {
		t.Errorf("caption = %q, want it to name the baseline the column is read against", got)
	}
}

// TestTableAnchorDisclosesFallbackRows pins the per-row half of the notation contract: a
// table where the baseline anchors some rows and not others is mixed, and an absolute in
// a unitless metric is indistinguishable from a multiple. The projection counts the rows
// that fell back and says why, and the caption states both plus the rule a reader can
// apply per row - scoped to the group the count is about, because the same table prints
// figures outside that group which carry no x and no marker of their own, and an unscoped
// rule is a false claim about every one of them.
func TestTableAnchorDisclosesFallbackRows(t *testing.T) {
	const m = "allocs_per_op"
	cols := []string{"maws-conn", "gorilla", ungroupedLib}
	rows := []rowEntry{
		{cell: result.Cell{Size: 256}, byLib: map[string]CellSummary{
			"maws-conn": okCell(m, 2.0),
			"gorilla":    okCell(m, 4.0),
			ungroupedLib: okCell(m, 6.0),
		}},
		// The baseline is client-bound here, so nothing in this row is normalised
		{cell: result.Cell{Size: 16384}, byLib: map[string]CellSummary{
			"maws-conn": {Status: "client_bound", Reps: 5, UnderLoadMetrics: map[string]stat.Summary{m: {N: 5, Median: 1.8}}},
			"gorilla":    okCell(m, 2.1),
			ungroupedLib: okCell(m, 3.0),
		}},
		// A row that prints no figure at all: it is in no notation, so it is neither a
		// fallback row nor part of the total the fallback count is stated out of
		{cell: result.Cell{Size: 65536}, byLib: map[string]CellSummary{
			"maws-conn": {Status: "skip", Reason: "no TLS"},
			"gorilla":    {Status: "skip", Reason: "no TLS"},
			ungroupedLib: {Status: "skip", Reason: "no TLS"},
		}},
	}
	tbl := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols, rows, map[string]bool{"size": true})
	a := tbl.Anchors["maws-conn"]
	if !a.Anchored {
		t.Fatalf("anchor = %+v, want Anchored (row 1 compares two libraries)", a)
	}
	if a.Fallback != 1 {
		t.Errorf("Fallback = %d, want 1 (the row the baseline could not anchor)", a.Fallback)
	}
	// Three rows, but only two print a figure: a count stated out of three would imply a
	// row in multiples that does not exist
	if tbl.FigureRows[groupGPC] != 2 {
		t.Errorf("FigureRows[%s] = %d, want 2 (the all-skipped row prints nothing)", groupGPC, tbl.FigureRows[groupGPC])
	}
	if len(tbl.Rows) != 3 {
		t.Fatalf("fixture invariant broken: want 3 rows so the denominator can differ from the row count, got %d", len(tbl.Rows))
	}
	if a.FallbackReason != "is load-limited with an under-load figure" {
		t.Errorf("FallbackReason = %q, want the load-limited cause", a.FallbackReason)
	}
	// The fallback row really does carry a bare absolute that reads like a multiple
	if got := tbl.Rows[1].Cells["gorilla"].Core; got != "2.100" {
		t.Fatalf("fixture invariant broken: fallback cell Core = %q, want the unitless absolute 2.100", got)
	}
	// ... and a figure outside the group that carries neither an x nor a marker, in a row the
	// baseline did anchor. This is the cell an unscoped per-cell rule states something false
	// about, so without it the scoping below could not be tested.
	outside := tbl.Rows[0].Cells[ungroupedLib]
	if len(outside.Rel) != 0 || outside.Suffix != "" || outside.Core != "6.000" {
		t.Fatalf("fixture invariant broken: want an ungrouped cell printing a bare figure with no marker, got %+v", outside)
	}
	got := mdValuesCaption(cols, tbl, mdView{baselines: map[string]string{groupGPC: "maws-conn"}})
	for _, want := range []string{
		"Multiples of each group's baseline where one could anchor (goroutine per conn - maws-conn)",
		// ... and the cells outside that group are accounted for as absolutes too
		"absolutes in the ungrouped columns (no group, so no baseline)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("caption = %q, want it to state %q", got, want)
		}
	}
	// The per-cell rule is the legend's, stated once for the whole report. It has to hold for
	// the ungrouped cell above, which carries neither an x nor a marker, so it may not claim
	// that every figure without an x carries one - the caption is what accounts for those.
	var rule string
	for _, e := range projectLegend(legendFacts{multiples: true, results: true, bold: true}) {
		if e.Notation == "`x1.30`" {
			rule = e.Meaning
		}
	}
	if !strings.Contains(rule, "a column whose group has no baseline, or a cell whose own figure cannot back a ratio") {
		t.Errorf("legend rule = %q, want it to decode an absolute without deferring to the caption", rule)
	}
	for _, unwanted := range []string{
		"a figure without it is one this report will not divide",
		"every figure without an `x` carries",
	} {
		if strings.Contains(rule, unwanted) {
			t.Errorf("legend rule = %q, must not claim a per-cell marker for cells that carry none (%q)", rule, unwanted)
		}
	}
}

// TestTableAnchorNamesEveryCauseItCounts pins the caption to the rows it counts. A
// baseline can fail to anchor for one reason in one row and another in the next, and a
// caption that names only the most specific one sits over a row that visibly contradicts
// it - here a row where the same table prints that baseline as a plain under-load figure,
// under a sentence blaming a figure that rounds to nothing.
func TestTableAnchorNamesEveryCauseItCounts(t *testing.T) {
	const m = "b_per_op"
	cols := []string{"maws-conn", "gorilla"}
	rows := []rowEntry{
		// The baseline measures a figure its column's precision does not resolve
		{cell: result.Cell{Size: 256}, byLib: map[string]CellSummary{
			"maws-conn": okCell(m, 0.4202), "gorilla": okCell(m, 5.0),
		}},
		// ... and in the next row it produced only an under-load figure
		{cell: result.Cell{Size: 4096}, byLib: map[string]CellSummary{
			"maws-conn": {Status: "client_bound", Reps: 5, UnderLoadMetrics: map[string]stat.Summary{m: {N: 5, Median: 4.0}}},
			"gorilla":    okCell(m, 6.0),
		}},
		// ... and here it anchors, so the table falls back per row rather than whole
		{cell: result.Cell{Size: 65536}, byLib: map[string]CellSummary{
			"maws-conn": okCell(m, 100), "gorilla": okCell(m, 200),
		}},
	}
	tbl := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols, rows, map[string]bool{"size": true})
	a := tbl.Anchors["maws-conn"]
	if !a.Anchored || a.Fallback != 2 {
		t.Fatalf("anchor = %+v, want 2 fallback rows under an anchored table", a)
	}
	// Each cause has to be visible in the rows the caption sits over, or the fixture is
	// asserting a sentence against nothing
	if got := tbl.Rows[0].Cells["maws-conn"].Core; !strings.HasPrefix(got, "0.4202") {
		t.Fatalf("fixture invariant broken: row 1 must print the baseline's unresolved figure, got %q", got)
	}
	if got := tbl.Rows[1].Cells["maws-conn"].Suffix; !strings.Contains(got, "(under-load)") {
		t.Fatalf("fixture invariant broken: row 2 must print the baseline as an under-load figure, got %q", got)
	}
	want := "rounds to nothing at its column's ordinary precision in 1 row and " +
		"is load-limited with an under-load figure in 1 row"
	if a.FallbackReason != want {
		t.Errorf("FallbackReason = %q, want both causes with the rows each accounts for: %q", a.FallbackReason, want)
	}

	// The whole-table branch states the same mixture: with the anchoring row gone, no row
	// anchors at all and the one reason covering the table has to cover both causes
	whole := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols, rows[:2], map[string]bool{"size": true})
	wa := whole.Anchors["maws-conn"]
	if wa.Anchored || wa.SoleBase {
		t.Fatalf("anchor = %+v, want nothing anchored", wa)
	}
	if wa.Reason != want {
		t.Errorf("Reason = %q, want both causes: %q", wa.Reason, want)
	}

	// A baseline missing from a row is a cause too, and reads as one clause among several
	// rather than as the whole-table sentence it is on its own
	absent := append([]rowEntry{}, rows...)
	absent = append(absent, rowEntry{cell: result.Cell{Size: 262144}, byLib: map[string]CellSummary{
		"gorilla": okCell(m, 300),
	}})
	mixed := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols, absent, map[string]bool{"size": true})
	ma := mixed.Anchors["maws-conn"]
	if ma.Fallback != 3 {
		t.Fatalf("anchor = %+v, want the absent row counted as a third fallback row", ma)
	}
	want3 := "rounds to nothing at its column's ordinary precision in 1 row, " +
		"is load-limited with an under-load figure in 1 row and did not run 1 row"
	if got := ma.FallbackReason; got != want3 {
		t.Errorf("FallbackReason = %q, want the absent row as a clause of its own: %q", got, want3)
	}
	sole := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols,
		[]rowEntry{absent[3], {cell: result.Cell{Size: 512}, byLib: map[string]CellSummary{"gorilla": okCell(m, 7)}}},
		map[string]bool{"size": true})
	if got := sole.Anchors["maws-conn"].Reason; got != "did not run this table" {
		t.Errorf("Reason = %q, want the whole-table wording where absence is the only cause", got)
	}
}

// TestLegendDescribesOnlyThisReport pins the reading legend to the report beneath it. A run
// whose libraries all sit outside a concurrency group prints no multiple, no bold and no
// Results cell, and rows explaining those three would stand two lines above the report's own
// note saying it has none of them - a legend row is a promise of figures a reader then goes
// looking for.
func TestLegendDescribesOnlyThisReport(t *testing.T) {
	const mb = "mb_per_sec"
	notation := func(m Model) map[string]bool {
		out := map[string]bool{}
		for _, e := range m.Legend {
			out[e.Notation] = true
		}
		return out
	}
	glanceClauses := func(m Model) []string {
		var out []string
		for _, e := range m.Legend {
			for _, phrase := range []string{"the Results row above", "In the Results overview", "in the Results overview"} {
				if strings.Contains(e.Meaning, phrase) {
					out = append(out, e.Notation+": "+phrase)
				}
			}
		}
		return out
	}

	loose := Project([]CellSummary{
		mkSummary(ungroupedLib, "echo", "ok", map[string]stat.Summary{mb: {Median: 7, N: 5}}),
		mkSummary(ungroupedLib+"-2", "echo", "ok", map[string]stat.Summary{mb: {Median: 4, N: 5}}),
	}, Env{}, false, "", Options{})
	// The fixture has to be the run the note describes, or the assertions below are about
	// nothing: no group, no bold, no ratio against any candidate baseline
	if loose.GlanceNote == "" || len(loose.Groups) != 0 {
		t.Fatalf("fixture invariant broken: want an ungrouped run standing under its own note, got %d groups and note %q",
			len(loose.Groups), loose.GlanceNote)
	}
	for _, tr := range loose.Workloads[0].Tables[0].Rows {
		for lib, c := range tr.Cells {
			if c.IsBest || len(c.Rel) > 0 {
				t.Fatalf("fixture invariant broken: %s prints a bold or a multiple in an ungrouped run: %+v", lib, c)
			}
		}
	}
	have := notation(loose)
	for _, gone := range []string{"**bold**", "`x1.30`", "`+30%` / `-18%` / `~tie`"} {
		if have[gone] {
			t.Errorf("the legend explains %s in a run that prints none", gone)
		}
	}
	if len(have) == 0 {
		t.Error("the legend explains nothing at all: the entries a run of absolutes does print must stay")
	}
	if got := glanceClauses(loose); len(got) > 0 {
		t.Errorf("legend rows point at a Results overview this run does not have: %v", got)
	}

	// The same legend over a run that has all three: every row is back, and the rows that
	// carry a Results clause carry it again
	grouped := Project([]CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{mb: {Median: 7, N: 5}}),
		mkSummary("nbio", "echo", "ok", map[string]stat.Summary{mb: {Median: 4, N: 5}}),
	}, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	have = notation(grouped)
	for _, want := range []string{"**bold**", "`x1.30`", "`+30%` / `-18%` / `~tie`"} {
		if !have[want] {
			t.Errorf("the legend does not explain %s in a run that prints it", want)
		}
	}
	if len(glanceClauses(grouped)) < 3 {
		t.Errorf("the rows that describe the Results overview lost their clause: %v", glanceClauses(grouped))
	}
}

// TestRelativeCaveatReachesMarkdown pins the caveat that a scaled interval leaves out the
// anchor's spread to report.md, not only the HTML. The legend is the one carrier both
// renderers fold
func TestRelativeCaveatReachesMarkdown(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 1000, N: 5}}),
		mkSummary("nbio", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 500, N: 5}}),
	}
	md := string(RenderMarkdown(Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine"})))
	for _, want := range []string{
		"leaves out the baseline's spread",
		"narrower than the true interval of the ratio",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("report.md must state the relative-interval caveat (%q):\n%s", want, md)
		}
	}
	// The two chart caveats are panel-accurate: the summary panel has no whiskers to
	// describe, so it must not claim any
	m := Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	if strings.Contains(m.SummaryChartNote, "whisker") {
		t.Errorf("the summary caveat must not describe whiskers it never draws: %q", m.SummaryChartNote)
	}
	if !strings.Contains(m.ChartNote, "whisker") {
		t.Errorf("the detail caveat must describe the whiskers it does draw: %q", m.ChartNote)
	}
}

// TestRelativeCICaveatExceptsTheBaseline holds the two wordings of one rule together. A ±
// beside a multiple and a whisker on a relative bar are the same thing - that cell's own
// interval scaled by the baseline's median - so both are narrower than the true interval of
// the ratio, and both stop being narrower on the baseline's own cell, where numerator and
// denominator are one cell: report.md prints its ± beside x1.00 and chartRowsFor draws its
// bar at 1.00 with whiskers, and the spread shown there is the anchor's own. A wording that
// states the rule without the exception is false on that cell. Keying the exception on the
// printed token instead is a second defect: a rival cell whose multiple rounds to x1.00
// would then have its plus/minus read as the anchor's own spread, understating it.
func TestRelativeCICaveatExceptsTheBaseline(t *testing.T) {
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 1000, N: 5}}),
		mkSummary("nbio", "echo", "ok", map[string]stat.Summary{"mb_per_sec": {Median: 500, N: 5}}),
	}
	m := Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	texts := map[string]string{"chart_note": m.ChartNote, "summary_chart_note": m.SummaryChartNote}
	for _, le := range m.Legend {
		texts["legend "+le.Notation] = le.Meaning
	}
	const claim = "narrower than the true interval of the ratio"
	claimed := 0
	for name, s := range texts {
		if !strings.Contains(s, claim) {
			continue
		}
		claimed++
		if !strings.Contains(s, "shown rather than hidden") {
			t.Errorf("%s states the scaled-interval caveat with no exception for the baseline's own "+
				"cell, which is the one cell it is false of: %q", name, s)
		}
		for _, keyed := range []string{"beside `x1.00`", "beside x1.00", "at `x1.00`"} {
			if strings.Contains(s, keyed) {
				t.Errorf("%s keys the exception on the printed token (%q), so it also claims a rival "+
					"cell that rounds to 1.00 shows the anchor's spread: %q", name, keyed, s)
			}
		}
	}
	// Both carriers have to be in the fixture, or fixing one and leaving the other passes
	if claimed != 2 {
		t.Fatalf("fixture invariant broken: the caveat must reach both the reading legend and the "+
			"detail chart note, found it in %d text(s) of %d", claimed, len(texts))
	}
}

// TestBuildKeepsMachineArtifactsOnBaselineError pins the scope boundary: a presentation
// setting must never withhold measurement output. An unresolvable baseline fails the
// report and leaves summary.json / summary.csv / benchmarks.txt regenerated.
func TestBuildKeepsMachineArtifactsOnBaselineError(t *testing.T) {
	dir := t.TempDir()
	raw := `{"lib":"maws-engine","workload":"echo","payload":"random","size":1024,"conns":1,"status":"ok","ops":1000,"duration_ns":1000000000,"mb_per_sec":100}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "raw.jsonl"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Build(dir, Options{}) // no baseline for the event-loop group that ran
	if err == nil {
		t.Fatal("Build must fail when a present group has no baseline")
	}
	if !strings.Contains(err.Error(), "no baseline for the event loop group") {
		t.Errorf("error = %v, want it to name the unresolved group", err)
	}
	for _, name := range []string{"summary.json", "summary.csv", "benchmarks.txt"} {
		if _, statErr := os.Stat(filepath.Join(dir, name)); statErr != nil {
			t.Errorf("%s must still be written: a report setting cannot withhold measurement output (%v)", name, statErr)
		}
	}
	if _, statErr := os.Stat(filepath.Join(dir, "report.md")); statErr == nil {
		t.Error("report.md must not be written from an unresolved baseline")
	}
}

// TestValidateBaselineFields pins the load-time check: a preset's declared baseline must
// belong to the group whose field names it, whoever wrote the file, and the error says
// where a misrouted library actually lives
func TestValidateBaselineFields(t *testing.T) {
	if err := ValidateBaselineFields(Options{BaseEpoll: "maws-engine", BaseGPC: "maws-conn", BaseStream: "maws-stream"}); err != nil {
		t.Errorf("valid fields rejected: %v", err)
	}
	if err := ValidateBaselineFields(Options{}); err != nil {
		t.Errorf("unset fields are a per-run question, not a load-time error: %v", err)
	}
	err := ValidateBaselineFields(Options{BaseEpoll: "gws", BaseGPC: "maws-conn"})
	if err == nil {
		t.Fatal("a goroutine-per-conn library in base_epoll must be rejected at load")
	}
	for _, want := range []string{"base_epoll", "gws", groupEpoll, groupGPC} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q must mention %q", err, want)
		}
	}
	// Every group's field is checked, and each names its own: a stream library in
	// base_gpc is the same defect as a gpc library in base_epoll
	err = ValidateBaselineFields(Options{BaseGPC: "gorilla-stream"})
	if err == nil {
		t.Fatal("a streaming-API library in base_gpc must be rejected at load")
	}
	for _, want := range []string{"base_gpc", "gorilla-stream", groupGPC, groupStream} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q must mention %q", err, want)
		}
	}
	if err := ValidateBaselineFields(Options{BaseEpoll: "maws-egnine", BaseGPC: "maws-conn"}); err == nil {
		t.Error("a typo must be rejected at load, not stamped into a results dir")
	}
}

// bareNumberRE matches a cell core that is nothing but a number - the one shape an absolute
// must never take inside a group whose row is in multiples, because there is nothing left
// in it to tell a reader it is not one
var bareNumberRE = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// anchoredRowFixture has a baseline that anchors every row alongside absolute
// figures: a bimodal mode pair, a below-floor median and a client-bound figure
func anchoredRowFixture() (cols []string, rows []rowEntry) {
	const m = "allocs_per_op"
	// The ungrouped column has no baseline, so it also retains an absolute figure
	cols = []string{"maws-conn", "gorilla", "coder", "gws", ungroupedLib}
	base := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			"ops": {Median: 1e6}, m: {N: 5, Median: v, CILo: v * 0.99, CIHi: v * 1.01, CIKind: stat.CIKindOrderStat},
		}}
	}
	underLoad := CellSummary{Status: "client_bound", Reps: 5, UnderLoadMetrics: map[string]stat.Summary{
		m: {N: 5, Median: 12, CIKind: stat.CIKindOrderStat},
	}}
	return cols, []rowEntry{{
		cell: result.Cell{Size: 1024, Conns: 100},
		byLib: map[string]CellSummary{
			"maws-conn": base(10),
			// bimodal: a mode pair, never a single figure
			"gorilla": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
				"ops": {Median: 1e6},
				m:     {N: 5, Median: 30, Bimodal: true, ModeLo: 10, ModeHi: 50, ModeLoN: 2, ModeHiN: 3},
			}},
			// below the control-plane floor: reads ≈0 and anchors nothing
			"coder":      base(0.0001),
			"gws":        underLoad,
			ungroupedLib: base(7),
		},
	}}
}

// TestNoAbsoluteReadsAsAMultiple checks that multiples start with "x" and
// absolute figures carry a unit or marker, including rows with a valid baseline
func TestNoAbsoluteReadsAsAMultiple(t *testing.T) {
	models := map[string]Model{
		"reviewed fixture": Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions),
	}
	cols, rows := anchoredRowFixture()
	tbl := projectTable(MetricDef{Metric: "allocs_per_op", Label: "allocs/op", LowerBetter: true}, cols, rows, map[string]bool{})
	models["anchored row holding absolutes"] = Model{
		Baselines: map[string]string{groupGPC: "maws-conn"},
		Groups:    []GroupDef{{Label: groupGPC, Members: cols}},
		Workloads: []WorkloadView{{Key: "echo", Columns: cols, Tables: []MetricTable{tbl}}},
	}

	// The three shapes the legend names as the markers an absolute carries in a row that is
	// otherwise in multiples. A figure carrying none of them, and no unit of its own, is one
	// a reader has no way to tell from a multiple.
	markers := []string{"≈0", "⚠bimodal", "(under-load)", "(floor)", "(ceiling)"}
	checked, byUnit, byMarker := 0, 0, 0
	for name, m := range models {
		for _, wv := range m.Workloads {
			for _, t2 := range wv.Tables {
				for _, tr := range t2.Rows {
					for _, grp := range comparisonGroups {
						base := m.Baselines[grp.label]
						// Only a row the baseline anchored: elsewhere the whole group is in
						// absolutes and the caption says so
						if base == "" || tr.Cells[base].Rel[base] == "" {
							continue
						}
						for _, lib := range groupMembers(grp, wv.Columns) {
							c := tr.Cells[lib]
							core := strings.TrimSuffix(strings.TrimPrefix(mdCellCore(c, base, false), "**"), "**")
							if strings.HasPrefix(core, "x") {
								continue // a multiple, by the rule the legend states
							}
							checked++
							if !bareNumberRE.MatchString(core) {
								byUnit++ // a unit, a mode pair, or the cell's own annotation
								continue
							}
							marked := false
							for _, mk := range markers {
								if strings.Contains(core+c.Suffix, mk) {
									marked = true
								}
							}
							if !marked {
								t.Errorf("%s / %s / %s: cell reads %q - a bare figure inside a row in "+
									"multiples, carrying none of %v, so a reader has no way to tell it from "+
									"a multiple", name, t2.Metric.Metric, lib, core+c.Suffix, markers)
								continue
							}
							byMarker++
						}
					}
				}
			}
		}
	}
	// Both arms have to fire, or half the rule is asserted against nothing
	if byUnit == 0 || byMarker == 0 {
		t.Fatalf("fixture invariant broken: the scan needs anchored rows holding absolutes of both "+
			"shapes, got %d cells - %d distinguished by their own text, %d by a marker",
			checked, byUnit, byMarker)
	}

	// The third case: a column in no group has no baseline at all, so its bare absolute sits
	// beside multiples carrying no marker of its own. Nothing in the cell can say so, which
	// is exactly why the caption has to
	loose := tbl.Rows[0].Cells[ungroupedLib]
	if got := mdCellCore(loose, "maws-conn", false); !bareNumberRE.MatchString(got) {
		t.Fatalf("fixture invariant broken: want an ungrouped bare absolute beside the multiples, got %q", got)
	}
	if len(loose.Rel) != 0 {
		t.Fatalf("fixture invariant broken: an ungrouped cell must carry no multiple, got %v", loose.Rel)
	}
	var b strings.Builder
	b.WriteString(mdValuesCaption(cols, tbl, mdView{baselines: map[string]string{groupGPC: "maws-conn"}}))
	if !strings.Contains(b.String(), "the ungrouped columns (no group, so no baseline)") {
		t.Errorf("caption = %q, want it to name the columns no baseline reaches", b.String())
	}
}

// TestAbsoluteStatesEveryFigureTheRelativeViewDivides checks sub-resolution and
// coarsely rounded absolutes retain enough digits to reconstruct their multiples.
// Display widening must not make a sub-resolution value eligible as a baseline.
func TestAbsoluteStatesEveryFigureTheRelativeViewDivides(t *testing.T) {
	cases := []struct {
		metric string
		v      float64
	}{
		{"allocs_per_op", 0.000877},
		{"b_per_op", 0.4},
		{"bytes_per_conn", 0.4},
		{"goroutines_per_conn", 0.001},
		{"mb_per_sec", 0.004},
		{"msgs_per_sec", 0.4},
		{"p99_ns", 0.4},
	}
	for _, tc := range cases {
		got := formatMetric(tc.metric, tc.v)
		if got == formatMetric(tc.metric, 0) {
			t.Errorf("formatMetric(%s, %v) = %q, the same string it prints for nothing measured",
				tc.metric, tc.v, got)
		}
		// The widening is display only: such a figure is still under the resolution its
		// column is stated at, so it still anchors nothing
		if !belowStatedResolution(tc.metric, tc.v) {
			t.Errorf("%s %v: widening the display must not make a sub-resolution figure a "+
				"reference point", tc.metric, tc.v)
		}
	}
	// The significant-digit floor is a floor, not a second precision rule: a column whose
	// ordinary precision already states four digits prints exactly what it printed before
	for _, tc := range []struct {
		metric string
		v      float64
		want   string
	}{
		{"bytes_per_conn", 4200, "4200 B"},
		{"allocs_per_op", 123.4, "123.4"},
		{"mb_per_sec", 1500, "1500.0 MB/s"},
		{"p99_ns", 203600, "203.6µs"},
		{"msgs_per_sec", 150000, "150.0k/s"},
	} {
		if got := metricText(tc.metric, tc.v); got != tc.want {
			t.Fatalf("fixture invariant broken: metricText(%s, %v) = %q, want a value the ordinary "+
				"precision already states to four digits (%q)", tc.metric, tc.v, got, tc.want)
		}
		if got := formatMetric(tc.metric, tc.v); got != tc.want {
			t.Errorf("formatMetric(%s, %v) = %q, want the unchanged %q", tc.metric, tc.v, got, tc.want)
		}
		if belowStatedResolution(tc.metric, tc.v) {
			t.Errorf("%s %v must be a figure the report divides by", tc.metric, tc.v)
		}
	}
	// ... and where it states fewer, the absolute notation widens the column rather than
	// round a figure a multiple was divided from
	for _, tc := range []struct {
		metric string
		v      float64
		want   string
	}{
		{"b_per_op", 3.734158310219757, "3.734 B"},
		{"p99_ns", 40000, "40.00µs"},
		{"allocs_per_op", 3, "3.000"},
		{"mb_per_sec", 3.734, "3.734 MB/s"},
	} {
		if got := formatMetric(tc.metric, tc.v); got != tc.want {
			t.Errorf("formatMetric(%s, %v) = %q, want %q - four significant digits, which is what "+
				"recomputing a multiple from it needs", tc.metric, tc.v, got, tc.want)
		}
	}

	// End to end: a sub-resolution cell reads a multiple in one notation and a figure a
	// reader can divide back to it in the other
	cols, rows := printAsZeroRows()
	tbl := projectTable(MetricDef{Metric: "allocs_per_op", LowerBetter: true}, cols, rows, map[string]bool{})
	c := tbl.Rows[0].Cells["maws-conn"]
	if got := mdCell(c, "gorilla", false); !strings.HasPrefix(strings.TrimPrefix(got, "**"), "x") {
		t.Fatalf("fixture invariant broken: want the sub-resolution cell to state a multiple, got %q", got)
	}
	abs := mdCell(c, "gorilla", true)
	if strings.Contains(abs, "0.0 ") || strings.TrimSuffix(strings.TrimPrefix(abs, "**"), "**") == "0.0" {
		t.Errorf("the absolute view of a cell the relative view divides = %q, which states nothing "+
			"a reader can check the multiple against", abs)
	}

	// The reader's check, on the coarse-baseline row and on the whole reviewed fixture:
	// every multiple the report prints divides back out of the two absolutes beside it
	if n := assertMultiplesDivideBackOut(t, Project(coarseBaselineSummaries(), Env{}, false, "", cmpProofOptions)); n < 4 {
		t.Errorf("checked %d multiples on the coarse-baseline fixture, want the row's whole group", n)
	}
	if n := assertMultiplesDivideBackOut(t, Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)); n < 15 {
		t.Errorf("checked %d multiples across the reviewed fixture, want every one it anchors (19) - a "+
			"scan that silently stops checking is a scan that cannot fail", n)
	}
}

// coarseBaselineSummaries is a shape a real run reaches: a b/op column whose baseline median
// is a few bytes, so the column's whole-byte precision states it to one digit, plus a pair
// that differ by 4% inside one printed byte. Both multiples are figures only a widened
// absolute can back.
func coarseBaselineSummaries() []CellSummary {
	mk := func(lib string, med float64) CellSummary {
		return CellSummary{
			Cell:    result.Cell{Workload: "echo", Lib: lib, Conns: 100},
			Status:  "ok",
			Reps:    5,
			Metrics: map[string]stat.Summary{"b_per_op": {N: 5, Median: med}, "ops": {Median: 1_000_000}},
		}
	}
	return []CellSummary{
		mk("maws-conn", 3.734158310219757),
		mk("gorilla", 9994074.78),
		mk("gws", 3.884924642628547),
		mk("coder", 41.52),
	}
}

// assertMultiplesDivideBackOut checks ratios reconstructed from printed absolutes
// against unrounded ratios within the absSigDigits error budget. Each operand's
// half-unit last-digit error compounds to the tolerance below.
// Rounded operands can cross a multiple's rounding boundary, so identical printed
// multiple strings are not required.
func assertMultiplesDivideBackOut(t *testing.T, m Model) int {
	t.Helper()
	tolerance := math.Pow(10, -float64(absSigDigits-1))
	checked := 0
	for _, wv := range m.Workloads {
		for _, tbl := range wv.Tables {
			for _, row := range tbl.Rows {
				for _, grp := range m.Groups {
					base := m.Baselines[grp.Label]
					bc, ok := row.Cells[base]
					if !ok || bc.Rel[base] == "" {
						continue // this baseline anchored nothing in this row
					}
					bv, ok := readFigure(t, tbl.Metric.Metric, bc.Core)
					if !ok {
						t.Errorf("%s/%s row %q: baseline %s anchors multiples but its absolute reads %q",
							wv.Key, tbl.Metric.Metric, row.Label, base, bc.Core)
						continue
					}
					for _, lib := range grp.Members {
						c, present := row.Cells[lib]
						if !present || c.Rel[base] == "" {
							continue
						}
						if _, ok := readMultiple(t, c.Rel[base]); !ok {
							continue
						}
						v, ok := readFigure(t, tbl.Metric.Metric, c.Core)
						if !ok {
							t.Errorf("%s/%s row %q %s: states %q but its absolute reads %q",
								wv.Key, tbl.Metric.Metric, row.Label, lib, c.Rel[base], c.Core)
							continue
						}
						if c.Value == nil || bc.Value == nil || *bc.Value == 0 {
							t.Errorf("%s/%s row %q %s: states a multiple with no value behind it",
								wv.Key, tbl.Metric.Metric, row.Label, lib)
							continue
						}
						checked++
						// The multiple the report prints is that exact ratio, rounded by the
						// one rule relFormat states; if it were not, the reader would be
						// checking their division against a third figure
						exact := *c.Value / *bc.Value
						if got, want := c.Rel[base], "x"+relFormat(exact)+boundText(c.Bound); got != want {
							t.Errorf("%s/%s row %q %s: prints %q for a ratio of %g, which reads %q",
								wv.Key, tbl.Metric.Metric, row.Label, lib, got, exact, want)
						}
						if got := v / bv; math.Abs(got-exact) > exact*tolerance {
							t.Errorf("%s/%s row %q %s: the absolutes %q / %q divide to %g, %.3f%% off the "+
								"%g they were computed from - past the %.3f%% four printed digits promise",
								wv.Key, tbl.Metric.Metric, row.Label, lib, c.Core, bc.Core, got,
								100*math.Abs(got-exact)/exact, exact, 100*tolerance)
						}
					}
				}
			}
		}
	}
	return checked
}

// figureUnits is every unit the absolute notation prints, with the factor a reader multiplies
// it back by to get the metric's own units. TestFigureUnitsCoverEveryPrintedUnit asserts the
// table covers what metricFigureOf can produce, so a new unit ladder cannot slip past the
// reader's check by being unparseable. Longest suffix first: " MB/s" also ends in "/s".
var figureUnits = []struct {
	suffix string
	factor float64
}{
	{" MB/s", 1}, {"M/s", 1e6}, {"k/s", 1e3}, {"/s", 1},
	{"ms", 1e6}, {"µs", 1e3}, {"ns", 1},
	{" B", 1}, {"", 1},
}

// readFigure inverts one printed absolute the way a reader does: take the unit off, read the
// number, put it back in the metric's units. ok=false for a cell that prints no figure at all
// (a dash, an annotation, "≈0")
func readFigure(t *testing.T, metric, text string) (float64, bool) {
	t.Helper()
	s := strings.TrimSuffix(strings.TrimSuffix(text, " (floor)"), " (ceiling)")
	for _, u := range figureUnits {
		if u.suffix != "" && !strings.HasSuffix(s, u.suffix) {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, u.suffix), 64)
		if err != nil {
			continue
		}
		return v * u.factor, true
	}
	return 0, false
}

// readMultiple reads a printed multiple ("x1.04", "x2.68e+06") the way a reader does, and
// fails the caller where the string is not one: a cell that carries a ratio the reader
// cannot even parse is a cell no recomputation check would ever reach
func readMultiple(t *testing.T, text string) (val float64, ok bool) {
	t.Helper()
	s := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(text, "x"), " (floor)"), " (ceiling)")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Errorf("printed multiple %q does not parse: %v", text, err)
		return 0, false
	}
	return v, true
}

// TestFigureUnitsCoverEveryPrintedUnit keeps the reader's parser honest: every unit
// metricFigureOf can print has to be in figureUnits, with the factor that inverts it. A unit
// the parser cannot read would make assertMultiplesDivideBackOut skip the very cells whose
// unit ladder is new.
func TestFigureUnitsCoverEveryPrintedUnit(t *testing.T) {
	metrics := []string{"mb_per_sec", "msgs_per_sec", "p99_ns", "e2e_p999_ns", "bytes_per_conn",
		"heap_inuse_per_conn", "b_per_op", "goroutines_per_conn", "allocs_per_op", "ops"}
	for _, metric := range metrics {
		for exp := -6; exp <= 12; exp++ {
			v := math.Pow(10, float64(exp))
			f := metricFigureOf(metric, v)
			got, ok := readFigure(t, metric, formatMetric(metric, v))
			if !ok {
				t.Errorf("%s %g prints %q in unit %q, which figureUnits cannot read",
					metric, v, formatMetric(metric, v), f.unit)
				continue
			}
			if math.Abs(got-v) > v*1e-3 {
				t.Errorf("%s %g prints %q, which reads back as %g - the factor for unit %q is wrong",
					metric, v, formatMetric(metric, v), got, f.unit)
			}
		}
	}
}

// TestAnchoredRowAbsolutesAllCarryAMarker pins the per-cell rule the values caption states
// for a group in multiples: inside a row its baseline anchored, a figure without an x is a
// cell this report will not divide, and it carries its own marker. That is a claim about
// cells, so it is checked against cells - over every shape the projection refuses a ratio
// for. It is the reason the caption may scope that rule to the group it names: the same
// sentence is false of the columns outside it, which print plain figures with nothing on
// them, and the caption accounts for those as absolutes instead.
func TestAnchoredRowAbsolutesAllCarryAMarker(t *testing.T) {
	const m = "b_per_op"
	ops := stat.Summary{N: 5, Median: 1_000_000}
	okB := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			m: {N: 5, Median: v, CILo: v * 0.98, CIHi: v * 1.02, CIKind: stat.CIKindOrderStat}, "ops": ops,
		}}
	}
	cols := []string{"maws-conn", "gorilla", "coder", "gws", "gobwas"}
	rows := []rowEntry{{cell: result.Cell{Conns: 1000}, byLib: map[string]CellSummary{
		"maws-conn": okB(200), // the baseline: anchors this row
		"gorilla":    okB(100), // an ordinary multiple
		"coder": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			m:     {N: 5, Median: 150, Noisy: true, Bimodal: true, ModeLo: 100, ModeHi: 300, ModeLoN: 2, ModeHiN: 3},
			"ops": ops,
		}},
		"gws": okB(0.01), // below the measurement floor: reads the floored text
		"gobwas": {Status: "client_bound", Reps: 5, UnderLoadMetrics: map[string]stat.Summary{
			m: {N: 5, Median: 150}, "ops": ops,
		}},
	}}}
	models := []Model{
		Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions),
		{Baselines: map[string]string{groupGPC: "maws-conn"}, Workloads: []WorkloadView{{
			Columns: cols,
			Tables:  []MetricTable{projectTable(MetricDef{Metric: m, Label: "B/op", LowerBetter: true}, cols, rows, nil)},
		}}},
	}

	// carriesMarker is the caption's "carries its own marker", read off the cell: a bimodal
	// mode pair, a below-floor ≈0, an under-load figure, a one-sided bound
	carriesMarker := func(c Cell, metric string) bool {
		return c.Modes != nil || c.Bound != "" ||
			strings.HasPrefix(c.Core, flooredMetricText(metric)) ||
			strings.Contains(c.Suffix, "(under-load)")
	}
	shapes := 0
	for _, mm := range models {
		for _, wv := range mm.Workloads {
			for _, tbl := range wv.Tables {
				for _, grp := range comparisonGroups {
					base := mm.Baselines[grp.label]
					members := groupMembers(grp, wv.Columns)
					if base == "" || len(members) == 0 || !tbl.Anchors[base].Anchored {
						continue
					}
					for _, tr := range tbl.Rows {
						// A row the baseline could not anchor is one the caption counts and
						// excludes by name, so the rule is not stated about it
						if _, anchored := tr.Cells[base].Rel[base]; !anchored {
							continue
						}
						for _, lib := range members {
							c := tr.Cells[lib]
							if _, hasRatio := c.Rel[base]; hasRatio || !c.Present {
								continue
							}
							if !cellShowsFigure(c) {
								continue // prints an annotation, not a figure
							}
							shapes++
							if !carriesMarker(c, tbl.Metric.Metric) {
								t.Errorf("%s %s %q: prints %q%q with no ratio and no marker, so the caption's "+
									"per-cell rule is false of it", wv.Key, tbl.Metric.Metric, lib, c.Core, c.Suffix)
							}
						}
					}
				}
			}
		}
	}
	if shapes < 3 {
		t.Fatalf("fixture invariant broken: only %d unmarked-candidate cells in an anchored row, so the "+
			"rule is barely checked", shapes)
	}
}

// cellShowsFigure is rowShowsFigure asked of one cell: whether it prints a number a reader
// could take for a multiple, rather than an annotation
func cellShowsFigure(c Cell) bool {
	if !c.Present {
		return false
	}
	if c.Value != nil || c.Modes != nil {
		return true
	}
	for _, f := range c.Flags {
		if f == "under_load" {
			return true
		}
	}
	return false
}

// TestValuesCaptionOffersTheOtherNotationOnlyWhereItDivides compares both captions
// with their rendered tables. Undivided tables offer the same figures in both modes.
// Anchored tables offer raw figures or multiples, matching their differing rows.
func TestValuesCaptionOffersTheOtherNotationOnlyWhereItDivides(t *testing.T) {
	render := func(cols []string, tbl MetricTable, baselines map[string]string, absolute bool) (caption, rows string) {
		view := mdView{baselines: baselines, absolute: absolute}
		var cb, rb strings.Builder
		cb.WriteString(mdValuesCaption(cols, tbl, view))
		mdTable(&rb, cols, tbl, view)
		return strings.TrimSpace(cb.String()), rb.String()
	}
	bases := map[string]string{groupGPC: "maws-conn"}

	// A table whose only group's baseline is a figure this report will not divide by: no
	// cell in it carries a multiple, in either notation
	cols, rows := printAsZeroRows()
	blocked := projectTable(MetricDef{Metric: "allocs_per_op", LowerBetter: true}, cols, rows, map[string]bool{})
	relCap, relRows := render(cols, blocked, bases, false)
	absCap, absRows := render(cols, blocked, bases, true)
	if relRows != absRows {
		t.Fatalf("fixture invariant broken: a table that divides nothing must render alike in both "+
			"notations, got\n%s\nand\n%s", relRows, absRows)
	}
	if relCap != strings.Replace(absCap, "`--values relative`", "`--values absolute`", 1) {
		t.Errorf("the two captions of one undivided table disagree:\nrelative: %s\nabsolute: %s", relCap, absCap)
	}
	for _, promise := range []string{"shows the raw figures", "as multiples", "divides nothing here but"} {
		if strings.Contains(relCap, promise) {
			t.Errorf("relative caption of a table that divides nothing offers %q: %s", promise, relCap)
		}
	}
	if !strings.Contains(relCap, "in either notation") {
		t.Errorf("relative caption of a table that divides nothing = %s, want it to say the switch "+
			"changes nothing here", relCap)
	}

	// ... against a table of the same shape whose baseline does anchor, where the pointer
	// is worth printing because the notations really differ
	const mb = "mb_per_sec"
	ok := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: {N: 5, Median: v}}}
	}
	anchored := projectTable(MetricDef{Metric: mb}, cols, []rowEntry{{
		cell:  result.Cell{Size: 4096, Conns: 100},
		byLib: map[string]CellSummary{"maws-conn": ok(10), "gorilla": ok(20)},
	}}, map[string]bool{})
	divRel, divRelRows := render(cols, anchored, bases, false)
	_, divAbsRows := render(cols, anchored, bases, true)
	if divRelRows == divAbsRows {
		t.Fatalf("fixture invariant broken: a table that divides must render differently in the two "+
			"notations, got\n%s", divRelRows)
	}
	if !strings.Contains(divRel, "`--values absolute` shows the raw figures.") {
		t.Errorf("relative caption of a divided table = %s, want the pointer to the raw figures", divRel)
	}
}
