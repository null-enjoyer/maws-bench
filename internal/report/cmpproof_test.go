package report

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// cmpProofOptions is the report configuration the cmp-proof fixture renders under: the
// shipped per-group baselines, in the default relative notation
var cmpProofOptions = Options{BaseEpoll: "maws-engine", BaseGPC: "maws-conn", BaseStream: "maws-stream"}

// renderCmpProof folds the full-matrix cmp-proof fixture through Project then RenderMarkdown, the same path Build takes
func renderCmpProof() []byte {
	m := Project(cmpProofSummaries(), Env{}, false, "preset: full\n", cmpProofOptions)
	return RenderMarkdown(m)
}

// TestCmpProofReportMDStable emits report.md from the full-matrix fixture to $CMP_PROOF_OUT
// for a byte-identical cmp proof, and asserts the file is non-empty
func TestCmpProofReportMDStable(t *testing.T) {
	out := os.Getenv("CMP_PROOF_OUT")
	if out == "" {
		out = filepath.Join(t.TempDir(), "report.md")
	}
	b := renderCmpProof()
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(b) == 0 {
		t.Fatal("report.md is empty")
	}
}

// cmpProofSummaries builds a full-matrix summary set exercising every annotation branch
// (CI, drops, effective-n, below-floor, bimodal, under-load, saturated, skip/fail, bounds, idle ratio)
func cmpProofSummaries() []CellSummary {
	mk := func(wl, lib, status string, conns int, m map[string]stat.Summary) CellSummary {
		return CellSummary{
			Cell:    result.Cell{Workload: wl, Lib: lib, Conns: conns},
			Status:  status,
			Reps:    5,
			Metrics: m,
		}
	}
	sum := func(med, lo, hi float64) stat.Summary {
		return stat.Summary{N: 5, Median: med, CILo: lo, CIHi: hi, CIKind: stat.CIKindOrderStat}
	}
	var ss []CellSummary

	// echo: clean, CI, drops, below-floor per-op, bimodal
	ss = append(ss,
		mk("echo", "maws-engine", "ok", 1000, map[string]stat.Summary{
			"mb_per_sec": sum(2292.6, 2200, 2400), "mean_ns": sum(430, 420, 440),
			"ops": {Median: 1_000_000},
			// A filtered cell: the kept order-statistic CI is the kept min-max, and the
			// pre-filter extremes carry the two reps the filter set aside - the state
			// trustInterval widens a drop back to
			"b_per_op": {N: 3, Dropped: 2, Median: 0.01, CILo: 0.009, CIHi: 0.011,
				CIKind: stat.CIKindOrderStat, RawMin: 0.009, RawMax: 0.06},
			"allocs_per_op": sum(3.0, 2.9, 3.1),
		}),
		mk("echo", "gws", "ok", 1000, map[string]stat.Summary{
			"mb_per_sec": {N: 8, Median: 2100, CILo: 1900, CIHi: 2300, CIKind: stat.CIKindBootstrap},
			"ops":        {Median: 1_000_000},
			// Noisy travels with Bimodal: stat.Summarize sets it for every bimodal series, and a
			// fixture that leaves it off renders a golden the pipeline cannot produce
			"b_per_op": {N: 5, Median: 200000, Noisy: true, Bimodal: true, ModeHi: 400000, ModeLo: 0.01, ModeHiN: 3, ModeLoN: 2},
		}),
		mk("echo", "nbio", "ok", 1000, map[string]stat.Summary{
			"mb_per_sec": func() stat.Summary {
				s := sum(1800, 1700, 1900)
				s.N, s.Dropped = 3, 1
				// The dropped rep is where the widened interval reaches: the pre-filter
				// extremes always span the kept ones, which is what makes the widening one
				s.RawMin, s.RawMax = 1400, 1900
				return s
			}(),
		}),
		mk("echo", "maws-conn", "ok", 1000, map[string]stat.Summary{"mb_per_sec": sum(1500, 1400, 1600)}),
		mk("echo", "gorilla", "skip", 1000, nil),
		mk("echo", "coder", "fail", 1000, nil),
	)
	ss[len(ss)-2].Reason = "no TLS"
	ss[len(ss)-1].Reason = "panic"

	// The streaming-API group in the one workload it runs: its baseline trails, so the
	// third Results column carries the deficit shape rather than only the lead one, and
	// the rows it does not run leave that column at "-"
	ss = append(ss,
		mk("echo", "maws-stream", "ok", 1000, map[string]stat.Summary{
			"mb_per_sec": sum(2300, 2250, 2350), "b_per_op": sum(33, 32, 34),
		}),
		mk("echo", "gorilla-stream", "ok", 1000, map[string]stat.Summary{
			"mb_per_sec": sum(2500, 2450, 2550), "b_per_op": sum(57, 56, 58),
		}),
		mk("echo", "coder-stream", "ok", 1000, map[string]stat.Summary{
			"mb_per_sec": sum(1900, 1850, 1950), "b_per_op": sum(41000, 40500, 41500),
		}),
	)

	// echo at a second connection count: a rival whose only figure is a client-bound
	// floor, and that floor already beats the goroutine baseline - the Results cell then
	// has to state a deficit it can only bound
	echoFloor := mk("echo", "gws", "client_bound", 5000, nil)
	echoFloor.BoundMetrics = map[string]stat.Summary{"mb_per_sec": sum(2500, 2400, 2600)}
	ss = append(ss,
		mk("echo", "maws-engine", "ok", 5000, map[string]stat.Summary{"mb_per_sec": sum(2000, 1950, 2050)}),
		mk("echo", "maws-conn", "ok", 5000, map[string]stat.Summary{"mb_per_sec": sum(1500, 1400, 1600)}),
		echoFloor,
	)

	// echo at a third connection count: a client-bound rival that trails the baseline but
	// still out-ranks every measured member. Its floor bounds the baseline's lead from
	// above, so the Results cell has to state that bound rather than the larger, definite
	// gap to a library the run puts third. Its interval sits wholly below the baseline's,
	// so the two are separated as two-sided intervals and overlap as the one-sided ones
	// they are: the Results tie and the table's shared bold have to agree about that.
	echoTrailingFloor := mk("echo", "gws", "client_bound", 10000, nil)
	echoTrailingFloor.BoundMetrics = map[string]stat.Summary{"mb_per_sec": sum(1200, 1188, 1212)}
	ss = append(ss,
		mk("echo", "maws-conn", "ok", 10000, map[string]stat.Summary{"mb_per_sec": sum(1500, 1450, 1550)}),
		mk("echo", "gorilla", "ok", 10000, map[string]stat.Summary{"mb_per_sec": sum(900, 880, 920)}),
		echoTrailingFloor,
	)

	// broadcast: bimodal + noisy, a client-bound sound floor. Two connection counts, and
	// the event-loop baseline anchors only one of them - the table is then half multiples
	// and half absolutes, which its caption has to disclose per row.
	bcSat := mk("broadcast", "gws", "server_saturated", 5000, nil)
	bcSat.Reason = "queue p99 4.1ms"
	cb := mk("broadcast", "maws-engine", "client_bound", 5000, nil)
	cb.BoundMetrics = map[string]stat.Summary{"msgs_per_sec": sum(120000, 118000, 122000)}
	ss = append(ss,
		mk("broadcast", "maws-engine", "ok", 1000, map[string]stat.Summary{"msgs_per_sec": sum(150000, 148000, 152000)}),
		mk("broadcast", "nbio", "ok", 1000, map[string]stat.Summary{"msgs_per_sec": sum(100000, 98000, 102000)}),
		cb, bcSat,
	)

	// latency: lower-better ceiling bound + under-load
	cbCeil := mk("latency", "gorilla", "client_bound", 2000, nil)
	cbCeil.BoundMetrics = map[string]stat.Summary{"p99_ns": sum(50000, 49000, 51000)}
	ul := mk("latency", "coder", "client_bound", 2000, nil)
	ul.UnderLoadMetrics = map[string]stat.Summary{"p99_ns": sum(30000, 29000, 31000)}
	ss = append(ss,
		mk("latency", "maws-engine", "ok", 2000, map[string]stat.Summary{"p99_ns": sum(40000, 39000, 41000)}),
		cbCeil, ul,
	)

	// idle: ratio table with drops + bimodal + noisy
	idle := func(lib string, s stat.Summary) CellSummary {
		return mk("idle", lib, "ok", 10000, map[string]stat.Summary{
			"bytes_per_conn": s, "goroutines_per_conn": sum(0, 0, 0),
		})
	}
	ss = append(ss,
		idle("maws-engine", func() stat.Summary {
			s := sum(4200, 4100, 4400)
			s.N, s.Dropped, s.Noisy = 4, 1, true
			s.RawMin, s.RawMax = 4100, 5200
			return s
		}()),
		idle("gorilla", func() stat.Summary {
			return stat.Summary{N: 5, Median: 3000, Noisy: true, Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3}
		}()),
		idle("maws-conn", sum(1005, 1000, 1010)),
	)
	// A second idle row whose baseline measures less than the table can print: the report
	// refuses that figure as a denominator, so the row keeps absolutes and the Results cell
	// states what stands in the way instead of a percent off a "0 B"
	tiny := func(lib string, med float64) CellSummary {
		return mk("idle", lib, "ok", 20000, map[string]stat.Summary{
			"bytes_per_conn": sum(med, med*0.99, med*1.01), "goroutines_per_conn": sum(0, 0, 0),
		})
	}
	ss = append(ss, tiny("maws-conn", 0.4), tiny("gorilla", 100))

	// churn: no cell carries p50_ns/p99_ns (the only candidate is server_saturated), so
	// those vacuous supporting tables stay suppressed - a dropped guard reappears as a golden diff
	churnSat := mk("churn", "nbio", "server_saturated", 20000, nil)
	churnSat.Reason = "queue p99 9.2ms"
	ss = append(ss,
		mk("churn", "maws-engine", "ok", 20000, map[string]stat.Summary{
			"msgs_per_sec": sum(85000, 83000, 87000), "allocs_per_op": sum(600, 590, 610),
		}),
		mk("churn", "gws", "ok", 20000, map[string]stat.Summary{"msgs_per_sec": sum(72000, 70000, 74000)}),
		churnSat,
	)
	return ss
}
