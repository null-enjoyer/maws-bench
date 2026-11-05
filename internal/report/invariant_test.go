package report

import (
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// IsBest, Value, Plot, Modes and Bound must agree with the shared ranking rules.
// A bimodal or below-floor winner can have IsBest without a Plot.

// checkCellInvariants asserts the per-cell cross-field invariants for every projected table cell
func checkCellInvariants(t *testing.T, where string, c Cell) {
	t.Helper()

	// A bimodal cell: has Modes, Value nil, Plot nil, no ratio - yet may be IsBest
	if c.Modes != nil {
		if c.Value != nil {
			t.Errorf("%s: bimodal cell must have nil Value, got %v", where, *c.Value)
		}
		if c.Plot != nil {
			t.Errorf("%s: bimodal cell must have nil Plot", where)
		}
		if len(c.Rel) != 0 {
			t.Errorf("%s: bimodal cell must offer no ratio, got %v", where, c.Rel)
		}
	}

	// A relative string exists only where a rankable Value does: no Value, no ratio
	if c.Value == nil && len(c.Rel) != 0 {
		t.Errorf("%s: cell with no Value must offer no ratio, got %v", where, c.Rel)
	}

	// A cell with Plot != nil must carry a Value equal to the plotted value, and any Plot
	// bound tag must match the cell's Bound
	if c.Plot != nil {
		if c.Value == nil {
			t.Errorf("%s: cell with a Plot must carry a Value", where)
		} else if *c.Value != c.Plot.Value {
			t.Errorf("%s: Plot.Value %v != cell Value %v", where, c.Plot.Value, *c.Value)
		}
		if c.Plot.Bound != c.Bound {
			t.Errorf("%s: Plot.Bound %q != cell Bound %q", where, c.Plot.Bound, c.Bound)
		}
		if c.Plot.CIHi < c.Plot.CILo {
			t.Errorf("%s: Plot CI inverted: lo=%v hi=%v", where, c.Plot.CILo, c.Plot.CIHi)
		}
	}

	// A bound cell (floor/ceiling) is a sound one-sided bound: it carries a Value
	if c.Bound != "" && c.Value == nil && c.Modes == nil {
		t.Errorf("%s: bound cell %q must carry a Value", where, c.Bound)
	}

	// An absent cell carries no ranking data
	if !c.Present {
		if c.Value != nil || c.Plot != nil || c.Modes != nil || c.IsBest || len(c.Rel) != 0 {
			t.Errorf("%s: absent cell must carry no ranking data, got %+v", where, c)
		}
	}
}

// walkModelCells runs checkCellInvariants over every table cell in the model
func walkModelCells(t *testing.T, m Model) {
	t.Helper()
	for _, wv := range m.Workloads {
		for ti, tbl := range wv.Tables {
			for ri, row := range tbl.Rows {
				for lib, c := range row.Cells {
					checkCellInvariants(t, fmtWhere(wv.Key, tbl.Metric.Metric, ti, ri, lib), c)
				}
			}
		}
	}
}

func fmtWhere(wl, metric string, ti, ri int, lib string) string {
	return wl + "/" + metric + "/table" + itoa(ti) + "/row" + itoa(ri) + "/" + lib
}

// TestModelCrossFieldInvariants builds a model spanning every honesty shape (OK
// clean, sound bound, bimodal winner, noisy sole leader, under-load, saturated,
// absent) and asserts the cross-field invariants hold across the whole model
func TestModelCrossFieldInvariants(t *testing.T) {
	const bcast = "msgs_per_sec" // supporting throughput, higher is better
	subs := []CellSummary{
		// OK clean leader
		{
			Cell:    result.Cell{Lib: "maws-engine", Workload: "broadcast"},
			Status:  "ok",
			Reps:    5,
			Metrics: map[string]stat.Summary{bcast: {Median: 100000, CILo: 98000, CIHi: 102000, N: 5}},
		},
		// An overlapping one-sided bound shares winner emphasis and carries a bound-tagged Plot
		{
			Cell:         result.Cell{Lib: "gws", Workload: "broadcast"},
			Status:       "client_bound",
			Reps:         5,
			BoundMetrics: map[string]stat.Summary{bcast: {Median: 99000, CILo: 97000, CIHi: 101000, N: 5}},
		},
		// A bimodal cell
		{
			Cell:   result.Cell{Lib: "nbio", Workload: "broadcast"},
			Status: "ok",
			Reps:   5,
			Metrics: map[string]stat.Summary{bcast: {
				Median: 80000, Bimodal: true, ModeLo: 20000, ModeHi: 140000, ModeLoN: 2, ModeHiN: 3,
			}},
		},
		// A server-saturated cell (goroutine group)
		{Cell: result.Cell{Lib: "maws-conn", Workload: "broadcast"}, Status: "server_saturated"},
		// An under-load client-bound cell with a retained optimistic median
		{
			Cell:             result.Cell{Lib: "gorilla", Workload: "broadcast"},
			Status:           "client_bound",
			UnderLoadMetrics: map[string]stat.Summary{bcast: {Median: 500000}},
		},
		// Idle cells: an ordinary table, normalised like every other
		{
			Cell: result.Cell{Lib: "maws-engine", Workload: "idle"}, Status: "ok", Reps: 5,
			Metrics: map[string]stat.Summary{
				"bytes_per_conn":      {Median: 2000, CILo: 1900, CIHi: 2100, N: 5},
				"goroutines_per_conn": {Median: 0, N: 5},
			},
		},
		{
			Cell: result.Cell{Lib: "maws-conn", Workload: "idle"}, Status: "ok", Reps: 5,
			Metrics: map[string]stat.Summary{
				"bytes_per_conn":      {Median: 1000, CILo: 950, CIHi: 1050, N: 5},
				"goroutines_per_conn": {Median: 2, N: 5},
			},
		},
	}

	m := projectDefault(subs)
	walkModelCells(t, m)

	// Bound winners carry a bound-tagged Plot. Bimodal cells carry Modes without Value or Plot.
	head := m.Workloads[0].Tables[1].Rows[0].Cells
	bound := head["gws"]
	if bound.Bound != "floor" || bound.Plot == nil || bound.Plot.Bound != "floor" {
		t.Errorf("sound-bound cell must carry a floor Plot, got %+v (plot=%+v)", bound, bound.Plot)
	}
	if !bound.IsBest {
		t.Error("a sound-bound cell overlapping the leader must be IsBest (A9)")
	}
	bi := head["nbio"]
	if bi.Modes == nil || bi.Value != nil || bi.Plot != nil {
		t.Errorf("bimodal cell must have Modes, nil Value, nil Plot, got %+v", bi)
	}
}

// TestReviewedFixtureIsAStateTheStatLayerCanProduce verifies that populated fixture
// fields are mutually consistent with Summarize, including fields rendered together
func TestReviewedFixtureIsAStateTheStatLayerCanProduce(t *testing.T) {
	// Every shape the checks below are about has to be in the fixture, or the guard passes
	// on a fixture that simply has none of them
	seen := map[string]int{}
	for _, s := range cmpProofSummaries() {
		for _, ms := range []map[string]stat.Summary{s.Metrics, s.BoundMetrics, s.UnderLoadMetrics} {
			for metric, su := range ms {
				where := s.Cell.Lib + "/" + s.Cell.Workload + " " + metric
				// Summarize: Noisy = CV over the threshold, or bimodal
				if su.Bimodal {
					seen["bimodal"]++
					if !su.Noisy {
						t.Errorf("%s: Bimodal without Noisy, a summary stat.Summarize cannot return", where)
					}
					// gapBimodal splits a sorted sample set, so the median of the whole set
					// lies between the two cluster medians and each cluster has >= 2 samples
					if su.ModeLo > su.Median || su.Median > su.ModeHi {
						t.Errorf("%s: median %v outside its own modes [%v, %v], which no split of one "+
							"sample set produces", where, su.Median, su.ModeLo, su.ModeHi)
					}
					if su.ModeLoN < 2 || su.ModeHiN < 2 {
						t.Errorf("%s: mode counts %d+%d, but a lone sample is an outlier and not a mode",
							where, su.ModeLoN, su.ModeHiN)
					}
				}
				// Summarize sets RawMin/RawMax from the pre-filter samples whenever there
				// are any, and Dropped > 0 means there were. trustInterval widens a filtered
				// cell's decision interval out to them, so leaving them zero widens it down
				// to zero - which is what decides a bold and a chart whisker here
				if su.Dropped > 0 {
					seen["dropped"]++
					if su.RawMax <= 0 {
						t.Errorf("%s: %d reps filtered but no pre-filter extremes, so the widened "+
							"interval this fixture is reviewed on reaches down to 0", where, su.Dropped)
					} else if su.RawMin > su.Median || su.Median > su.RawMax {
						t.Errorf("%s: pre-filter extremes [%v, %v] do not span the kept median %v, and "+
							"the kept samples are a subset of the pre-filter ones", where,
							su.RawMin, su.RawMax, su.Median)
					}
				}
				// medianCI returns an interval around the median it was computed from
				if su.CILo > 0 || su.CIHi > 0 {
					seen["ci"]++
					if su.CILo > su.Median || su.Median > su.CIHi {
						t.Errorf("%s: median %v outside its own CI [%v, %v]", where,
							su.Median, su.CILo, su.CIHi)
					}
				}
			}
		}
	}
	for _, shape := range []string{"bimodal", "dropped", "ci"} {
		if seen[shape] == 0 {
			t.Fatalf("fixture invariant broken: no %s summary left in the reviewed fixture, so this "+
				"guard checks nothing about it", shape)
		}
	}
}
