package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// cellRow wraps a single CellSummary as a one-library rowEntry
func cellRow(lib string, s CellSummary) rowEntry {
	return rowEntry{byLib: map[string]CellSummary{lib: s}}
}

// renderedCells returns relative and absolute Markdown for one projected cell.
// Both forms preserve annotations. best controls winner emphasis.
func renderedCells(lib string, s CellSummary, metric string, best, lowerBetter bool) [2]string {
	r := cellRow(lib, s)
	md := MetricDef{Metric: metric, LowerBetter: lowerBetter}
	tbl := projectTable(md, []string{lib}, []rowEntry{r}, map[string]bool{})
	c := tbl.Rows[0].Cells[lib]
	c.IsBest = best // force the crowned rendering so the bold boundary is exercised
	return [2]string{mdCell(c, lib, false), mdCell(c, lib, true)}
}

// renderedCell is the absolute-notation fold, for assertions about a printed value
// rather than about an annotation
func renderedCell(lib string, s CellSummary, metric string, best, lowerBetter bool) string {
	return renderedCells(lib, s, metric, best, lowerBetter)[1]
}

// forEachNotation runs an assertion over both rendered notations, naming which one
// failed so a mode-specific regression is not reported as a mystery
func forEachNotation(t *testing.T, got [2]string, check func(t *testing.T, got string)) {
	t.Helper()
	for i, name := range [2]string{"relative", "absolute"} {
		t.Run(name, func(t *testing.T) { check(t, got[i]) })
	}
}

// TestDropCountRendered pins that any cell with Dropped>0 renders the drop count
// and a warning marker instead of a clean median
func TestDropCountRendered(t *testing.T) {
	const m = "msgs_per_sec"
	s := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
		N: 3, Dropped: 2, Median: 47600, CILo: 47400, CIHi: 48300,
		CIKind: stat.CIKindOrderStat, Filtered: true, Noisy: true,
	}}}
	forEachNotation(t, renderedCells("maws-conn", s, m, false, false), func(t *testing.T, got string) {
		if !strings.Contains(got, "[2/5 reps filtered]") {
			t.Errorf("cell with Dropped=2 must render the drop count, got %q", got)
		}
		if !strings.Contains(got, "⚠") {
			t.Errorf("cell with Dropped>0 must carry a warning marker, got %q", got)
		}
	})
}

// TestEffectiveNRendered pins that kept-n below the attempted reps is visible
// even when the MAD filter dropped nothing (non-OK reps shrank n)
func TestEffectiveNRendered(t *testing.T) {
	const m = "msgs_per_sec"
	// 4 OK reps + 1 client-bound: metrics summarize only the OK reps
	s := CellSummary{Status: "ok", Reps: 4, NClientBound: 1,
		Metrics: map[string]stat.Summary{m: {N: 4, Median: 50000, CIKind: stat.CIKindOrderStat}}}
	forEachNotation(t, renderedCells("maws-conn", s, m, false, false), func(t *testing.T, got string) {
		if !strings.Contains(got, "[n=4/5]") {
			t.Errorf("kept-n < attempted reps must be visible, got %q", got)
		}
	})

	// Drops and a non-OK rep: both reductions must be visible
	s.Metrics[m] = stat.Summary{N: 3, Dropped: 1, Median: 50000, Filtered: true, Noisy: true}
	forEachNotation(t, renderedCells("maws-conn", s, m, false, false), func(t *testing.T, got string) {
		if !strings.Contains(got, "[1 filtered, n=3/5 reps]") {
			t.Errorf("mixed drops + non-OK reps must show both, got %q", got)
		}
	})

	// Full-n clean cell: no annotation
	s = CellSummary{Status: "ok", Reps: 5,
		Metrics: map[string]stat.Summary{m: {N: 5, Median: 50000, CIKind: stat.CIKindOrderStat}}}
	forEachNotation(t, renderedCells("maws-conn", s, m, false, false), func(t *testing.T, got string) {
		if strings.Contains(got, "[") {
			t.Errorf("clean full-n cell must carry no effective-n annotation, got %q", got)
		}
	})
}

// TestBimodalCellRendersBothModes pins that a bimodal cell shows both mode
// centers and never headlines its median or a ± CI
func TestBimodalCellRendersBothModes(t *testing.T) {
	const m = "msgs_per_sec"
	s := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
		N: 3, Dropped: 2, Median: 126410, CILo: 126410, CIHi: 126960,
		CIKind: stat.CIKindOrderStat, Filtered: true, Noisy: true,
		Bimodal: true, ModeLo: 28033, ModeHi: 126932, ModeLoN: 2, ModeHiN: 3,
	}}}
	forEachNotation(t, renderedCells("nbio", s, m, false, false), func(t *testing.T, got string) {
		if !strings.Contains(got, `126.9k/s \| 28.03k/s`) {
			t.Errorf("bimodal cell must render both modes (pipe MD-escaped), got %q", got)
		}
		if !strings.Contains(got, "bimodal") {
			t.Errorf("bimodal cell must be tagged bimodal, got %q", got)
		}
		if strings.Contains(got, "126.4k") {
			t.Errorf("bimodal cell must not headline its median, got %q", got)
		}
		if strings.Contains(got, "x") && strings.Contains(got, "x1.") {
			t.Errorf("a bimodal cell has no single value to normalise, so no multiple may appear, got %q", got)
		}
		if strings.Contains(got, "±") {
			t.Errorf("bimodal cell must not carry a ± CI, got %q", got)
		}
		// Modes are pre-filter: the dropped reps are the ModeLo cluster, so per-mode
		// counts replace the drop annotation
		if !strings.Contains(got, "(3+2 reps)") || strings.Contains(got, "dropped") {
			t.Errorf("bimodal cell must annotate per-mode rep counts, not drops, got %q", got)
		}
		if strings.Contains(got, "[n=") {
			t.Errorf("every rep is in a mode: no effective-n note expected, got %q", got)
		}
	})

	// A rep in neither mode (non-OK): effective n must still be visible
	s.NFail = 1
	forEachNotation(t, renderedCells("nbio", s, m, false, false), func(t *testing.T, got string) {
		if !strings.Contains(got, "(3+2 reps) [n=5/6]") {
			t.Errorf("bimodal cell with a non-OK rep must show effective n, got %q", got)
		}
	})
}

// TestBimodalModeFloor pins that bimodal modes are floor-checked individually: a
// mode within control-plane overhead reads ≈0, a burst mode stays visible
func TestBimodalModeFloor(t *testing.T) {
	s := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
		"b_per_op": {N: 5, Median: 0.02, Noisy: true,
			Bimodal: true, ModeLo: 0.01, ModeHi: 123, ModeLoN: 3, ModeHiN: 2},
		"ops": {N: 5, Median: 4.2e6}, // per-op floor = 100000/4.2e6 ≈ 0.024 B/op
	}}
	forEachNotation(t, renderedCells("maws-engine", s, "b_per_op", false, true), func(t *testing.T, got string) {
		if !strings.Contains(got, `123.0 B \| ≈0 B`) {
			t.Errorf("bimodal modes must be floored individually, got %q", got)
		}
		if !strings.Contains(got, "(2+3 reps)") {
			t.Errorf("bimodal per-op cell must keep mode counts, got %q", got)
		}
	})
}

// TestBimodalEndToEnd runs the real nbio churn@1024 rep series through
// stat.Summarize, pinning the pipeline from bimodal detection to rendering
func TestBimodalEndToEnd(t *testing.T) {
	su := stat.Summarize([]float64{126960, 28209, 126410, 27857, 126932}, 1)
	if !su.Bimodal {
		t.Fatalf("nbio churn@1024 series must be detected bimodal, got %+v", su)
	}
	s := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{"msgs_per_sec": su}}
	forEachNotation(t, renderedCells("nbio", s, "msgs_per_sec", false, false), func(t *testing.T, got string) {
		if !strings.Contains(got, `126.9k/s \| 28.03k/s`) {
			t.Errorf(`end-to-end bimodal cell = %q, want both modes 126.9k/s \| 28.03k/s`, got)
		}
	})
}

// TestCISuffixReflectsKind pins the ± labels: order-statistic CIs are tagged
// (range) (kept-sample min-max), bootstrap CIs are not
func TestCISuffixReflectsKind(t *testing.T) {
	const m = "msgs_per_sec"
	mk := func(kind string, n int) CellSummary {
		return CellSummary{Status: "ok", Reps: n, Metrics: map[string]stat.Summary{m: {
			N: n, Median: 1000, CILo: 600, CIHi: 1400, CIKind: kind,
		}}}
	}
	forEachNotation(t, renderedCells("maws-conn", mk(stat.CIKindOrderStat, 5), m, false, false), func(t *testing.T, got string) {
		if !strings.Contains(got, "±40% (range)") {
			t.Errorf("order-stat CI must render ±40%% (range), got %q", got)
		}
	})
	forEachNotation(t, renderedCells("maws-conn", mk(stat.CIKindBootstrap, 10), m, false, false), func(t *testing.T, got string) {
		if !strings.Contains(got, "±40%") || strings.Contains(got, "(range)") {
			t.Errorf("bootstrap CI must render plain ±40%%, got %q", got)
		}
	})
}

// TestAllocFloorSuppressesNoise pins the measurement floor: per-op medians whose
// window numerator is within control-plane overhead render ≈0 without ±/⚠noisy
func TestAllocFloorSuppressesNoise(t *testing.T) {
	mkCell := func(metric string, med, ops float64) CellSummary {
		ms := map[string]stat.Summary{
			metric: {N: 5, Median: med, CILo: med / 2, CIHi: med * 2,
				CIKind: stat.CIKindOrderStat, CV: 0.8, Noisy: true},
		}
		if ops > 0 {
			ms["ops"] = stat.Summary{N: 5, Median: ops}
		}
		return CellSummary{Status: "ok", Reps: 5, Metrics: ms}
	}

	// 0.016 B/op x 4.2M ops = 67.2 KB/window: below the 100 KB floor. A floored median
	// is harness noise, so it is never restated as a multiple either.
	forEachNotation(t, renderedCells("maws-engine", mkCell("b_per_op", 0.016, 4.2e6), "b_per_op", false, true), func(t *testing.T, got string) {
		if !strings.Contains(got, "≈0 B") {
			t.Errorf("below-floor b_per_op must render ≈0 B, got %q", got)
		}
		if strings.Contains(got, "±") || strings.Contains(got, "⚠noisy") {
			t.Errorf("below-floor b_per_op must suppress ± and ⚠noisy, got %q", got)
		}
	})

	// 1500 B/op x 1M ops = 1.5 GB/window: far above the floor, renders normally
	forEachNotation(t, renderedCells("maws-engine", mkCell("b_per_op", 1500, 1e6), "b_per_op", false, true), func(t *testing.T, got string) {
		if !strings.Contains(got, "⚠noisy") {
			t.Errorf("above-floor b_per_op must keep its flags, got %q", got)
		}
	})
	if got := renderedCell("maws-engine", mkCell("b_per_op", 1500, 1e6), "b_per_op", false, true); !strings.Contains(got, "1500 B") {
		t.Errorf("above-floor b_per_op must render its value in the absolute notation, got %q", got)
	}

	// 0.0001 allocs/op x 4.2M ops = 420 allocs/window: below the 600 floor
	forEachNotation(t, renderedCells("maws-engine", mkCell("allocs_per_op", 0.0001, 4.2e6), "allocs_per_op", false, true), func(t *testing.T, got string) {
		if !strings.Contains(got, "≈0") || strings.Contains(got, "⚠noisy") {
			t.Errorf("below-floor allocs_per_op must render ≈0 without flags, got %q", got)
		}
	})

	// No ops metric: floor cannot be evaluated, keep honesty flags
	forEachNotation(t, renderedCells("maws-engine", mkCell("b_per_op", 0.016, 0), "b_per_op", false, true), func(t *testing.T, got string) {
		if strings.Contains(got, "≈0") || !strings.Contains(got, "⚠noisy") {
			t.Errorf("without ops the floor must not apply, got %q", got)
		}
	})
}

// renderIdleSections folds the idle workload through projectWorkload -> mdWorkload in
// both notations: [0] the default relative one (anchored on the group baselines the
// shipped presets declare), [1] the absolute one. The idle honesty gate asserts against
// both, since the annotations it protects must survive either notation.
func renderIdleSections(subs []CellSummary) [2]string {
	wv := projectWorkload("idle", subs)
	rel := mdView{baselines: map[string]string{groupEpoll: "maws-engine", groupGPC: "maws-conn"}}
	var relB, absB strings.Builder
	mdWorkload(&relB, wv, rel)
	mdWorkload(&absB, wv, mdView{absolute: true})
	return [2]string{relB.String(), absB.String()}
}

// renderOverview folds the overview+legend through mdOverview over the projected groups
func renderOverview() string {
	var b strings.Builder
	present := map[string]bool{"maws-engine": true, "nbio": true, "maws-conn": true, "gorilla": true}
	mdOverview(&b, Model{
		Groups:    projectGroups(present),
		Libraries: projectLibraries(present, nil),
		Workloads: []WorkloadView{{Key: "echo", Title: titleFor("echo")}},
		Legend:    projectLegend(legendFacts{multiples: true, results: true, bold: true}),
	})
	return b.String()
}

// TestOverviewCountsComeFromTheRun pins the orientation paragraph to the model beneath it:
// a hardcoded "seven libraries across four workloads" is wrong for every run that filters
// libraries or adds a workload, and a reader has no way to tell a stale sentence from a
// filtered run
func TestOverviewCountsComeFromTheRun(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)
	got := string(RenderMarkdown(m))
	want := fmt.Sprintf("measures %d Go WebSocket libraries across %d workloads", len(m.Libraries), len(m.Workloads))
	if !strings.Contains(got, want) {
		t.Errorf("overview must state the run's own counts (%q):\n%s", want, got[:600])
	}
	// A fixture that happens to be 7 libraries across 4 workloads is one a hardcoded
	// sentence would pass, so this asserts nothing there
	if len(m.Libraries) == 7 && len(m.Workloads) == 4 {
		t.Fatal("fixture invariant broken: these counts cannot tell a folded sentence from a hardcoded one")
	}
	// ... and the workload list is the sections that follow, in their order
	titles := make([]string, len(m.Workloads))
	for i, wv := range m.Workloads {
		titles[i] = wv.Title
	}
	if !strings.Contains(got, "Workloads: "+strings.Join(titles, " · ")+".") {
		t.Errorf("overview must list the workload sections this report emits (%v):\n%s", titles, got[:900])
	}
	// ... and the group bullets name every library the count covers and no other, so the
	// two can be reconciled. GroupDef.Members carries absent members too, for the baseline
	// selector, and a bullet naming one would claim a column the report has not got.
	named := 0
	overview := strings.SplitN(strings.SplitN(got, "Comparison groups:\n\n", 2)[1], "\nWorkloads:", 2)[0]
	for _, line := range strings.Split(overview, "\n") {
		if strings.HasPrefix(line, "  - ") {
			named++
		}
	}
	if named != len(m.Libraries) {
		t.Errorf("overview bullets name %d libraries for a stated %d:\n%s", named, len(m.Libraries), got[:900])
	}
	// A single-workload run reads "1 workload", not "1 workloads"
	if one := plural(1, "workload", "workloads"); one != "1 workload" {
		t.Errorf("plural(1) = %q, want %q", one, "1 workload")
	}
}

// TestOverviewGroupBulletsCarryTheirOwnSplit pins the group paragraph to the groups the
// run reached. Three of the shipped presets declare a library set with no -stream provider,
// so a run reaching two of the three groups is the common case, and a sentence tallying the
// splits ("two by concurrency model, one by API style") would state a third group over two
// bullets. The split rides on the bullet instead, where it is read off the group it names.
func TestOverviewGroupBulletsCarryTheirOwnSplit(t *testing.T) {
	// renderOverview's fixture reaches the two concurrency-model groups and no other
	got := renderOverview()
	bullets := []string{}
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "- **") {
			bullets = append(bullets, line)
		}
	}
	if len(bullets) != 2 {
		t.Fatalf("fixture invariant broken: this run must reach exactly 2 groups, got %d:\n%s", len(bullets), got)
	}
	for _, want := range []string{
		"- **" + groupEpoll + "** (by " + kindConcurrency + "):\n  - maws-engine\n  - nbio",
		"- **" + groupGPC + "** (by " + kindConcurrency + "):\n  - maws-conn\n  - gorilla",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("overview must carry the bullet %q:\n%s", want, got)
		}
	}
	// Nothing above the bullets may name a group this run has no bullet for, in a count
	// or by name
	for _, stale := range []string{groupStream, kindAPI, "two by", "one by", "three by"} {
		if strings.Contains(got, stale) {
			t.Errorf("overview names %q on a run that reached neither the streaming group nor a tally:\n%s", stale, got)
		}
	}
	// ... and every group the catalog holds has a split to name, or a bullet renders bare
	for _, grp := range comparisonGroups {
		if groupKind(grp.label) == "" {
			t.Errorf("group %q has no split for its bullet to name", grp.label)
		}
	}
}

// TestEveryLibraryDeclaresItsDelivery keeps the b/op caveat's enumeration from going stale.
// The caveat names the callback-delivery libraries, so a provider the catalog gains with no
// declared delivery would sit in neither side of a split the report states as covering the
// tables it is about. The list the caveat prints is folded from the same map, and every name
// in that map is a library the report can have a column for.
func TestEveryLibraryDeclaresItsDelivery(t *testing.T) {
	catalog := map[string]bool{}
	for _, grp := range comparisonGroups {
		for _, m := range grp.members {
			catalog[m] = true
			switch libDelivery[m] {
			case deliveryCallback, deliveryPull:
			default:
				t.Errorf("library %q (%s) declares no message delivery, so the b/op caveat "+
					"describes a split it is in neither side of", m, grp.label)
			}
		}
	}
	for lib := range libDelivery {
		if !catalog[lib] {
			t.Errorf("libDelivery classifies %q, which no comparison group holds", lib)
		}
	}

	callback := libsDelivering(deliveryCallback)
	if len(callback) == 0 {
		t.Fatal("no library delivers by callback, so the caveat below names nobody")
	}
	caveat := methodologyCaveats()[0]
	list, _, _ := strings.Cut(strings.TrimPrefix(caveat, "Callback-delivery libraries ("), ")")
	listed := map[string]bool{}
	for _, lib := range strings.Split(list, ", ") {
		listed[lib] = true
	}
	for _, lib := range callback {
		if !listed[lib] {
			t.Errorf("the b/op caveat does not name the callback-delivery library %q: %s", lib, caveat)
		}
	}
	// The pull side is described, never enumerated: the three read paths in this catalog
	// cost different things, so one list of names under one verb would be false of some of
	// them. gorilla-stream copies through gorilla's own buffers (messageWriter.ReadFrom)
	// and maws-conn reads into a caller buffer, so neither "allocates per read".
	for _, lib := range libsDelivering(deliveryPull) {
		if listed[lib] {
			t.Errorf("the b/op caveat names the pull-based library %q, which puts it under a "+
				"claim about read-path cost that is not true of every pull path: %s", lib, caveat)
		}
	}
}

// TestLegendMatchesRendering checks the legend never calls the ± a plain "95% CI
// half-width", and every cell annotation it uses is explained
func TestLegendMatchesRendering(t *testing.T) {
	legend := renderOverview()
	if strings.Contains(legend, "is the 95% CI half-width") {
		t.Error("legend still claims the ± is a 95% CI half-width")
	}
	for _, want := range []string{"(range)", "dropped", "bimodal", "≈0 B"} {
		if !strings.Contains(legend, want) {
			t.Errorf("legend must explain %q", want)
		}
	}
	if !strings.Contains(legend, "no bold at all") {
		t.Error("legend must explain that a group can intentionally show no bold winner")
	}
	if !strings.Contains(legend, "statistical tie") {
		t.Error("legend must explain that overlapping-CI cells share the bold as a tie")
	}
}

// TestIdleCellHonesty pins that the idle bytes/conn table surfaces drops and never
// presents a bimodal mixture median as a single figure
func TestIdleCellHonesty(t *testing.T) {
	mk := func(su stat.Summary) []CellSummary {
		return []CellSummary{{
			Cell:    result.Cell{Lib: "maws-engine", Workload: "idle", Conns: 10000},
			Status:  "ok",
			Reps:    5,
			Metrics: map[string]stat.Summary{"bytes_per_conn": su},
		}}
	}
	forEachNotation(t, renderIdleSections(mk(stat.Summary{
		N: 4, Dropped: 1, Median: 4200, CILo: 4100, CIHi: 4400,
		CIKind: stat.CIKindOrderStat, Filtered: true, Noisy: true,
	})), func(t *testing.T, got string) {
		if !strings.Contains(got, "[1/5 reps filtered]") || !strings.Contains(got, "⚠noisy") {
			t.Errorf("idle cell must surface drops + warning, got %q", got)
		}
	})

	forEachNotation(t, renderIdleSections(mk(stat.Summary{
		N: 5, Median: 3000, Noisy: true,
		Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3,
	})), func(t *testing.T, got string) {
		if !strings.Contains(got, `5000 B \| 1000 B`) || !strings.Contains(got, "bimodal") {
			t.Errorf("bimodal idle cell must show both absolute modes, got %q", got)
		}
		if !strings.Contains(got, "(3+2 reps)") {
			t.Errorf("bimodal idle cell must annotate per-mode rep counts, got %q", got)
		}
		if strings.Contains(got, "3000 B") {
			t.Errorf("bimodal idle cell must not headline its mixture median, got %q", got)
		}
	})
}

// TestRelBaseSkipsBimodal pins that a bimodal baseline anchors no ratio: a mode-flipping
// mixture median sits between the modes, so dividing by it would state a figure the run
// never measured. Such a row keeps its absolutes instead.
func TestRelBaseSkipsBimodal(t *testing.T) {
	const m = "bytes_per_conn"
	cols := []string{"maws-conn", "gorilla"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
			N: 5, Median: 1005, Noisy: true,
			Bimodal: true, ModeLo: 1005, ModeHi: 5025, ModeLoN: 3, ModeHiN: 2,
		}}},
		"gorilla": okCell(m, 4200),
	}}
	if _, ok := relBaseValue(r, "maws-conn", m); ok {
		t.Error("a bimodal cell must not anchor a ratio")
	}
	if v, ok := relBaseValue(r, "gorilla", m); !ok || v != 4200 {
		t.Errorf("relBaseValue(gorilla) = %v,%v; want 4200,true", v, ok)
	}

	cells := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols, []rowEntry{r}, map[string]bool{}).Rows[0].Cells
	if got := cells["gorilla"].Rel["maws-conn"]; got != "" {
		t.Errorf("ratio against the bimodal baseline = %q, want none", got)
	}
	// The cell still renders its absolute in relative mode, never a made-up multiple
	if got := mdCell(cells["gorilla"], "maws-conn", false); !strings.Contains(got, "4200 B") {
		t.Errorf("cell with no baseline ratio = %q, want the absolute 4200 B", got)
	}
}

// TestAggregateExposesOps pins that aggregate summarises the per-window op count
// (the floor check's numerator) for workloads carrying per-op metrics
func TestAggregateExposesOps(t *testing.T) {
	sum := aggregate([]result.Result{{
		Cell:   result.Cell{Lib: "maws-engine", Workload: "echo", Size: 512, Conns: 1000},
		Status: result.OK,
		Ops:    4_200_000, BytesPerOp: 0.016, MBPerSec: 700,
	}})[0]
	ops, ok := sum.Metrics["ops"]
	if !ok || ops.Median != 4_200_000 {
		t.Fatalf("echo cell must expose ops median 4.2e6, got %+v (ok=%v)", ops, ok)
	}
}
