package report

import (
	"reflect"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

func TestGroupedLibOrder(t *testing.T) {
	present := map[string]bool{
		"maws-conn": true, "maws-engine": true, "gorilla": true, "coder": true,
		"gws": true, "nbio": true, "gobwas": true, "maws-stream": true,
		"gorilla-stream": true, "coder-stream": true, ungroupedLib: true,
	}
	got := groupedLibs(present)
	// Group order first, members in group order, then whatever no group holds
	want := []string{
		"maws-engine", "nbio",
		"maws-conn", "gorilla", "coder", "gws", "gobwas",
		"maws-stream", "gorilla-stream", "coder-stream",
		ungroupedLib,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groupedLibs = %v, want %v", got, want)
	}
}

// TestGroupBoldingPerGroup pins that each group's best bolds independently, so a row
// carries one bold per group and a column in none carries no bold however it ranks. No CI
// here, so distinct medians are sole winners
func TestGroupBoldingPerGroup(t *testing.T) {
	const m = "mb_per_sec" // higher is better
	mk := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Metrics: map[string]stat.Summary{m: {Median: v}}}
	}
	cols := []string{"maws-engine", "nbio", "maws-conn", "gorilla", "coder", "gws", "gobwas",
		"maws-stream", "gorilla-stream", "coder-stream", ungroupedLib}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": mk(1000), // best in the event-loop group
		"nbio":         mk(800),
		"maws-conn":   mk(500),
		"gorilla":      mk(700), // best in the goroutine-per-conn group
		"coder":        mk(600),
		"gws":          mk(650),
		"gobwas":       mk(400),
		// The streaming-API group ranks inside itself: its best is not the row's best,
		// and the row's best is not one of its members
		"maws-stream":   mk(900),
		"gorilla-stream": mk(950), // best in the streaming-API group
		"coder-stream":   mk(600),
		ungroupedLib:     mk(2000), // outranks every column and is in no group
	}}

	best := groupBests(r, cols, m, false)
	want := map[string]bool{"maws-engine": true, "gorilla": true, "gorilla-stream": true}
	if !reflect.DeepEqual(best, want) {
		t.Fatalf("group bests = %v, want one per group: %v", best, want)
	}

	for _, lib := range []string{"maws-engine", "gorilla", "gorilla-stream"} {
		c := renderCell(r, cols, lib, m, false)
		if !strings.HasPrefix(c, "**") || !strings.HasSuffix(c, "**") {
			t.Errorf("%s is its group best and must be bold, got %q", lib, c)
		}
	}
	for _, lib := range []string{"gws", "maws-stream", ungroupedLib} {
		if c := renderCell(r, cols, lib, m, false); strings.HasPrefix(c, "**") {
			t.Errorf("%s is no group best and must not be bold, got %q", lib, c)
		}
	}
}

// TestOverlappingCITie pins the CI-overlap tie rule: overlapping CIs both bold, a
// disjoint contender does not share the win
func TestOverlappingCITie(t *testing.T) {
	const m = "mb_per_sec" // higher is better
	cols := []string{"maws-conn", "gorilla", "coder"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(m, 4487, 4400, 4560, false), // leader by median
		"gorilla":    okCellCI(m, 4371, 4300, 4450, false), // CI overlaps the leader's
		"coder":      okCellCI(m, 3940, 3900, 3980, false), // disjoint: loses outright
	}}

	best := groupBests(r, cols, m, false)
	if !best["maws-conn"] || !best["gorilla"] {
		t.Errorf("overlapping-CI contenders must tie (both bold), got %v", best)
	}
	if best["coder"] {
		t.Errorf("disjoint-CI loser must not share the win, got %v", best)
	}
	for _, lib := range []string{"maws-conn", "gorilla"} {
		if c := renderCell(r, cols, lib, m, false); !strings.HasPrefix(c, "**") {
			t.Errorf("tied %s cell should be bold, got %q", lib, c)
		}
	}
	if c := renderCell(r, cols, "coder", m, false); strings.HasPrefix(c, "**") {
		t.Errorf("coder must not be bold, got %q", c)
	}

	// Disjoint leader: sole bold survives
	solo := rowEntry{byLib: map[string]CellSummary{
		"maws-conn": okCellCI(m, 4487, 4450, 4520, false),
		"gorilla":    okCellCI(m, 4000, 3950, 4060, false),
	}}
	best = groupBests(solo, cols, m, false)
	if !best["maws-conn"] || best["gorilla"] || len(best) != 1 {
		t.Errorf("disjoint leader must be the sole bold, got %v", best)
	}
}

// TestNoisyLeaderNeverSoleBold pins that a ⚠noisy leader is never a sole bold
// winner even when its post-filter CI is disjoint from every contender
func TestNoisyLeaderNeverSoleBold(t *testing.T) {
	const m = "msgs_per_sec" // higher is better
	cols := []string{"maws-engine", "nbio"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 100000, 98000, 102000, true), // noisy leader, disjoint CI
		"nbio":         okCellCI(m, 50000, 49000, 51000, false),
	}}
	best := groupBests(r, cols, m, false)
	if len(best) != 0 {
		t.Errorf("noisy leader with no tie must yield no bold at all, got %v", best)
	}

	// A noisy leader in a CI-overlap tie may still share the bold: the prohibition
	// is on sole wins, and the tie annotation carries the doubt
	tie := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 100000, 95000, 105000, true),
		"nbio":         okCellCI(m, 96000, 94000, 99000, false),
	}}
	best = groupBests(tie, cols, m, false)
	if !best["maws-engine"] || !best["nbio"] {
		t.Errorf("noisy leader overlapping a contender ties (both bold), got %v", best)
	}
}

// TestBimodalLeaderWidenedInterval pins that a bimodal cell with a tight disjoint
// post-filter CI is never a sole bold winner: its trust interval spans both modes,
// so it ties any contender inside that span and is unbolded against one outside
func TestBimodalLeaderWidenedInterval(t *testing.T) {
	const m = "msgs_per_sec" // higher is better
	cols := []string{"maws-engine", "gws", "nbio"}
	bimodal := CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
		N: 3, Dropped: 2, Median: 155563, CILo: 154456, CIHi: 156847,
		RawMin: 21409, RawMax: 156847,
		CIKind: stat.CIKindOrderStat, Filtered: true, Noisy: true,
		Bimodal: true, ModeLo: 21514, ModeHi: 155563, ModeLoN: 2, ModeHiN: 3,
	}}}

	// Contender inside the mode span (nbio 78k): indistinguishable from a leader
	// flipping between 21.5k and 155.6k - a tie, both bold
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": bimodal,
		"nbio":         okCellCI(m, 78000, 76000, 80000, false),
	}}
	best := groupBests(r, cols, m, false)
	if !best["maws-engine"] || !best["nbio"] {
		t.Errorf("contender inside the bimodal mode span must tie, got %v", best)
	}

	// Contender below both modes (nbio 15k, disjoint even from ModeLo): the bimodal
	// leader wins the medians but must not be a sole bold winner
	r = rowEntry{byLib: map[string]CellSummary{
		"maws-engine": bimodal,
		"nbio":         okCellCI(m, 15000, 14500, 15500, false),
	}}
	best = groupBests(r, cols, m, false)
	if len(best) != 0 {
		t.Errorf("bimodal leader must never be a sole bold winner, got %v", best)
	}
}

// TestBoundVsOkOverlapTie pins that the tie rule ranks client-bound bounds and OK
// medians together: an overlapping bound shares the bold
func TestBoundVsOkOverlapTie(t *testing.T) {
	const m = "msgs_per_sec" // higher is better (broadcast bound metric)
	cols := []string{"maws-engine", "gws", "nbio"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": cbCellCI(m, 86500, 82000, 90000, false), // bound leader
		"gws":          okCellCI(m, 85000, 83000, 88000, false), // overlaps: tie
		"nbio":         okCellCI(m, 70000, 69000, 71000, false), // disjoint: loses
	}}
	best := groupBests(r, cols, m, false)
	if !best["maws-engine"] || !best["gws"] || best["nbio"] {
		t.Errorf("bound leader overlapping an OK contender must tie, got %v", best)
	}
	// The bound tag rides with the value in either notation: a multiple of a bound is
	// still a bound
	if c := renderCell(r, cols, "maws-engine", m, false); !strings.HasPrefix(c, "**") || !strings.Contains(c, "(floor)") {
		t.Errorf("tied bound cell keeps bold + (floor) in the default view, got %q", c)
	}
	if c := renderCellAbsolute(r, cols, "maws-engine", m, false); !strings.HasPrefix(c, "**") || !strings.Contains(c, "(floor)") {
		t.Errorf("tied bound cell keeps bold + (floor) in absolutes, got %q", c)
	}
}

// TestBoundMetricsAreOneSidedOnly pins that client-bound cells rank only on sound
// pessimistic bounds (latency e2e_*, broadcast msgs_per_sec), never optimistic
func TestBoundMetricsAreOneSidedOnly(t *testing.T) {
	latSum := aggregate([]result.Result{{
		Cell:   result.Cell{Lib: "maws-engine", Workload: "latency", Size: 65536, Conns: 5000, Rate: 5000},
		Status: result.ClientBound,
		P50:    70_000_000, P99: 100_000_000, P999: 102_000_000,
		E2EP50: 90_000_000, E2EP99: 130_000_000, E2EP999: 132_000_000,
	}})[0]
	if latSum.Status != string(result.ClientBound) {
		t.Fatalf("latency cell status = %q, want client_bound", latSum.Status)
	}
	if _, ok := latSum.BoundMetrics["e2e_p99_ns"]; !ok {
		t.Error("latency client-bound cell must retain e2e_p99_ns (intended→recv) as a (pessimistic) bound")
	}
	for _, m := range []string{"p50_ns", "p99_ns", "p999_ns"} {
		if _, ok := latSum.BoundMetrics[m]; ok {
			t.Errorf("latency client-bound cell must not retain application RTT %s (optimistic under load-limit)", m)
		}
	}

	bcSum := aggregate([]result.Result{{
		Cell:       result.Cell{Lib: "maws-engine", Workload: "broadcast", Conns: 1000, Rate: 1000},
		Status:     result.ClientBound,
		MsgsPerSec: 50000, P99: 5_000_000, BytesPerOp: 10, AllocsPerOp: 1,
	}})[0]
	if bcSum.Status != string(result.ClientBound) {
		t.Fatalf("broadcast cell status = %q, want client_bound", bcSum.Status)
	}
	if _, ok := bcSum.BoundMetrics["msgs_per_sec"]; !ok {
		t.Error("broadcast client-bound cell must retain msgs_per_sec (a sound lower bound)")
	}
	for _, m := range []string{"p99_ns", "p50_ns", "p999_ns", "allocs_per_op", "b_per_op"} {
		if _, ok := bcSum.BoundMetrics[m]; ok {
			t.Errorf("broadcast client-bound cell must NOT retain %s as a bound (not one-sided pessimistic)", m)
		}
	}
}

// TestPacingDistinguishesCells pins that cells differing only in pacing stay
// separate rows, with pacing reported as a varying axis
func TestPacingDistinguishesCells(t *testing.T) {
	base := func(pacing string) result.Result {
		return result.Result{
			Cell:   result.Cell{Lib: "maws-engine", Workload: "latency", Payload: "random", Size: 4096, Conns: 1000, Rate: 10000, Pacing: pacing},
			Status: result.OK,
			P99:    1_000_000,
		}
	}
	subs := aggregate([]result.Result{base("spread"), base("batch")})
	if len(subs) != 2 {
		t.Fatalf("aggregate collapsed pacing variants: got %d cells, want 2", len(subs))
	}

	rows, varying := buildRows(subs)
	if len(rows) != 2 {
		t.Fatalf("buildRows collapsed pacing variants: got %d rows, want 2", len(rows))
	}
	if !varying["pacing"] {
		t.Error("pacing should be a varying axis when both spread and batch are present")
	}
}
