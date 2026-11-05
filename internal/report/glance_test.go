package report

import (
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// TestResolveBaselinesRouting pins the baseline resolution: a group with a present
// member needs a baseline of its own group that ran, a group nobody ran needs none,
// and every failure names the group's present members so the operator can fix it
func TestResolveBaselinesRouting(t *testing.T) {
	present := map[string]bool{"maws-engine": true, "nbio": true, "maws-conn": true, "gorilla": true}
	opts := Options{BaseEpoll: "maws-engine", BaseGPC: "maws-conn"}
	got, err := resolveBaselines(present, opts)
	if err != nil {
		t.Fatalf("resolveBaselines(valid) error: %v", err)
	}
	if got[groupEpoll] != "maws-engine" || got[groupGPC] != "maws-conn" {
		t.Errorf("baselines = %v, want maws-engine / maws-conn", got)
	}

	// A group nobody ran needs no baseline, and its absence is not an error
	onlyEpoll := map[string]bool{"maws-engine": true, "nbio": true}
	got, err = resolveBaselines(onlyEpoll, Options{BaseEpoll: "maws-engine"})
	if err != nil {
		t.Fatalf("resolveBaselines(one group) error: %v", err)
	}
	if len(got) != 1 || got[groupEpoll] != "maws-engine" {
		t.Errorf("baselines = %v, want only the event-loop entry", got)
	}

	// No baseline for a group that ran: an error naming that group's present members
	_, err = resolveBaselines(present, Options{BaseGPC: "maws-conn"})
	if err == nil {
		t.Fatal("a present group with no baseline must be an error")
	}
	for _, want := range []string{groupEpoll, "maws-engine", "nbio", "--base-epoll", "base_epoll"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing-baseline error %q must mention %q", err, want)
		}
	}

	// A library from the other group is a misroute, not a silent reassignment
	if _, err := resolveBaselines(present, Options{BaseEpoll: "maws-conn", BaseGPC: "maws-conn"}); err == nil {
		t.Error("a baseline from another group must be an error")
	}

	// A baseline that did not run cannot anchor anything
	_, err = resolveBaselines(present, Options{BaseEpoll: "maws-engine", BaseGPC: "gws"})
	if err == nil {
		t.Fatal("a baseline that did not run must be an error")
	}
	if !strings.Contains(err.Error(), "did not run") {
		t.Errorf("absent-baseline error = %q, want it to say the library did not run", err)
	}

	// Every group is resolved by the same rule, the streaming-API one included: a run that
	// reaches it needs its reference point, named by its own flag and preset field
	streaming := map[string]bool{"maws-conn": true, "maws-stream": true, "gorilla-stream": true}
	_, err = resolveBaselines(streaming, Options{BaseGPC: "maws-conn"})
	if err == nil {
		t.Fatal("a present streaming-API group with no baseline must be an error")
	}
	for _, want := range []string{groupStream, "maws-stream", "gorilla-stream", "--base-stream", "base_stream"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing-baseline error %q must mention %q", err, want)
		}
	}
	if _, err := resolveBaselines(streaming, Options{BaseGPC: "maws-conn", BaseStream: "gorilla"}); err == nil {
		t.Error("a goroutine-per-conn library in --base-stream must be an error")
	}
	got, err = resolveBaselines(streaming, Options{BaseGPC: "maws-conn", BaseStream: "maws-stream"})
	if err != nil {
		t.Fatalf("resolveBaselines(streaming) error: %v", err)
	}
	if got[groupStream] != "maws-stream" {
		t.Errorf("baselines = %v, want the streaming-API entry to be maws-stream", got)
	}

	// A name is checked against its group whether or not that group ran. The flag path has
	// no other membership check, and bench run stamps what it resolves into the results
	// dir's preset.yml - where the preset loader, which does check regardless of presence,
	// would then refuse to read it back.
	for _, misrouted := range []string{"gorilla", "not-a-library"} {
		o := Options{BaseEpoll: "maws-engine", BaseGPC: "maws-conn", BaseStream: misrouted}
		got, err := resolveBaselines(present, o)
		if err == nil {
			t.Errorf("--base-stream %q resolved to %v with no streaming column, want a misroute error",
				misrouted, got)
			continue
		}
		for _, want := range []string{misrouted, groupStream, "--base-stream", "base_stream"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("misroute error %q must mention %q", err, want)
			}
		}
	}

	// ValidateBaselines is the same decision over the library list a run will produce
	if err := ValidateBaselines([]string{"maws-engine", "gorilla"}, Options{BaseEpoll: "maws-engine", BaseGPC: "gorilla"}); err != nil {
		t.Errorf("ValidateBaselines(valid) = %v, want nil", err)
	}
	if err := ValidateBaselines([]string{"maws-engine", "gorilla"}, Options{BaseEpoll: "maws-engine"}); err == nil {
		t.Error("ValidateBaselines must reject a present group with no baseline")
	}
	if err := ValidateBaselines([]string{"maws-conn", "coder-stream"}, Options{BaseGPC: "maws-conn"}); err == nil {
		t.Error("ValidateBaselines must reject a run reaching the streaming-API group with no baseline")
	}
}

// okCell builds an OK CellSummary carrying a single metric median
func okCell(metric string, v float64) CellSummary {
	return CellSummary{Status: "ok", Metrics: map[string]stat.Summary{metric: {Median: v}}}
}

// cbCell builds a client-bound CellSummary carrying a single bound-metric median
func cbCell(metric string, v float64) CellSummary {
	return CellSummary{Status: "client_bound", BoundMetrics: map[string]stat.Summary{metric: {Median: v}}}
}

// okCellCI builds an OK CellSummary with an explicit median CI and noisy flag
func okCellCI(metric string, med, lo, hi float64, noisy bool) CellSummary {
	return CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{metric: {
		N: 5, Median: med, CILo: lo, CIHi: hi, CIKind: stat.CIKindOrderStat, Noisy: noisy,
	}}}
}

// cbCellCI builds a client-bound CellSummary with an explicit bound-metric CI
func cbCellCI(metric string, med, lo, hi float64, noisy bool) CellSummary {
	return CellSummary{Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{metric: {
		N: 5, Median: med, CILo: lo, CIHi: hi, CIKind: stat.CIKindOrderStat, Noisy: noisy,
	}}}
}

// renderGlanceCell renders one projected group summary as Markdown
func renderGlanceCell(r rowEntry, cols []string, grp libGroup, metric string, lowerBetter bool, base string) string {
	md := MetricDef{Metric: metric, LowerBetter: lowerBetter}
	return mdGlanceCell(projectGlanceCell(r, cols, grp, md, base))
}

// TestGlanceBaselineStanding pins the summary cell: the baseline's name plus a
// goodness-oriented signed percent against the best other measured member - the
// runner-up when the baseline leads, the leader when it trails
func TestGlanceBaselineStanding(t *testing.T) {
	const mb = "mb_per_sec" // higher is better
	cols := []string{"maws-conn", "gorilla", "coder"}
	gpc := gpcLoop()

	// Baseline leads: compared to the runner-up, positive
	lead := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 2292.6),
		"gorilla":    okCell(mb, 2100.0),
		"coder":      okCell(mb, 2028.0),
	}}
	if got, want := renderGlanceCell(lead, cols, gpc, mb, false, "maws-conn"), "maws-conn +9% (gorilla)"; got != want {
		t.Errorf("leading baseline cell = %q, want %q", got, want)
	}

	// Baseline trails: the gap is stated from the leader's side, so it is the same
	// figure the leader's own cell would state, with the sign flipped
	if got, want := renderGlanceCell(lead, cols, gpc, mb, false, "coder"), "coder -13% (maws-conn)"; got != want {
		t.Errorf("trailing baseline cell = %q, want %q", got, want)
	}

	// Lower-is-better: the sign stays goodness-oriented, so the faster baseline is +
	const p99 = "p99_ns"
	lat := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(p99, 100),
		"gorilla":    okCell(p99, 130),
	}}
	if got, want := renderGlanceCell(lat, cols, gpc, p99, true, "maws-conn"), "maws-conn +30% (gorilla)"; got != want {
		t.Errorf("lower-is-better leading cell = %q, want %q", got, want)
	}
	if got, want := renderGlanceCell(lat, cols, gpc, p99, true, "gorilla"), "gorilla -30% (maws-conn)"; got != want {
		t.Errorf("lower-is-better trailing cell = %q, want %q", got, want)
	}

	// The two directions are symmetric: one 1.3x gap, one magnitude, opposite signs
	if lead, trail := renderGlanceCell(lat, cols, gpc, p99, true, "maws-conn"), renderGlanceCell(lat, cols, gpc, p99, true, "gorilla"); !strings.Contains(lead, "+30%") || !strings.Contains(trail, "-30%") {
		t.Errorf("a gap must read the same either way round, got %q and %q", lead, trail)
	}

	// The only measured entrant: the name alone, never a percent against nothing
	sole := rowEntry{byLib: map[string]CellSummary{"maws-conn": okCell(mb, 2292.6)}}
	if got, want := renderGlanceCell(sole, cols, gpc, mb, false, "maws-conn"), "maws-conn"; got != want {
		t.Errorf("sole-entrant cell = %q, want %q", got, want)
	}
}

// TestGlanceUnrankableBaselineNamesItsOwnCause pins that a baseline with no rankable
// value says which cause: "load-limited" only where the load generator really was the
// limit, the cell's own annotation for a skip or a saturation, and the table's "-" for a
// row it never ran. The report's Overview defines load-limited as a generator failure,
// so spending that word on a library that simply did not run would assert something the
// run never observed.
func TestGlanceUnrankableBaselineNamesItsOwnCause(t *testing.T) {
	const mb = "mb_per_sec"
	cols := []string{"maws-engine", "nbio"}
	el := evLoop()

	cases := map[string]struct {
		s    CellSummary
		want string
	}{
		"client-bound": {cbCell(mb, 1500), "load-limited"},
		// A client-bound cell whose only figure for this metric is the under-load one is
		// load-limited too: the generator set it either way. The raw "~ client_bound"
		// annotation is a token neither the caption nor the legend admits.
		"client-bound-under-load": {CellSummary{Status: "client_bound", Reps: 5,
			UnderLoadMetrics: map[string]stat.Summary{mb: {N: 5, Median: 1500}}}, "load-limited"},
		"client-bound-no-metric": {CellSummary{Status: "client_bound", Reps: 5}, "load-limited"},
		"skipped":                {CellSummary{Status: "skip", Reason: "no TLS"}, "✗ skip (no TLS)"},
		"failed":                 {CellSummary{Status: "fail", Reason: "panic"}, "✗ fail (panic)"},
		"saturated":              {CellSummary{Status: "server_saturated", Reason: "queue p99 4ms"}, "▲ server_saturated (queue p99 4ms)"},
		"ok-no-metric":           {CellSummary{Status: "ok"}, "-"},
	}
	for name, tc := range cases {
		r := rowEntry{byLib: map[string]CellSummary{"maws-engine": tc.s, "nbio": okCell(mb, 1800)}}
		got := renderGlanceCell(r, cols, el, mb, false, "maws-engine")
		if got != tc.want {
			t.Errorf("%s baseline cell = %q, want %q", name, got, tc.want)
		}
		if strings.Contains(got, "client_bound") {
			t.Errorf("%s baseline cell = %q, but the Results caption and legend admit no such token", name, got)
		}
	}

	// Absent from the row entirely: the same token the tables use for "did not run"
	absent := rowEntry{byLib: map[string]CellSummary{"nbio": okCell(mb, 1800)}}
	if got := renderGlanceCell(absent, cols, el, mb, false, "maws-engine"); got != "-" {
		t.Errorf("absent baseline cell = %q, want -", got)
	}
}

// TestGlanceNoiseSurvivesWithoutARival pins that the noise marker is never lost with the
// rival: a baseline that is the only measured entrant, or whose rival admits no ratio,
// still says it is noisy. The compact ⚠ rides with the rival's name, so a cell without
// one must carry the long marker instead.
func TestGlanceNoiseSurvivesWithoutARival(t *testing.T) {
	const mb = "mb_per_sec"
	cols := []string{"maws-engine", "nbio"}
	el := evLoop()

	sole := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 4200, 2000, 6000, true),
	}}
	if got, want := renderGlanceCell(sole, cols, el, mb, false, "maws-engine"), "maws-engine ⚠noisy"; got != want {
		t.Errorf("sole noisy baseline = %q, want %q", got, want)
	}

	// Clean and alone: no marker at all
	clean := rowEntry{byLib: map[string]CellSummary{"maws-engine": okCellCI(mb, 4200, 4100, 4300, false)}}
	if got, want := renderGlanceCell(clean, cols, el, mb, false, "maws-engine"), "maws-engine"; got != want {
		t.Errorf("sole clean baseline = %q, want %q", got, want)
	}

	// A rival that admits no ratio (a zero median) must not swallow the marker either -
	// and, since that rival did run, the cell must name it and what stands in the way of a
	// gap rather than read as the sole-entrant one
	degenerate := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 4200, 2000, 6000, true),
		"nbio":         okCell(mb, 0),
	}}
	if got, want := renderGlanceCell(degenerate, cols, el, mb, false, "maws-engine"), "maws-engine ⚠noisy (nbio, measures 0)"; got != want {
		t.Errorf("noisy baseline with a degenerate rival = %q, want %q", got, want)
	}
}

// TestGlanceSoleEntrantIsNotSpentOnARivalThatRan distinguishes a sole measured
// entrant from a baseline whose measured rivals cannot support a comparison
func TestGlanceSoleEntrantIsNotSpentOnARivalThatRan(t *testing.T) {
	const mb = "bytes_per_conn" // lower is better
	cols := []string{"maws-conn", "gorilla"}
	gpc := gpcLoop()
	bimodal := stat.Summary{N: 5, Median: 3000, Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3}

	// gorilla ran and produced a figure - a mode pair the table bolds - but no ratio, so the
	// cell names it and says what stands in the way of a gap
	ran := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 1005),
		"gorilla":    {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: bimodal}},
	}}
	if got, want := renderGlanceCell(ran, cols, gpc, mb, true, "maws-conn"), "maws-conn (gorilla, bimodal)"; got != want {
		t.Errorf("rival that ran but backs no gap = %q, want %q", got, want)
	}
	// The same row's table does bold that rival, which is what makes the bare name wrong
	best := groupBests(ran, cols, mb, true)
	if !best["gorilla"] {
		t.Fatalf("fixture invariant broken: want the bimodal rival bolded in the table, got %v", best)
	}

	// A rival that never produced a figure leaves the baseline the only measured entrant,
	// which is exactly what the bare name means
	skipped := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 1005),
		"gorilla":    {Status: "skip", Reason: "no TLS"},
	}}
	if got, want := renderGlanceCell(skipped, cols, gpc, mb, true, "maws-conn"), "maws-conn"; got != want {
		t.Errorf("sole measured entrant = %q, want %q", got, want)
	}
}

// TestGlanceBoundRivalIsStatedEitherWayRound pins that a client-bound rival is ranked
// against the baseline the same way the table ranks it - on the figure it was measured at
// - whichever side of the baseline that lands on. Skipping it while it leads would let
// the cell claim a group lead the run's own data contradicts; skipping it while it trails
// but still outranks every measured member states the larger gap to a weaker library,
// which is the same overstatement mirrored. The gap against a bound is one-sided either
// way, so it reads "or worse".
func TestGlanceBoundRivalIsStatedEitherWayRound(t *testing.T) {
	const mb = "mb_per_sec" // higher is better, so a client-bound value is a floor
	cols := []string{"maws-conn", "gorilla", "gws"}
	gpc := gpcLoop()

	// gws is client-bound at a floor of 200 - already above maws-conn's measured 150,
	// and above every measured member
	ahead := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 150),
		"gws":        cbCell(mb, 200),
		"gorilla":    okCell(mb, 120),
	}}
	if got, want := renderGlanceCell(ahead, cols, gpc, mb, false, "maws-conn"), "maws-conn -33% or worse (gws, floor)"; got != want {
		t.Errorf("leading bound = %q, want %q", got, want)
	}

	// The same bound below the baseline but above every measured member: it is still the
	// nearest rival, and its floor still bounds the baseline's lead from above. Naming
	// gorilla here would state +25% against a library the run puts third.
	behind := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 150),
		"gws":        cbCell(mb, 140),
		"gorilla":    okCell(mb, 120),
	}}
	got := renderGlanceCell(behind, cols, gpc, mb, false, "maws-conn")
	if want := "maws-conn ~tie or worse (gws, floor)"; got != want {
		t.Errorf("trailing bound = %q, want %q", got, want)
	}
	if strings.Contains(got, "gorilla") || strings.Contains(got, "+25%") {
		t.Errorf("cell = %q, but gws outranks gorilla: the gap must be stated against the nearer rival", got)
	}

	// A bound whose measured figure trails even the runner-up is still not separated from the
	// baseline - a floor is open upward - so the table bolds it beside the baseline and the
	// cell states that tie. A firm +25% over gorilla would be the summary claiming a lead the
	// bold one section below withholds, against a library that same bold ranks third.
	third := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 150),
		"gws":        cbCell(mb, 100),
		"gorilla":    okCell(mb, 120),
	}}
	if best := groupBests(third, cols, mb, false); !best["maws-conn"] || !best["gws"] || best["gorilla"] {
		t.Fatalf("fixture invariant broken: bold set = %v, want the baseline sharing it with the bound "+
			"and not with gorilla", best)
	}
	if got, want := renderGlanceCell(third, cols, gpc, mb, false, "maws-conn"), "maws-conn ~tie or worse (gws, floor)"; got != want {
		t.Errorf("third-place bound = %q, want %q", got, want)
	}
}

// TestGlanceRivalIsTheBestMember pins which rival a deficit is stated against when a
// beating bound and a measured leader both exist: the better value, which is what "the
// leader when the baseline does not lead" means. A bound that merely cleared the
// baseline must not displace a measured library that is further ahead - the cell would
// then state a smaller deficit than the run's own data supports.
func TestGlanceRivalIsTheBestMember(t *testing.T) {
	const mb = "mb_per_sec" // higher is better
	cols := []string{"maws-conn", "gorilla", "gws"}
	gpc := gpcLoop()

	// gorilla measured 200 is the real leader; gws is only bound at a floor of 160
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 150),
		"gorilla":    okCell(mb, 200),
		"gws":        cbCell(mb, 160),
	}}
	if got, want := renderGlanceCell(r, cols, gpc, mb, false, "maws-conn"), "maws-conn -33% (gorilla)"; got != want {
		t.Errorf("cell = %q, want the measured leader %q", got, want)
	}

	// Lower-is-better: the ceiling at 120 is the better rival, so it is the one stated
	const p99 = "p99_ns"
	lat := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(p99, 200),
		"gorilla":    okCell(p99, 160),
		"gws":        cbCell(p99, 120),
	}}
	if got, want := renderGlanceCell(lat, cols, gpc, p99, true, "maws-conn"), "maws-conn -67% or worse (gws, ceiling)"; got != want {
		t.Errorf("cell = %q, want the leading bound %q", got, want)
	}
}

// Bound rivals qualify both tied and separated verdicts with "or worse"
func TestGlanceBoundRivalAdmitsNoTie(t *testing.T) {
	const mb = "mb_per_sec" // higher is better -> the bound is a floor
	cols := []string{"maws-conn", "gws"}
	gpc := gpcLoop()

	overlap := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(mb, 150, 140, 300, false),
		"gws":        cbCellCI(mb, 200, 180, 220, false),
	}}
	got := renderGlanceCell(overlap, cols, gpc, mb, false, "maws-conn")
	if got != "maws-conn ~tie or worse (gws, floor)" {
		t.Errorf("overlapping bound rival = %q, want '~tie or worse'", got)
	}
	if strings.Contains(got, "~tie (") {
		t.Errorf("a bound rival must never back a plain ~tie, got %q", got)
	}

	// Clear of the floor's lower end: the deficit is established, and still one-sided
	disjoint := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(mb, 150, 140, 160, false),
		"gws":        cbCellCI(mb, 200, 180, 220, false),
	}}
	if got, want := renderGlanceCell(disjoint, cols, gpc, mb, false, "maws-conn"), "maws-conn -33% or worse (gws, floor)"; got != want {
		t.Errorf("disjoint bound rival = %q, want %q", got, want)
	}
}

// TestGlanceBimodalRivalIsNamedNotSkipped pins the rival a cell states itself against: the
// best other member by the ranking the tables bold on, not the best one that happens to
// admit a percent. A bimodal rival cannot back a percent - its median sits between the
// modes, so a gap measured against it describes no state the server was ever in - but
// skipping it silently states the larger gap to a weaker library while the table below
// bolds the one that was passed over. The cell names it and says what stands in the way.
func TestGlanceBimodalRivalIsNamedNotSkipped(t *testing.T) {
	const mb = "mb_per_sec"
	cols := []string{"maws-conn", "gorilla", "coder"}
	gpc := gpcLoop()
	bimodal := stat.Summary{N: 5, Median: 3000, Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(mb, 500, 495, 505, false),
		"gorilla":    {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: bimodal}},
		"coder":      okCellCI(mb, 400, 395, 405, false),
	}}
	got := renderGlanceCell(r, cols, gpc, mb, false, "maws-conn")
	if want := "maws-conn (gorilla, bimodal)"; got != want {
		t.Errorf("cell = %q, want %q: the ranked rival, named, with no percent", got, want)
	}
	if strings.Contains(got, "%") {
		t.Errorf("a bimodal rival must not back a percent, got %q", got)
	}
	// The row's own data is why: gorilla outranks the baseline in both of its modes, so a
	// "+25% (coder)" cell would claim a group lead the run contradicts
	if v := bestOf(r, cols, mb, false); v.best != "gorilla" {
		t.Fatalf("fixture invariant broken: want the bimodal rival ranked best, got %q", v.best)
	}

	// The same shape as a client-bound floor above the baseline: a bimodal bound bounds
	// neither mode, so it states no percent either
	biBound := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(mb, 500, 495, 505, false),
		"gorilla":    {Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{mb: bimodal}},
		"coder":      okCellCI(mb, 400, 395, 405, false),
	}}
	if got, want := renderGlanceCell(biBound, cols, gpc, mb, false, "maws-conn"), "maws-conn (gorilla, bimodal)"; got != want {
		t.Errorf("bimodal bound rival = %q, want %q", got, want)
	}

	// A lower-ranked bimodal member does not displace the measured runner-up
	// used for the comparison
	weak := stat.Summary{N: 5, Median: 300, Bimodal: true, ModeLo: 200, ModeHi: 400, ModeLoN: 2, ModeHiN: 3}
	ranked := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(mb, 500, 495, 505, false),
		"gorilla":    {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: weak}},
		"coder":      okCellCI(mb, 400, 395, 405, false),
	}}
	if got, want := renderGlanceCell(ranked, cols, gpc, mb, false, "maws-conn"), "maws-conn +25% (coder)"; got != want {
		t.Errorf("bimodal member ranked below the runner-up = %q, want %q", got, want)
	}
}

// TestGlancePercentNeedsARatioOnBothSides pins the Results percent to the rule the tables
// one section below apply to a denominator: a figure the report refuses to divide by cannot
// back a gap either. The self-flattering direction is the one that matters - a baseline the
// report will only ever print as 0 must not anchor a four-figure lead.
func TestGlancePercentNeedsARatioOnBothSides(t *testing.T) {
	const bc = "bytes_per_conn" // lower is better, printed "%.0f B"
	cols := []string{"maws-conn", "gorilla"}
	gpc := gpcLoop()

	// 0.4 rounds to nothing at this column's whole-byte precision, so the table refuses it
	// as a denominator and the overview states no percent off the same figure either. The
	// absolute notation still prints the figure, widened - the refusal is about the precision
	// the column is read at, and the reason names that rather than claiming nothing is stated
	tiny := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(bc, 0.4),
		"gorilla":    okCell(bc, 100),
	}}
	if got, want := renderGlanceCell(tiny, cols, gpc, bc, true, "maws-conn"),
		"maws-conn (no gap: rounds to nothing at its column's ordinary precision)"; got != want {
		t.Errorf("baseline the report prints as 0 = %q, want %q", got, want)
	}
	if _, ok := relBaseValue(tiny, "maws-conn", bc); ok {
		t.Fatal("fixture invariant broken: the table must refuse this figure as a denominator, " +
			"or the two sections are not being held to one rule")
	}

	// The same rule on the rival's side, where the direction flatters nobody: no percent,
	// and the rival named with what stands in the way
	rivalTiny := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(bc, 100),
		"gorilla":    okCell(bc, 0.4),
	}}
	if got, want := renderGlanceCell(rivalTiny, cols, gpc, bc, true, "maws-conn"),
		"maws-conn (gorilla, rounds to nothing at its column's ordinary precision)"; got != want {
		t.Errorf("rival the report prints as 0 = %q, want %q", got, want)
	}

	// A below-floor per-op figure is the same objection one threshold lower. Its noise marker
	// stays suppressed, exactly as the table suppresses it: a cell the table prints as a clean
	// "≈0" must not read noisy in the overview.
	const ap = "allocs_per_op"
	floored := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			"ops": {Median: 1e6}, ap: {N: 5, Median: 0.0001, Noisy: true},
		}},
		"gorilla": okCell(ap, 8),
	}}
	if got, want := renderGlanceCell(floored, cols, gpc, ap, true, "maws-conn"),
		"maws-conn (no gap: below the measurement floor)"; got != want {
		t.Errorf("below-floor baseline = %q, want %q", got, want)
	}
	if got := renderCell(floored, cols, "maws-conn", ap, true); strings.Contains(got, "⚠noisy") {
		t.Fatalf("fixture invariant broken: the table cell must read clean, got %q", got)
	}
}

// TestGlanceTieAndNoise pins the statistical decisions carried over verbatim:
// overlapping intervals render ~tie instead of a percent that would overclaim, and a
// noisy cell on either side carries a ⚠
func TestGlanceTieAndNoise(t *testing.T) {
	const mb = "mb_per_sec" // higher is better
	cols := []string{"maws-engine", "nbio"}
	el := evLoop()

	overlap := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 2292.6, 2250, 2340, false),
		"nbio":         okCellCI(mb, 2028.0, 2000, 2260, false), // upper CI reaches into the baseline's
	}}
	if got, want := renderGlanceCell(overlap, cols, el, mb, false, "maws-engine"), "maws-engine ~tie (nbio)"; got != want {
		t.Errorf("overlapping-CI cell = %q, want %q", got, want)
	}

	noisyBase := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 2292.6, 2250, 2340, true),
		"nbio":         okCellCI(mb, 2028.0, 2000, 2050, false),
	}}
	if got, want := renderGlanceCell(noisyBase, cols, el, mb, false, "maws-engine"), "maws-engine +13%⚠ (nbio)"; got != want {
		t.Errorf("noisy-baseline cell = %q, want %q", got, want)
	}

	noisyTarget := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 2292.6, 2250, 2340, false),
		"nbio":         okCellCI(mb, 2028.0, 2000, 2050, true),
	}}
	if got, want := renderGlanceCell(noisyTarget, cols, el, mb, false, "maws-engine"), "maws-engine +13%⚠ (nbio)"; got != want {
		t.Errorf("noisy-target cell = %q, want %q", got, want)
	}

	clean := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 2292.6, 2250, 2340, false),
		"nbio":         okCellCI(mb, 2028.0, 2000, 2050, false),
	}}
	if got, want := renderGlanceCell(clean, cols, el, mb, false, "maws-engine"), "maws-engine +13% (nbio)"; got != want {
		t.Errorf("clean disjoint cell = %q, want %q", got, want)
	}
}

// TestGlanceBoundTargetNeverBacksAPointGap pins that a client-bound rival never backs a
// bare percent: it is named, since it out-ranks every measured member, but the gap it
// backs is one-sided and says so. A plain "+15% (coder)" here would state a definite lead
// over the third-place library while the second could be anywhere above its floor.
func TestGlanceBoundTargetNeverBacksAPointGap(t *testing.T) {
	const mb = "mb_per_sec"
	cols := []string{"maws-conn", "gorilla", "coder"}
	gpc := gpcLoop()
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCell(mb, 2292.6),
		"gorilla":    cbCell(mb, 2280.0), // out-ranks coder, and its truth can only be higher
		"coder":      okCell(mb, 2000.0),
	}}
	got := renderGlanceCell(r, cols, gpc, mb, false, "maws-conn")
	if want := "maws-conn ~tie or worse (gorilla, floor)"; got != want {
		t.Errorf("bound-rival cell = %q, want %q", got, want)
	}
	if strings.Contains(got, "+15%") {
		t.Errorf("cell = %q, but a one-sided bound cannot back a definite lead", got)
	}
}

// TestPctTextNeverPrintsASignedZeroForARealGap pins how a gap is printed: an explicit
// sign, whole percents once a gap is big enough to round to one, and a decimal below
// that, so "+0%" can only ever mean a dead heat. The boundary matters twice over - the
// chart tooltip states the same gap from the same rule, so a value that rounds one way
// here and another there would have one gap read two ways in one document.
func TestPctTextNeverPrintsASignedZeroForARealGap(t *testing.T) {
	cases := []struct {
		pct  float64
		want string
	}{
		{0, "+0%"},
		{0.02, "+0.0%"},
		{-0.2495, "-0.2%"},
		{0.2495, "+0.2%"},
		{0.5, "+0.5%"},  // rounds to a whole zero, so it keeps its decimal
		{-0.5, "-0.5%"}, // and never becomes "-0%"
		{0.51, "+1%"},
		{-0.6, "-1%"},
		{13.4, "+13%"},
		{-66.4, "-66%"},
		{22930.44, "+22930%"},
	}
	for _, tc := range cases {
		if got := pctText(tc.pct); got != tc.want {
			t.Errorf("pctText(%v) = %q, want %q", tc.pct, got, tc.want)
		}
	}
	// A signed zero must be unreachable for any gap that is not exactly zero
	for _, pct := range []float64{1e-9, -1e-9, 0.049, -0.049, 0.4999, -0.4999} {
		if got := pctText(pct); got == "+0%" || got == "-0%" {
			t.Errorf("pctText(%v) = %q, but only a dead heat may print a signed zero", pct, got)
		}
	}
}

// TestGlanceBimodalBaseline pins that a mode-flipping baseline states no percent off a
// mixture median that sits between the modes, and says so the way every blocked baseline
// does: the glance caption, the legend and the README all promise "(no gap: ...)" there,
// and a token of its own would be one no rule in the document covers
func TestGlanceBimodalBaseline(t *testing.T) {
	const m = "msgs_per_sec" // churn cycles/s, higher is better
	cols := []string{"maws-engine", "nbio"}
	el := evLoop()

	// maws-engine churn@1024 artifact shape: filtered median 155.6k, minority mode 21.5k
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
	got := renderGlanceCell(r, cols, el, m, false, "maws-engine")
	if got != "maws-engine ⚠noisy (no gap: bimodal)" {
		t.Errorf("bimodal baseline cell = %q, want 'maws-engine ⚠noisy (no gap: bimodal)'", got)
	}
	if strings.Contains(got, "%") || strings.Contains(got, "~tie") {
		t.Errorf("bimodal baseline must carry no percent, got %q", got)
	}
	// Every reason this cell can carry has to come out of one rule set, or the legend's
	// "(no gap: ...)" covers some of them and leaves the rest undecodable
	if why := ratioBlocker(bimodal, m); !strings.Contains(got, "(no gap: "+why+")") {
		t.Errorf("cell %q does not state ratioBlocker's own reason %q", got, why)
	}
}

// TestGlanceCellsPerBaseline pins the per-candidate cells the interactive view switches
// between: one per present group member, with the configured baseline named as Base and
// every candidate's percent decided in Go
func TestGlanceCellsPerBaseline(t *testing.T) {
	const mb = "mb_per_sec"
	cols := []string{"maws-conn", "gorilla", "coder"}
	gpc := gpcLoop()
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(mb, 2292.6, 2250, 2340, false),
		"gorilla":    okCellCI(mb, 2100.0, 2060, 2140, false),
		"coder":      okCellCI(mb, 2028.0, 2000, 2050, false),
	}}
	gc := projectGlanceCells(r, cols, gpc, MetricDef{Metric: mb}, "maws-conn")
	if gc.Base != "maws-conn" {
		t.Errorf("configured Base = %q, want maws-conn", gc.Base)
	}
	if len(gc.ByBase) != 3 {
		t.Fatalf("ByBase has %d entries, want one per present member: %v", len(gc.ByBase), gc.ByBase)
	}
	if got := mdGlanceCell(gc.Cell(gc.Base)); got != "maws-conn +9% (gorilla)" {
		t.Errorf("default cell = %q, want 'maws-conn +9%% (gorilla)'", got)
	}
	if got := mdGlanceCell(gc.Cell("coder")); got != "coder -13% (maws-conn)" {
		t.Errorf("coder-baseline cell = %q, want 'coder -13%% (maws-conn)'", got)
	}
	// A baseline with no cell in this row reads as did-not-run, never a blank and never
	// a load-generator failure that did not happen
	if got := mdGlanceCell(gc.Cell("gws")); got != "-" {
		t.Errorf("unknown-baseline cell = %q, want -", got)
	}
}

// TestGlanceMissingBaselineColumnReadsAsDidNotRun pins the fallback token: a baseline
// with no cell at all in a workload never ran it, which the report writes as "-".
// Spending "load-limited" there would assert a load-generator failure the run never saw -
// and the same row's table may well show another library at full speed.
func TestGlanceMissingBaselineColumnReadsAsDidNotRun(t *testing.T) {
	const m = "msgs_per_sec"
	cols := []string{"gws"} // the goroutine group ran gws only
	gc := projectGlanceCells(rowEntry{byLib: map[string]CellSummary{
		"gws": okCell(m, 72000),
	}}, cols, gpcLoop(), MetricDef{Metric: m}, "maws-conn")

	if got := mdGlanceCell(gc.Cell(gc.Base)); got != "-" {
		t.Errorf("absent-baseline column = %q, want - (the did-not-run token)", got)
	}
	// The library that did run is still selectable as a baseline, and states itself
	if got := mdGlanceCell(gc.Cell("gws")); got != "gws" {
		t.Errorf("present baseline = %q, want the sole-entrant name", got)
	}
}

// TestTieAndBoldAgreeAboutOneBoundPair pins the Results overview and the table beneath it
// to one interval rule. A client-bound entrant is a one-sided bound: its truth can only be
// better than the figure it was measured at, so a bound that trails the baseline is not
// separated from it. Reading that same bound as a two-sided interval for the bold and as a
// one-sided one for the ~tie made one section refuse the win the other crowned.
func TestTieAndBoldAgreeAboutOneBoundPair(t *testing.T) {
	const mb = "mb_per_sec" // higher is better, so a client-bound figure is a floor
	cols := []string{"maws-conn", "gorilla", "gws"}
	gpc := gpcLoop()
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(mb, 1500, 1450, 1550, false),
		"gorilla":    okCellCI(mb, 900, 880, 920, false),
		"gws":        cbCellCI(mb, 1200, 1188, 1212, false),
	}}
	// The fixture is the shape that separates the two readings: as a two-sided interval the
	// bound sits wholly below the baseline, as the one-sided one it is it reaches past it
	if _, hi, _ := rankInterval(r.byLib["gws"], mb); hi >= 1450 {
		t.Fatalf("fixture invariant broken: the bound's two-sided interval must sit below the baseline's, got hi=%v", hi)
	}

	got := renderGlanceCell(r, cols, gpc, mb, false, "maws-conn")
	if got != "maws-conn ~tie or worse (gws, floor)" {
		t.Errorf("Results cell = %q, want the one-sided tie against the bound", got)
	}
	best := groupBests(r, cols, mb, false)
	if !best["maws-conn"] || !best["gws"] {
		t.Errorf("bold set = %v, want the baseline and the bound sharing it: the overview calls them tied, "+
			"and a sole bold there means an interval disjoint from every contender's", best)
	}
	if best["gorilla"] {
		t.Errorf("bold set = %v, want a measured library the intervals really do separate left out", best)
	}
}

// TestResultsTieMatchesTheBoldEverywhere scans the reviewed fixture rather than one shape:
// wherever a Results cell states a tie the table beneath shares the bold between those two
// libraries, and wherever it states a gap it does not. The two sections make that call from
// one function. Independent comparison decisions could make their verdicts disagree.
//
// The named pair is not the whole claim. A gap is a claim about the baseline's standing in its
// group, so it also has to hold against every other member: a percent printed while any member
// shares the baseline's bold is the summary claiming a lead the table withholds, whether or not
// that member is the one the cell names.
func TestResultsTieMatchesTheBoldEverywhere(t *testing.T) {
	// Two fixtures: the reviewed matrix for breadth, and the row where the two rankings part
	// company for the second arm - a fixture in which no bold is ever shared cannot fail it
	t.Run("reviewed fixture", func(t *testing.T) {
		ties, gaps, _ := scanResultsAgainstBold(t, cmpProofSummaries())
		if ties == 0 || gaps == 0 {
			t.Fatalf("fixture invariant broken: the scan needs both verdicts to mean anything, got %d ties and %d gaps", ties, gaps)
		}
	})
	t.Run("shared bold", func(t *testing.T) {
		ties, gaps, shared := scanResultsAgainstBold(t, boldSharedSummaries())
		if shared == 0 || ties == 0 || gaps == 0 {
			t.Fatalf("fixture invariant broken: the second arm needs a baseline whose bold another member "+
				"shares, and both verdicts, got %d shared / %d ties / %d gaps", shared, ties, gaps)
		}
	})
}

// scanResultsAgainstBold is the property in TestResultsTieMatchesTheBoldEverywhere, run over
// one set of summaries. It returns how many verdicts of each kind it saw and how many baselines
// shared their bold, so a caller can refuse a fixture that asserts nothing.
func scanResultsAgainstBold(t *testing.T, summaries []CellSummary) (ties, gaps, sharedBold int) {
	t.Helper()
	for wl, subs := range groupByWorkload(summaries) {
		g := glanceCatalog(wl)
		if h := headlineCatalog(wl); h.metric != g.metric || h.lowerBetter != g.lowerBetter {
			t.Fatalf("%s: the glance metric diverged from the headline, so a Results cell and the "+
				"headline table's bold are no longer about one quantity and this scan proves nothing", wl)
		}
		md := MetricDef{Metric: g.metric, LowerBetter: g.lowerBetter}
		cols := groupedLibs(presentLibs(subs))
		rows, _ := buildRows(subs)
		for _, r := range rows {
			best := groupBests(r, cols, md.Metric, md.LowerBetter)
			for _, grp := range comparisonGroups {
				members := groupMembers(grp, cols)
				for _, base := range members {
					c := projectGlanceCell(r, cols, grp, md, base)
					rival, _, _, ok := glanceRival(r, cols, members, base, md.Metric, md.LowerBetter)
					if !ok || !c.Present || c.Core == "" {
						continue // no rival, or no verdict at all: nothing to cross-check
					}
					tie := strings.Contains(c.Core, "~tie")
					shared := best[base] && best[rival]
					if tie {
						ties++
					} else {
						gaps++
					}
					if tie != shared {
						t.Errorf("%s / %s / baseline %s: Results says %q (tie=%v) while the bold set is %v "+
							"(shared=%v)", wl, rowLabel(r.cell, nil), base, c.Core, tie, best, shared)
					}
					for _, m := range members {
						if m == base || !best[base] || !best[m] {
							continue
						}
						sharedBold++
						if !tie {
							t.Errorf("%s / %s / baseline %s: Results states the gap %q against %s while the "+
								"table bolds %s beside the baseline, so the two sections disagree about a pair "+
								"the summary never names", wl, rowLabel(r.cell, nil), base, c.Core, rival, m)
						}
					}
				}
			}
		}
	}
	return ties, gaps, sharedBold
}

// boldSharedSummaries carries the two rows the scan's second arm needs: one where a filtered
// rep widens a rival's interval back over the baseline's, so the table bolds two libraries
// while a third has the better median of the others, and one where the baseline leads with
// nobody sharing its bold. Without the first the arm has nothing to be true about; without the
// second the scan sees no gap at all.
func boldSharedSummaries() []CellSummary {
	const p99 = "p99_ns"
	mk := func(lib string, conns int, su stat.Summary) CellSummary {
		return CellSummary{
			Cell:    result.Cell{Workload: "latency", Lib: lib, Conns: conns},
			Status:  "ok",
			Reps:    5,
			Metrics: map[string]stat.Summary{p99: su},
		}
	}
	ci := func(med, lo, hi float64) stat.Summary {
		return stat.Summary{N: 5, Median: med, CILo: lo, CIHi: hi, CIKind: stat.CIKindOrderStat}
	}
	widened := stat.Summary{
		N: 2, Dropped: 1, Filtered: true, Median: 677100, CILo: 660000, CIHi: 694200,
		RawMin: 195700, RawMax: 697900, CIKind: stat.CIKindOrderStat, Noisy: true,
	}
	return []CellSummary{
		mk("maws-conn", 100, ci(203600, 194900, 216400)),
		mk("gws", 100, ci(543600, 488700, 597000)),
		mk("coder", 100, widened),
		mk("maws-conn", 200, ci(200000, 195000, 205000)),
		mk("gws", 200, ci(400000, 390000, 410000)),
		mk("coder", 200, ci(600000, 590000, 610000)),
	}
}

// TestResultsRivalIsTheMemberTheBoldRanksFirst drives a shape a real run reaches: latency p99
// where one filtered rep widens coder's interval back over the baseline's, so the table bolds
// coder beside maws-conn while gws - the better median of the two others - is separated from
// both. Naming gws states "+167%" under a table that concedes a tie, and a coder maintainer
// reading the same row two sections apart finds the report arguing with itself.
func TestResultsRivalIsTheMemberTheBoldRanksFirst(t *testing.T) {
	const p99 = "p99_ns" // lower is better
	cols := []string{"maws-conn", "gws", "coder"}
	gpc := gpcLoop()
	// coder: one rep filtered, so trustInterval widens back to the pre-filter range
	coder := CellSummary{Status: "ok", Reps: 3, Metrics: map[string]stat.Summary{p99: {
		N: 2, Dropped: 1, Filtered: true, Median: 677100, CILo: 660000, CIHi: 694200,
		RawMin: 195700, RawMax: 697900, CIKind: stat.CIKindOrderStat, Noisy: true,
	}}}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(p99, 203600, 194900, 216400, true),
		"gws":        okCellCI(p99, 543600, 488700, 597000, false),
		"coder":      coder,
	}}
	// The fixture is the shape that separates the two rankings: gws has the better median of
	// the two others, coder is the one the intervals cannot separate from the baseline
	if lo, hi, _ := rankBounds(r.byLib["coder"], p99, true); lo > 216400 || hi < 194900 {
		t.Fatalf("fixture invariant broken: coder's widened interval [%v,%v] must overlap the baseline's", lo, hi)
	}
	if lo, _, _ := rankBounds(r.byLib["gws"], p99, true); lo <= 216400 {
		t.Fatalf("fixture invariant broken: gws must be separated from the baseline, got lo=%v", lo)
	}
	best := groupBests(r, cols, p99, true)
	if !best["maws-conn"] || !best["coder"] || best["gws"] {
		t.Fatalf("fixture invariant broken: bold set = %v, want the baseline sharing it with coder only", best)
	}

	got := renderGlanceCell(r, cols, gpc, p99, true, "maws-conn")
	if want := "maws-conn ~tie⚠ (coder)"; got != want {
		t.Errorf("Results cell = %q, want %q - the member the bold ranks level with the baseline", got, want)
	}
	if strings.Contains(got, "gws") || strings.Contains(got, "%") {
		t.Errorf("Results cell = %q, but the table bolds coder beside the baseline: no percent, and not "+
			"against the better median the same table leaves unbolded", got)
	}
}
