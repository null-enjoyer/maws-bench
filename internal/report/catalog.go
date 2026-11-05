package report

// workloadCatalog is the single source of a workload's presentation metric (metric/
// direction/unit/label), read by both the Markdown renderer and the projection. The
// at-a-glance metric is a separate field so it can diverge from the headline, though no
// workload diverges today. Per-metric unit/precision lives in formatMetric, not here;
// the aggregation-side metric lists live in summary.go (metricsForWorkload /
// boundMetricsForWorkload).

// metricPresentation names a metric plus its presentation direction
type metricPresentation struct {
	metric      string
	lowerBetter bool
}

// headlinePresentation is a workload's headline metric plus its display unit and label
type headlinePresentation struct {
	metricPresentation
	unit  string
	label string
}

// workloadPresentation is one workload's full presentation knowledge; notes are the
// section caveats a view prints below the tables
type workloadPresentation struct {
	headline   headlinePresentation
	glance     metricPresentation
	supporting []metricPres
	notes      []string
}

// defaultHeadline is the headline used for a workload absent from the catalog
var defaultHeadline = headlinePresentation{
	metricPresentation: metricPresentation{metric: "mb_per_sec", lowerBetter: false},
	unit:               "MB/s",
	label:              "throughput MB/s",
}

var workloadCatalog = map[string]workloadPresentation{
	"echo": {
		headline: headlinePresentation{
			metricPresentation: metricPresentation{metric: "mb_per_sec", lowerBetter: false},
			// unit is the chart y-axis unit; label is the caption name. Distinct so
			// the axis title is not doubled ("throughput MB/s (throughput MB/s)").
			unit:  "MB/s",
			label: "throughput MB/s",
		},
		glance: metricPresentation{metric: "mb_per_sec", lowerBetter: false},
		supporting: []metricPres{
			{"mean_ns", "round-trip (mean)", true},
			{"allocs_per_op", "server allocs/op", true},
			{"b_per_op", "server B/op", true},
		},
	},
	"broadcast": {
		headline: headlinePresentation{
			metricPresentation: metricPresentation{metric: "p99_ns", lowerBetter: true},
			unit:               "delivery p99",
			label:              "delivery p99 at offered publish rate",
		},
		glance: metricPresentation{metric: "p99_ns", lowerBetter: true},
		supporting: []metricPres{
			{"msgs_per_sec", "in-window deliveries/s", false},
			{"p50_ns", "delivery p50", true},
			{"p999_ns", "delivery p999", true},
			{"allocs_per_op", "allocs/delivery", true},
			{"b_per_op", "B/delivery", true},
		},
		notes: []string{
			"Ranks delivery p99 at the same offered publish rate and subscriber population. In-window deliveries/s describes completed work during the publish window; deliveries completed during drain do not increase it. Complete delivery during drain alone does not establish sustainable throughput.",
		},
	},
	"latency": {
		headline: headlinePresentation{
			metricPresentation: metricPresentation{metric: "p99_ns", lowerBetter: true},
			unit:               "client-observed application RTT p99 (actual-send→receive)",
			label:              "client-observed application RTT p99 (actual-send→receive)",
		},
		glance: metricPresentation{metric: "p99_ns", lowerBetter: true},
		// No throughput row: open-loop at a fixed rate makes MB/s identical for
		// every library. e2e/send-lag expose the client scheduling lag
		supporting: []metricPres{
			{"p50_ns", "client-observed application RTT p50", true},
			{"p999_ns", "client-observed application RTT p999", true},
			{"e2e_p99_ns", "end-to-end p99 (intended→recv, incl. send-grid lag)", true},
			{"send_lag_p99_ns", "send-grid lag p99 (generator health)", true},
		},
	},
	"idle": {
		headline: headlinePresentation{
			metricPresentation: metricPresentation{metric: "bytes_per_conn", lowerBetter: true},
			unit:               "B/conn",
			label:              "bytes/conn",
		},
		glance: metricPresentation{metric: "bytes_per_conn", lowerBetter: true},
		supporting: []metricPres{
			// A label is also the chart title, so it stays a name; the reading hint for
			// an event-loop 0 is a section note below
			{"goroutines_per_conn", "goroutines/conn", true},
			{"heap_inuse_per_conn", "heap/conn", true},
		},
		notes: []string{
			"Caveat: bytes/conn is RSS-derived and THP/GOGC-sensitive. It compares libraries " +
				"measured on one host in one run; no figure here is an absolute SLA.",
			"goroutines/conn is 0 for an event-loop runtime by construction: it is the win " +
				"that model is for, not a measurement that failed.",
		},
	},
	"churn": {
		headline: headlinePresentation{
			metricPresentation: metricPresentation{metric: "msgs_per_sec", lowerBetter: false},
			unit:               "cycles/s",
			label:              "cycles/s",
		},
		glance: metricPresentation{metric: "msgs_per_sec", lowerBetter: false},
		supporting: []metricPres{
			{"p50_ns", "cycle p50", true},
			{"p99_ns", "cycle p99", true},
			{"allocs_per_op", "allocs/op", true},
		},
		notes: []string{
			"Measures completed dial/echo/local close cycles. Cycle percentiles include connect, upgrade, " +
				"probe write, echoed-probe read and local transport close.",
		},
	},
}

// catalogEntry returns a workload's presentation, falling back to the default for an
// unknown workload
func catalogEntry(wl string) workloadPresentation {
	if wp, ok := workloadCatalog[wl]; ok {
		return wp
	}
	return workloadPresentation{
		headline: defaultHeadline,
		glance:   defaultHeadline.metricPresentation,
	}
}

// headlineCatalog returns a workload's headline presentation, default for an unknown workload
func headlineCatalog(wl string) headlinePresentation {
	return catalogEntry(wl).headline
}

// workloadNotes returns a workload's section caveats
func workloadNotes(wl string) []string {
	return catalogEntry(wl).notes
}

// glanceCatalog returns a workload's at-a-glance presentation, default for an unknown workload
func glanceCatalog(wl string) metricPresentation {
	return catalogEntry(wl).glance
}

// glanceLabel names the metric a Results row states, for the caption that enumerates them.
// The at-a-glance metric is allowed to differ from the headline; where they are the same
// metric the headline's label is the name the rest of the report already gives it, and where
// they differ the metric key stands in rather than a label belonging to another metric.
func glanceLabel(wl string) string {
	e := catalogEntry(wl)
	if e.glance.metric == e.headline.metric {
		return e.headline.label
	}
	return e.glance.metric
}
