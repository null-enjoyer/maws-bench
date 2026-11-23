package report

import (
	"reflect"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// TestCatalogHeadlinePerWorkload pins each workload's headline metric, direction, and unit
func TestCatalogHeadlinePerWorkload(t *testing.T) {
	cases := []struct {
		wl          string
		metric      string
		lowerBetter bool
		unit        string
	}{
		// echo's headline unit is the short chart-axis unit ("MB/s"), not the human label ("throughput MB/s")
		{"echo", "mb_per_sec", false, "MB/s"},
		{"broadcast", "p99_ns", true, "delivery p99"},
		{"latency", "p99_ns", true, "client-observed application RTT p99 (actual-send→receive)"},
		{"churn", "msgs_per_sec", false, "cycles/s"},
		// idle headlines on its own memory metric (no ratio special case)
		{"idle", "bytes_per_conn", true, "B/conn"},
		// unknown workload -> the default arm
		{"mystery", "mb_per_sec", false, "MB/s"},
	}
	for _, tc := range cases {
		h := headlineCatalog(tc.wl)
		if h.metric != tc.metric || h.lowerBetter != tc.lowerBetter || h.unit != tc.unit {
			t.Errorf("headlineCatalog(%q) = (%q,%v,%q), want (%q,%v,%q)",
				tc.wl, h.metric, h.lowerBetter, h.unit, tc.metric, tc.lowerBetter, tc.unit)
		}
	}
}

// TestCatalogSupportingPerWorkload pins the supporting-metric lists (metric key + label + direction) per workload
func TestCatalogSupportingPerWorkload(t *testing.T) {
	want := map[string][]metricPres{
		"echo": {
			{"mean_ns", "round-trip (mean)", true},
			{"allocs_per_op", "server allocs/op", true},
			{"b_per_op", "server B/op", true},
		},
		"broadcast": {
			{"msgs_per_sec", "in-window deliveries/s", false},
			{"p50_ns", "delivery p50", true},
			{"p999_ns", "delivery p999", true},
			{"allocs_per_op", "allocs/delivery", true},
			{"b_per_op", "B/delivery", true},
		},
		"latency": {
			{"p50_ns", "client-observed application RTT p50", true},
			{"p999_ns", "client-observed application RTT p999", true},
			{"e2e_p99_ns", "end-to-end p99 (intended→recv, incl. send-grid lag)", true},
			{"send_lag_p99_ns", "send-grid lag p99 (generator health)", true},
		},
		"churn": {
			{"p50_ns", "cycle p50", true},
			{"p99_ns", "cycle p99", true},
			{"allocs_per_op", "allocs/op", true},
		},
		"idle": {
			{"goroutines_per_conn", "goroutines/conn", true},
			{"heap_inuse_per_conn", "heap/conn", true},
		},
		"mystery": nil,
	}
	for wl, exp := range want {
		got := supportingMetrics(wl)
		if !reflect.DeepEqual(got, exp) {
			t.Errorf("supportingMetrics(%q) = %+v, want %+v", wl, got, exp)
		}
	}
}

// TestCatalogIdleRanksOnMemory pins idle's presentation metric: bytes/conn, lower is
// better, in both the headline and the at-a-glance row - never a throughput fallback
func TestCatalogIdleRanksOnMemory(t *testing.T) {
	for name, mp := range map[string]metricPresentation{
		"headline": headlineCatalog("idle").metricPresentation,
		"glance":   glanceCatalog("idle"),
	} {
		if mp.metric != "bytes_per_conn" {
			t.Errorf("idle %s metric = %q, want bytes_per_conn", name, mp.metric)
		}
		if !mp.lowerBetter {
			t.Errorf("idle %s metric must be lower-better", name)
		}
	}
}

// TestCatalogGlanceMirrorsHeadline confirms every workload's at-a-glance metric equals
// its headline metric+direction: the Results row and the section below it rank the same
// number, so a reader is never quietly shown two different verdicts
func TestCatalogGlanceMirrorsHeadline(t *testing.T) {
	for _, wl := range []string{"echo", "broadcast", "latency", "idle", "churn", "mystery"} {
		h := headlineCatalog(wl)
		hm, hLower := h.metric, h.lowerBetter
		g := glanceCatalog(wl)
		gm, gLower := g.metric, g.lowerBetter
		if gm != hm || gLower != hLower {
			t.Errorf("workload %q: glance (%q,%v) should mirror headline (%q,%v)",
				wl, gm, gLower, hm, hLower)
		}
	}
}

// TestCatalogHeadlineLabelPopulated verifies the projected headline MetricDef carries a
// non-empty Label for every workload
func TestCatalogHeadlineLabelPopulated(t *testing.T) {
	for _, wl := range workloadOrder {
		h := headlineCatalog(wl)
		if h.label == "" {
			t.Errorf("workload %q: headline label is empty", wl)
		}
	}
}

// TestCatalogProjectedHeadlineLabel confirms the projection wires the catalog's distinct
// label into the model's headline MetricDef
func TestCatalogProjectedHeadlineLabel(t *testing.T) {
	summaries := []CellSummary{
		mkSummary("maws-conn", "echo", "ok", map[string]stat.Summary{
			"mb_per_sec": {Median: 100},
		}),
	}
	m := projectDefault(summaries)
	if len(m.Workloads) != 1 {
		t.Fatalf("expected 1 workload, got %d", len(m.Workloads))
	}
	h := m.Workloads[0].Headline
	if h.Metric != "mb_per_sec" {
		t.Fatalf("headline metric = %q, want mb_per_sec", h.Metric)
	}
	if h.Label != "throughput MB/s" {
		t.Errorf("headline Label = %q, want %q (the human name the md caption folds)", h.Label, "throughput MB/s")
	}
	if h.Unit != "MB/s" {
		t.Errorf("headline Unit = %q, want %q (the short chart-axis unit)", h.Unit, "MB/s")
	}
}

// TestCatalogProjectedGlanceMetric confirms idle's projected glance MetricDef carries
// its memory metric and direction
func TestCatalogProjectedGlanceMetric(t *testing.T) {
	summaries := []CellSummary{
		mkSummary("maws-conn", "idle", "ok", map[string]stat.Summary{
			"bytes_per_conn": {Median: 4096},
		}),
	}
	m := projectDefault(summaries)
	var idleGlance *GlanceRow
	for i := range m.Glance {
		if m.Glance[i].Workload == "idle" {
			idleGlance = &m.Glance[i]
			break
		}
	}
	if idleGlance == nil {
		t.Fatal("no idle glance row projected")
	}
	if idleGlance.Metric.Metric != "bytes_per_conn" {
		t.Errorf("idle glance metric = %q, want bytes_per_conn", idleGlance.Metric.Metric)
	}
	if !idleGlance.Metric.LowerBetter {
		t.Error("idle glance MetricDef.LowerBetter must be true")
	}
}

// TestCatalogAggregationListsUnchanged guards the aggregation-side metric lists
// (metricsForWorkload / boundMetricsForWorkload), which deliberately carry more metrics
// than the presentation catalog, against an accidental cross-wiring to the catalog
func TestCatalogAggregationListsUnchanged(t *testing.T) {
	if got := metricsForWorkload("echo", false); !reflect.DeepEqual(got,
		[]string{"mb_per_sec", "msgs_per_sec", "mean_ns", "b_per_op", "allocs_per_op", "ops",
			"server_gcs", "heap_inuse_end", "heap_alloc_end", "heap_goal_end"}) {
		t.Errorf("metricsForWorkload(echo) = %v, changed", got)
	}
	if got := metricsForWorkload("echo", true); !reflect.DeepEqual(got,
		[]string{"mb_per_sec", "msgs_per_sec", "mean_ns", "b_per_op", "allocs_per_op", "ops", "compression_ratio",
			"server_gcs", "heap_inuse_end", "heap_alloc_end", "heap_goal_end"}) {
		t.Errorf("metricsForWorkload(echo, compress) = %v, changed", got)
	}
	if got := metricsForWorkload("idle", false); !reflect.DeepEqual(got,
		[]string{"bytes_per_conn", "heap_inuse_per_conn", "goroutines_per_conn", "idle_conns"}) {
		t.Errorf("metricsForWorkload(idle) = %v, changed", got)
	}
	if got := boundMetricsForWorkload("latency"); !reflect.DeepEqual(got,
		[]string{"e2e_p50_ns", "e2e_p99_ns", "e2e_p999_ns"}) {
		t.Errorf("boundMetricsForWorkload(latency) = %v, changed", got)
	}
	if got := boundMetricsForWorkload("broadcast"); !reflect.DeepEqual(got,
		[]string{"msgs_per_sec"}) {
		t.Errorf("boundMetricsForWorkload(broadcast) = %v, changed", got)
	}
}
