package report

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// updateGolden enables explicit regeneration of the checked-in Markdown fixture
var updateGolden = flag.Bool("update", false, "regenerate the Markdown report golden")

// goldenPath is the checked-in golden the fold is pinned against
const goldenPath = "testdata/report_golden.md"

// TestRenderMarkdownGolden pins RenderMarkdown(Project(fixture)) against a checked-in golden
// rendered from the full-matrix cmp-proof fixture (every annotation branch). Run with -update to regenerate
func TestRenderMarkdownGolden(t *testing.T) {
	got := renderCmpProof()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote golden %s (%d bytes)", goldenPath, len(got))
		return
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden (run with -update to create): %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("RenderMarkdown(Project(fixture)) != golden %s.\nRegenerate with:\n  go test ./internal/report -run TestRenderMarkdownGolden -update\nThen review the diff.", goldenPath)
	}
}

// renderCell folds one projected headline cell to its rendered Markdown text through
// mdCell in the default (relative) notation, read against the group's first present
// member - the exact string the artifact carries for that cell
func renderCell(r rowEntry, cols []string, lib, metric string, lowerBetter bool) string {
	md := MetricDef{Metric: metric, LowerBetter: lowerBetter}
	tbl := projectTable(md, cols, []rowEntry{r}, map[string]bool{})
	return mdCell(tbl.Rows[0].Cells[lib], groupBaseIn(cols, lib), false)
}

// renderCellAbsolute is the same fold under --values absolute
func renderCellAbsolute(r rowEntry, cols []string, lib, metric string, lowerBetter bool) string {
	md := MetricDef{Metric: metric, LowerBetter: lowerBetter}
	tbl := projectTable(md, cols, []rowEntry{r}, map[string]bool{})
	return mdCell(tbl.Rows[0].Cells[lib], "", true)
}

// groupBaseIn picks the baseline a fixture reads a library against: that library's
// group's first present member, the way a preset's declared baseline would
func groupBaseIn(cols []string, lib string) string {
	grp, ok := groupOf(lib)
	if !ok {
		return ""
	}
	if m := groupMembers(grp, cols); len(m) > 0 {
		return m[0]
	}
	return ""
}

// TestMarkdownFoldsTheSharedProse checks that methodology caveats and the Results
// caption come from the shared model, keeping Markdown and browser prose aligned
func TestMarkdownFoldsTheSharedProse(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)
	m.Footnotes.Caveats = []string{"first caveat, replaced", "second caveat, replaced"}
	m.GlanceCaption = "caption, replaced"
	got := string(RenderMarkdown(m))

	for _, want := range append(m.Footnotes.Caveats, m.GlanceCaption) {
		if !strings.Contains(got, want) {
			t.Errorf("report.md does not carry the model's %q: it states its own text instead", want)
		}
	}
	// ... and nothing of the real prose survives, which is what proves it was folded and not
	// merely appended to a hardcoded copy
	for _, gone := range append(methodologyCaveats(), glanceCaptionBody) {
		if strings.Contains(got, gone[:40]) {
			t.Errorf("report.md still carries hardcoded prose: %q...", gone[:40])
		}
	}
}

// TestRenderClientBoundBimodalBoundHandoff keeps bound tags on the emphasized mode
// pair while retaining the bimodal suffix and omitting Value and Plot
func TestRenderClientBoundBimodalBoundHandoff(t *testing.T) {
	// A client-bound cell whose bound metric is itself bimodal. rankValue reads it from
	// BoundMetrics; metricSummary returns that bimodal summary, so projectCell routes
	// through the bimodal-with-bound arm
	biBound := func() stat.Summary {
		return stat.Summary{
			N: 3, Median: 155563, Bimodal: true,
			ModeHi: 155563, ModeLo: 21514, ModeHiN: 3, ModeLoN: 2,
		}
	}

	// Higher-is-better bound => floor. msgs_per_sec is a sound one-sided bound metric
	const mHi = "msgs_per_sec"
	rFloor := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{mHi: biBound()}},
	}}
	cFloor := projectRowCells(rFloor, []string{"maws-engine"}, mHi, false)["maws-engine"]
	if cFloor.Modes == nil {
		t.Fatal("client-bound bimodal cell must carry Modes")
	}
	if cFloor.Value != nil {
		t.Errorf("bimodal cell must have nil Value, got %v", *cFloor.Value)
	}
	if cFloor.Plot != nil {
		t.Error("bimodal cell must carry no Plot (even a bound one)")
	}
	if cFloor.Bound != "floor" {
		t.Errorf("higher-better client-bound bimodal => Bound floor, got %q", cFloor.Bound)
	}
	// Field-level: the model carries the raw mode texts and the bound direction
	if cFloor.Modes.HiText != "155.6k/s" || cFloor.Modes.LoText != "21.51k/s" {
		t.Errorf("floor mode texts = %q/%q, want 155.6k/s / 21.51k/s", cFloor.Modes.HiText, cFloor.Modes.LoText)
	}
	// Rendered: the (floor) tag lands on the bold-eligible mode-pair core, with the
	// \|-escaped separator, and the ⚠bimodal Suffix outside any bold
	gotFloor := mdCell(cFloor, "maws-engine", false)
	if !strings.Contains(gotFloor, `155.6k/s \| 21.51k/s (floor)`) {
		t.Errorf("floor render = %q, want mode pair + (floor) on the core", gotFloor)
	}
	if !strings.Contains(gotFloor, "⚠bimodal") {
		t.Errorf("floor render must carry ⚠bimodal, got %q", gotFloor)
	}
	// Force best: the bold must wrap the mode pair + (floor) together, nothing more
	cFloor.IsBest = true
	gotBoldFloor := mdCell(cFloor, "maws-engine", false)
	if !strings.Contains(gotBoldFloor, `**155.6k/s \| 21.51k/s (floor)**`) {
		t.Errorf("best floor render = %q, want bold to wrap the mode pair + (floor)", gotBoldFloor)
	}

	// Lower-is-better bound => ceiling. e2e_p99_ns is a sound one-sided bound metric
	const mLo = "e2e_p99_ns"
	biBoundNs := stat.Summary{
		N: 3, Median: 130000000, Bimodal: true,
		ModeHi: 130000000, ModeLo: 60000000, ModeHiN: 3, ModeLoN: 2,
	}
	rCeil := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{mLo: biBoundNs}},
	}}
	cCeil := projectRowCells(rCeil, []string{"maws-engine"}, mLo, true)["maws-engine"]
	if cCeil.Bound != "ceiling" {
		t.Errorf("lower-better client-bound bimodal => Bound ceiling, got %q", cCeil.Bound)
	}
	gotCeil := mdCell(cCeil, "maws-engine", false)
	if !strings.Contains(gotCeil, "(ceiling)") {
		t.Errorf("ceiling render = %q, want (ceiling) on the core", gotCeil)
	}
	if strings.Contains(gotCeil, "(floor)") {
		t.Errorf("lower-better bound must not read (floor): %q", gotCeil)
	}
}
