package report

import (
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// Table projection separates markup-free Core, Suffix and bimodal Modes.
// Reconstructing these fields must match the Markdown renderer.

// reconstruct rebuilds a projected Cell's rendered text the way a view will, in the
// notation the report defaults to: the multiple against base when the cell carries one,
// the absolute otherwise, bold(core)+Suffix when best, and for a bimodal cell the mode
// pair HiText " \| " LoText plus the bound tag. absolute forces the raw figure
func reconstruct(c Cell, base string, absolute bool) string {
	core := c.Core
	if !absolute {
		if rel, ok := c.Rel[base]; ok {
			core = rel
		}
	}
	if c.Modes != nil {
		core = c.Modes.HiText + " \\| " + c.Modes.LoText + boundText(c.Bound)
	}
	if c.IsBest {
		return "**" + core + "**" + c.Suffix
	}
	return core + c.Suffix
}

// oracleCell renders one library's cell through mdCell in one notation - the artifact
// string that must equal the test's independent reconstruct()
func oracleCell(r rowEntry, cols []string, lib, metric string, best map[string]bool, lowerBetter bool, base string, absolute bool) string {
	tbl := projectTable(MetricDef{Metric: metric, LowerBetter: lowerBetter}, cols, []rowEntry{r}, map[string]bool{})
	c := tbl.Rows[0].Cells[lib]
	c.IsBest = best[lib]
	return mdCell(c, base, absolute)
}

// assertReconstructsOracle asserts every present library's reconstruction equals the
// mdCell fold, in both notations and for both the best-crowned and non-best rendering.
// The default notation is checked first: it is the artifact users read.
func assertReconstructsOracle(t *testing.T, r rowEntry, cols []string, metric string, lowerBetter bool) {
	t.Helper()
	best := groupBests(r, cols, metric, lowerBetter)
	cells := projectRowCells(r, cols, metric, lowerBetter)
	for _, mode := range []struct {
		name     string
		absolute bool
	}{{"relative", false}, {"absolute", true}} {
		t.Run(mode.name, func(t *testing.T) {
			for _, lib := range cols {
				c := cells[lib]
				base := lib // each fixture column is read against its own group's baseline
				want := oracleCell(r, cols, lib, metric, best, lowerBetter, base, mode.absolute)
				if got := reconstruct(c, base, mode.absolute); got != want {
					t.Errorf("lib %q: reconstruction = %q, mdCell fold = %q\n  core=%q rel=%v suffix=%q modes=%+v bound=%q best=%v",
						lib, got, want, c.Core, c.Rel, c.Suffix, c.Modes, c.Bound, c.IsBest)
				}
				// force the best rendering too so the bold boundary is exercised even if the fixture did not crown this lib
				forced := c
				forced.IsBest = true
				wantForced := forcedBold(c, base, mode.absolute)
				if got := reconstruct(forced, base, mode.absolute); got != wantForced {
					t.Errorf("lib %q forced-best: reconstruction = %q, want %q", lib, got, wantForced)
				}
			}
		})
	}
}

// forcedBold returns the oracle string if the cell were crowned best: "**" wraps exactly
// the displayed core (or the mode pair+tag for bimodal), nothing more
func forcedBold(c Cell, base string, absolute bool) string {
	core := c.Core
	if !absolute {
		if rel, ok := c.Rel[base]; ok {
			core = rel
		}
	}
	if c.Modes != nil {
		core = c.Modes.HiText + " \\| " + c.Modes.LoText + boundText(c.Bound)
	}
	return "**" + core + "**" + c.Suffix
}

// okDrop builds an OK cell with dropped MAD outliers (Dropped>0), so the effective-n
// note reads "[k/n reps filtered]"
func okDrop(metric string, med float64, reps, n, dropped int) CellSummary {
	return CellSummary{Status: "ok", Reps: reps, Metrics: map[string]stat.Summary{metric: {
		N: n, Dropped: dropped, Median: med, CILo: med * 0.98, CIHi: med * 1.02,
		CIKind: stat.CIKindOrderStat,
	}}}
}

// TestReconstructNormalAndCI covers a clean OK cell and an order-stat CI cell: Core = value,
// Suffix = ±x% (range), and bootstrap CIs drop the "(range)" label
func TestReconstructNormalAndCI(t *testing.T) {
	const m = "mb_per_sec" // higher is better
	cols := []string{"maws-engine", "gws"}

	// Order-statistic CI (n<=5): the label is "(range)"
	rOrder := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCellCI(m, 1000, 600, 1400, false), // ±40% (range)
		"gws":          okCellCI(m, 900, 880, 920, false),
	}}
	assertReconstructsOracle(t, rOrder, cols, m, false)
	// Spot-check the exact suffix label so a bootstrap/order-stat mixup is caught
	c := projectRowCells(rOrder, cols, m, false)["maws-engine"]
	if !strings.Contains(c.Suffix, "(range)") {
		t.Errorf("order-stat CI suffix must carry (range), got %q", c.Suffix)
	}

	// Bootstrap CI: same half-width, no "(range)"
	boot := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 8, Metrics: map[string]stat.Summary{m: {
			N: 8, Median: 1000, CILo: 600, CIHi: 1400, CIKind: stat.CIKindBootstrap,
		}}},
		"gws": okCellCI(m, 900, 880, 920, false),
	}}
	assertReconstructsOracle(t, boot, cols, m, false)
	cb := projectRowCells(boot, cols, m, false)["maws-engine"]
	if strings.Contains(cb.Suffix, "(range)") {
		t.Errorf("bootstrap CI suffix must NOT carry (range), got %q", cb.Suffix)
	}
}

// TestReconstructDropCounts covers the effective-n annotations: pure drops, mixed
// drops+non-OK, and effective-n with no drops
func TestReconstructDropCounts(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine"}

	// Pure drops: N+Dropped==Reps -> "[2/5 reps filtered]"
	drops := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okDrop(m, 700.2, 5, 3, 2),
	}}
	assertReconstructsOracle(t, drops, cols, m, false)
	if s := projectRowCells(drops, cols, m, false)["maws-engine"].Suffix; !strings.Contains(s, "[2/5 reps filtered]") {
		t.Errorf("pure-drop suffix = %q, want [2/5 reps filtered]", s)
	}

	// Mixed drops + non-OK reps: N+Dropped<total -> "[1 filtered, n=3/5 reps]".
	// total = repsAttempted = Reps(4)+NFail(1) = 5; N=3, Dropped=1 -> N+Dropped=4<5
	mixed := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 4, NFail: 1, Metrics: map[string]stat.Summary{m: {
			N: 3, Dropped: 1, Median: 700, CILo: 690, CIHi: 710, CIKind: stat.CIKindOrderStat,
		}}},
	}}
	assertReconstructsOracle(t, mixed, cols, m, false)
	if s := projectRowCells(mixed, cols, m, false)["maws-engine"].Suffix; !strings.Contains(s, "[1 filtered, n=3/5 reps]") {
		t.Errorf("mixed suffix = %q, want [1 filtered, n=3/5 reps]", s)
	}

	// Effective-n, no drops: N<total, Dropped==0 -> "[n=4/5]"
	effn := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 4, NFail: 1, Metrics: map[string]stat.Summary{m: {
			N: 4, Median: 700, CILo: 690, CIHi: 710, CIKind: stat.CIKindOrderStat,
		}}},
	}}
	assertReconstructsOracle(t, effn, cols, m, false)
	if s := projectRowCells(effn, cols, m, false)["maws-engine"].Suffix; !strings.Contains(s, "[n=4/5]") {
		t.Errorf("eff-n suffix = %q, want [n=4/5]", s)
	}
}

// TestReconstructBelowFloor covers per-op below-floor cells: Core reads ≈0/≈0 B and the
// ±/⚠noisy are suppressed (only the drop note survives)
func TestReconstructBelowFloor(t *testing.T) {
	cols := []string{"maws-engine"}
	// b_per_op below floor: window numerator = median*ops (ops=1) = 10 B, far below the 100_000 B floor -> ≈0 B
	bpo := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			"ops":      {Median: 1},
			"b_per_op": {N: 3, Dropped: 2, Median: 10, CILo: 8, CIHi: 12, CIKind: stat.CIKindOrderStat, Noisy: true},
		}},
	}}
	assertReconstructsOracle(t, bpo, cols, "b_per_op", true)
	c := projectRowCells(bpo, cols, "b_per_op", true)["maws-engine"]
	if c.Core != "≈0 B" {
		t.Errorf("below-floor b_per_op Core = %q, want ≈0 B", c.Core)
	}
	if strings.Contains(c.Suffix, "±") || strings.Contains(c.Suffix, "noisy") {
		t.Errorf("below-floor suffix must suppress ± and ⚠noisy, got %q", c.Suffix)
	}
	if !strings.Contains(c.Suffix, "[2/5 reps filtered]") {
		t.Errorf("below-floor suffix must keep the drop note, got %q", c.Suffix)
	}

	// allocs_per_op below floor -> ≈0, no drops -> empty suffix
	apo := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			"ops":           {Median: 1},
			"allocs_per_op": {N: 5, Median: 5, CILo: 4, CIHi: 6, CIKind: stat.CIKindOrderStat, Noisy: true},
		}},
	}}
	assertReconstructsOracle(t, apo, cols, "allocs_per_op", true)
	if c := projectRowCells(apo, cols, "allocs_per_op", true)["maws-engine"]; c.Core != "≈0" || c.Suffix != "" {
		t.Errorf("below-floor allocs cell = core %q suffix %q, want ≈0 and empty", c.Core, c.Suffix)
	}
}

// TestReconstructBimodalBothModes covers a bimodal cell: both modes floored individually,
// per-mode rep counts in the Suffix, and an n-note when reps fell in neither mode
func TestReconstructBimodalBothModes(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine"}
	bi := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 6, Metrics: map[string]stat.Summary{m: {
			N: 5, Median: 3000, Bimodal: true, ModeHi: 5000, ModeLo: 1000, ModeHiN: 3, ModeLoN: 2,
		}}},
	}}
	assertReconstructsOracle(t, bi, cols, m, false)
	c := projectRowCells(bi, cols, m, false)["maws-engine"]
	if c.Modes == nil {
		t.Fatal("bimodal cell must carry Modes")
	}
	if c.Modes.HiText != "5000.0 MB/s" || c.Modes.LoText != "1000.0 MB/s" {
		t.Errorf("mode texts = %q / %q, want 5000.0 MB/s / 1000.0 MB/s", c.Modes.HiText, c.Modes.LoText)
	}
	// 3+2 = 5 reps in the modes, total = 6 -> n-note present
	if c.Modes.NNote != " [n=5/6]" {
		t.Errorf("bimodal NNote = %q, want ' [n=5/6]'", c.Modes.NNote)
	}
	if !strings.Contains(c.Suffix, "⚠bimodal (3+2 reps)") || !strings.Contains(c.Suffix, "[n=5/6]") {
		t.Errorf("bimodal suffix = %q, want ⚠bimodal (3+2 reps) [n=5/6]", c.Suffix)
	}
	if strings.Contains(c.Modes.HiText, "\\|") || strings.Contains(c.Modes.LoText, "\\|") {
		t.Error("mode texts must be RAW (no \\| escape) - the view applies the separator")
	}
}

// TestReconstructBimodalIndividualFloor covers a bimodal per-op cell where one mode
// is within the control-plane floor: that mode reads ≈0 B, the other its figure
func TestReconstructBimodalIndividualFloor(t *testing.T) {
	cols := []string{"maws-engine"}
	bi := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
			"ops": {Median: 1},
			"b_per_op": {N: 5, Median: 50000, Bimodal: true,
				ModeHi: 200000, ModeLo: 10, ModeHiN: 3, ModeLoN: 2},
		}},
	}}
	assertReconstructsOracle(t, bi, cols, "b_per_op", true)
	c := projectRowCells(bi, cols, "b_per_op", true)["maws-engine"]
	if c.Modes.HiText != "200000 B" || c.Modes.LoText != "≈0 B" {
		t.Errorf("individually-floored modes = %q / %q, want 200000 B / ≈0 B", c.Modes.HiText, c.Modes.LoText)
	}
}

// TestReconstructUnderLoad covers a client-bound cell with only an under-load median:
// Core = median text, Suffix = " (under-load)" + spread
func TestReconstructUnderLoad(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine"}
	ul := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "client_bound", Reps: 5, UnderLoadMetrics: map[string]stat.Summary{m: {
			N: 5, Median: 1234, CILo: 1200, CIHi: 1268, CIKind: stat.CIKindOrderStat,
		}}},
	}}
	assertReconstructsOracle(t, ul, cols, m, false)
	c := projectRowCells(ul, cols, m, false)["maws-engine"]
	if !strings.HasPrefix(c.Suffix, " (under-load)") {
		t.Errorf("under-load suffix must lead with (under-load), got %q", c.Suffix)
	}
	if c.Core != "1234.0 MB/s" {
		t.Errorf("under-load Core = %q, want 1234.0 MB/s", c.Core)
	}
	if !hasFlag(c, "under_load") {
		t.Errorf("under-load cell must carry the under_load flag, got %v", c.Flags)
	}
}

// TestReconstructServerSaturated covers a server-saturated cell: Core = the annotate text with reason, empty Suffix, never bold
func TestReconstructServerSaturated(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine"}
	sat := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": {Status: "server_saturated", Reason: "queue p99 3.2ms"},
	}}
	assertReconstructsOracle(t, sat, cols, m, false)
	c := projectRowCells(sat, cols, m, false)["maws-engine"]
	if c.Core != "▲ server_saturated (queue p99 3.2ms)" || c.Suffix != "" {
		t.Errorf("saturated cell = core %q suffix %q, want the annotate text and empty suffix", c.Core, c.Suffix)
	}
	if !hasFlag(c, "saturated") {
		t.Errorf("saturated cell must carry the saturated flag, got %v", c.Flags)
	}
}

// TestReconstructSkipFail covers skip/fail cells: Core = the annotate text (with reason), empty Suffix
func TestReconstructSkipFail(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine"}
	for _, tc := range []struct {
		status, reason, want string
	}{
		{"skip", "no TLS", "✗ skip (no TLS)"},
		{"skip", "", "✗ skip"},
		{"fail", "panic", "✗ fail (panic)"},
		{"fail", "", "✗ fail"},
	} {
		r := rowEntry{byLib: map[string]CellSummary{
			"maws-engine": {Status: tc.status, Reason: tc.reason},
		}}
		assertReconstructsOracle(t, r, cols, m, false)
		c := projectRowCells(r, cols, m, false)["maws-engine"]
		if c.Core != tc.want || c.Suffix != "" {
			t.Errorf("%s(%q) cell = core %q suffix %q, want core %q empty suffix", tc.status, tc.reason, c.Core, c.Suffix, tc.want)
		}
	}
}

// TestReconstructSoundBoundTag covers a sound one-sided bound cell: Core carries the
// (floor)/(ceiling) tag inside the bold-eligible part
func TestReconstructSoundBoundTag(t *testing.T) {
	const m = "msgs_per_sec" // higher is better -> a bound is a floor
	cols := []string{"maws-engine", "gws"}
	bnd := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": cbCellCI(m, 120000, 118000, 122000, false), // client-bound => floor
		"gws":          okCellCI(m, 90000, 89000, 91000, false),
	}}
	assertReconstructsOracle(t, bnd, cols, m, false)
	c := projectRowCells(bnd, cols, m, false)["maws-engine"]
	if !strings.HasSuffix(c.Core, " (floor)") {
		t.Errorf("bound Core must end with (floor), got %q", c.Core)
	}
	if c.Bound != "floor" {
		t.Errorf("bound cell Bound = %q, want floor", c.Bound)
	}
}

// TestReconstructNotPresent covers an absent library: Core = "-", empty Suffix
func TestReconstructNotPresent(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine", "gws"}
	r := rowEntry{byLib: map[string]CellSummary{
		"maws-engine": okCell(m, 1000),
	}}
	assertReconstructsOracle(t, r, cols, m, false)
	c := projectRowCells(r, cols, m, false)["gws"]
	if c.Present || c.Core != "-" || c.Suffix != "" {
		t.Errorf("absent cell = present %v core %q suffix %q, want -/empty", c.Present, c.Core, c.Suffix)
	}
}

// idleCells projects the idle bytes/conn table's cells for a set of idle summaries,
// returning the first row's per-library cells (the fixtures use one row)
func idleCells(subs []CellSummary) map[string]Cell {
	wv := projectWorkload("idle", subs)
	return wv.Tables[0].Rows[0].Cells
}

// TestReconstructIdleCell covers the idle bytes/conn cell, which is an ordinary table
// cell: Core is the absolute, Rel carries the multiple of each candidate baseline, and
// the Suffix keeps ±/eff-n/⚠noisy in order
func TestReconstructIdleCell(t *testing.T) {
	const m = "bytes_per_conn"
	mk := func(lib string, su stat.Summary) CellSummary {
		return CellSummary{
			Cell: result.Cell{Lib: lib, Workload: "idle", Conns: 10000}, Status: "ok", Reps: 5,
			Metrics: map[string]stat.Summary{m: su},
		}
	}
	// maws-conn drops one rep and is noisy, gorilla shares its concurrency group
	subs := []CellSummary{
		mk("maws-conn", stat.Summary{N: 4, Dropped: 1, Median: 4200, CILo: 4100, CIHi: 4400, CIKind: stat.CIKindOrderStat, Noisy: true}),
		mk("gorilla", okCellCI(m, 1005, 1000, 1010, false).Metrics[m]),
	}

	// Oracle: both rendered idle sections must contain their model reconstruction
	sections := renderIdleSections(subs)
	cells := idleCells(subs)
	for _, lib := range []string{"maws-conn", "gorilla"} {
		c := cells[lib]
		if recon := reconstruct(c, "maws-conn", false); !strings.Contains(sections[0], recon) {
			t.Errorf("lib %q: relative reconstruction %q not found in the rendered idle section", lib, recon)
		}
		if recon := reconstruct(c, "maws-conn", true); !strings.Contains(sections[1], recon) {
			t.Errorf("lib %q: absolute reconstruction %q not found in the rendered idle section", lib, recon)
		}
	}
	// The absolute stays the Core; the ratio is a separate per-baseline string
	ze := cells["maws-conn"]
	if ze.Core != "4200 B" {
		t.Errorf("idle Core = %q, want the absolute 4200 B", ze.Core)
	}
	if ze.Rel["gorilla"] != "x4.18" {
		t.Errorf("idle Rel[gorilla] = %q, want x4.18", ze.Rel["gorilla"])
	}
	if ze.Rel["maws-conn"] != "x1.00" {
		t.Errorf("a cell against itself must read x1.00, got %q", ze.Rel["maws-conn"])
	}
	if ze.Suffix != " ±4% (range) [1/5 reps filtered] ⚠noisy" {
		t.Errorf("idle Suffix = %q, want ' ±4%% (range) [1/5 reps filtered] ⚠noisy'", ze.Suffix)
	}
}

// TestReconstructIdleBimodalCell covers a bimodal idle cell: it shows both absolute
// modes, never a mixture median, and offers no ratio in either direction
func TestReconstructIdleBimodalCell(t *testing.T) {
	const m = "bytes_per_conn"
	subs := []CellSummary{{
		Cell: result.Cell{Lib: "maws-engine", Workload: "idle", Conns: 10000}, Status: "ok", Reps: 5,
		Metrics: map[string]stat.Summary{m: {
			N: 5, Median: 3000, Noisy: true, Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3,
		}},
	}}
	sections := renderIdleSections(subs)

	c := idleCells(subs)["maws-engine"]
	if c.Modes == nil || c.Modes.HiText != "5000 B" || c.Modes.LoText != "1000 B" {
		t.Fatalf("idle bimodal modes = %+v, want absolute 5000 B / 1000 B", c.Modes)
	}
	if c.Rel != nil {
		t.Errorf("a bimodal cell must offer no ratio, got %v", c.Rel)
	}
	for i, absolute := range []bool{false, true} {
		recon := reconstruct(c, "maws-engine", absolute)
		if !strings.Contains(sections[i], recon) {
			t.Errorf("idle bimodal reconstruction %q not in the rendered idle section", recon)
		}
		if strings.Contains(recon, "3000") {
			t.Error("bimodal idle cell must not surface its mixture median (3000)")
		}
	}
}

// TestCoreCarriesNoMarkup verifies that Core contains no emphasis or table escapes
func TestCoreCarriesNoMarkup(t *testing.T) {
	const m = "mb_per_sec"
	cols := []string{"maws-engine", "gws"}
	rows := []rowEntry{
		{byLib: map[string]CellSummary{"maws-engine": okCellCI(m, 1000, 600, 1400, true), "gws": okCellCI(m, 900, 880, 920, false)}},
		{byLib: map[string]CellSummary{"maws-engine": okDrop(m, 700, 5, 3, 2)}},
		{byLib: map[string]CellSummary{"maws-engine": {Status: "ok", Reps: 6, Metrics: map[string]stat.Summary{m: {
			N: 5, Median: 3000, Bimodal: true, ModeHi: 5000, ModeLo: 1000, ModeHiN: 3, ModeLoN: 2}}}}},
		{byLib: map[string]CellSummary{"maws-engine": {Status: "client_bound", Reps: 5, UnderLoadMetrics: map[string]stat.Summary{m: {N: 5, Median: 1234}}}}},
		{byLib: map[string]CellSummary{"maws-engine": {Status: "server_saturated", Reason: "q"}}},
		{byLib: map[string]CellSummary{"maws-engine": {Status: "skip", Reason: "no TLS"}}},
	}
	for i, r := range rows {
		for _, lib := range cols {
			c := projectRowCells(r, cols, m, false)[lib]
			for _, bad := range []string{"**", "<", "\\|"} {
				if strings.Contains(c.Core, bad) {
					t.Errorf("row %d lib %q: Core %q must not carry %q markup", i, lib, c.Core, bad)
				}
			}
			if c.Modes != nil {
				for _, bad := range []string{"**", "<", "\\|"} {
					if strings.Contains(c.Modes.HiText, bad) || strings.Contains(c.Modes.LoText, bad) {
						t.Errorf("row %d lib %q: mode text carries %q markup", i, lib, bad)
					}
				}
			}
		}
	}
}
