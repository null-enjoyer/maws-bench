package report

import (
	"bufio"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"sort"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// CellSummary aggregates all repetitions of one Cell: counts by status and a
// statistical Summary for each metric the workload reports
type CellSummary struct {
	Cell         result.Cell             `json:"cell"`
	Reps         int                     `json:"reps"`
	NSkip        int                     `json:"n_skip"`
	NFail        int                     `json:"n_fail"`
	NClientBound int                     `json:"n_client_bound"`
	NServerSat   int                     `json:"n_server_saturated"`      // never feeds Metrics
	Metrics      map[string]stat.Summary `json:"metrics"`                 // OK repetitions only
	BoundMetrics map[string]stat.Summary `json:"bound_metrics,omitempty"` // lag-pessimistic bounds from client-bound reps when there are no OK ones; rankable
	// UnderLoadMetrics holds client-bound medians that are not sound bounds:
	// optimistic, display-only - rankValue/bestOf must never read them
	UnderLoadMetrics map[string]stat.Summary `json:"under_load_metrics,omitempty"`
	Status           string                  `json:"status"`
	Reason           string                  `json:"reason,omitempty"`
	Asymmetry        []string                `json:"asymmetry,omitempty"`
	NegotiatedExt    string                  `json:"negotiated_ext,omitempty"`
	Diagnostics      []string                `json:"diagnostics,omitempty"`
	NUnobserved      int                     `json:"n_unobserved_accounting,omitempty"`
	AccountingIssues bool                    `json:"accounting_issues,omitempty"`
}

// cellKey identifies a cell uniquely, including the library
func cellKey(c result.Cell) string {
	return fmt.Sprintf("%s|%s|%s|%d|%d|%d|%t|%s|%t|%s",
		c.Lib, c.Workload, c.Payload, c.Size, c.Conns, c.Rate, c.Compress, c.Pacing, c.Pinned, compressionKey(c)) + latencyMethodKey(c) + idleTransportKey(c) + echoAxis(c) + engineAxis(c) + churnMethodKey(c) + placementAxis(c) + keepAliveAxis(c) + broadcastAxis(c)
}

// seedForKey derives a deterministic statistics seed from a cell key, so
// bootstrap CIs are stable for a given cell across report rebuilds
func seedForKey(key string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return int64(h.Sum64())
}

// metricsForWorkload lists a workload's meaningful metrics (+compression_ratio
// under deflate); "ops" feeds the report's per-op-allocation floor check
func metricsForWorkload(workload string, compress bool) []string {
	switch workload {
	case "echo":
		m := []string{"mb_per_sec", "msgs_per_sec", "mean_ns", "b_per_op", "allocs_per_op", "ops"}
		if compress {
			m = append(m, "compression_ratio")
		}
		return append(m, serverHeapMetrics...)
	case "broadcast":
		return append([]string{"msgs_per_sec", "p50_ns", "p99_ns", "p999_ns", "b_per_op", "allocs_per_op", "ops"}, serverHeapMetrics...)
	case "latency":
		// p*_ns is application RTT; e2e_* includes send-grid lag.
		// duration_ns is the configured measurement window.
		return append([]string{
			"p50_ns", "p99_ns", "p999_ns",
			"e2e_p50_ns", "e2e_p99_ns", "e2e_p999_ns",
			"send_lag_p99_ns",
			"duration_ns",
		}, serverHeapMetrics...)
	case "idle":
		return []string{"bytes_per_conn", "heap_inuse_per_conn", "goroutines_per_conn", "idle_conns"}
	case "churn":
		return append([]string{"msgs_per_sec", "p50_ns", "p99_ns", "allocs_per_op", "ops"}, serverHeapMetrics...)
	default:
		return nil
	}
}

// boundMetricsForWorkload lists the subset of metricsForWorkload whose
// client-bound value is a sound lag-pessimistic one-sided bound, rankable by
// the winner logic
func boundMetricsForWorkload(workload string) []string {
	switch workload {
	case "latency":
		return []string{"e2e_p50_ns", "e2e_p99_ns", "e2e_p999_ns"}
	case "broadcast":
		return []string{"msgs_per_sec"}
	default:
		return nil
	}
}

// serverHeapMetrics are optional window measurements: a rep that did not record
// them (older results) is left out of their summaries rather than read as zero
var serverHeapMetrics = []string{"server_gcs", "heap_inuse_end", "heap_alloc_end", "heap_goal_end"}

// recordedValue is metricValue plus whether the rep recorded the metric
func recordedValue(r result.Result, metric string) (float64, bool) {
	switch metric {
	case "server_gcs":
		if r.ServerGCs == nil {
			return 0, false
		}
		return float64(*r.ServerGCs), true
	case "heap_inuse_end":
		return optionalBytes(r.HeapInuseEnd)
	case "heap_alloc_end":
		return optionalBytes(r.HeapAllocEnd)
	case "heap_goal_end":
		return optionalBytes(r.HeapGoalEnd)
	}
	return metricValue(r, metric), true
}

func optionalBytes(v *uint64) (float64, bool) {
	if v == nil {
		return 0, false
	}
	return float64(*v), true
}

// summarizeRecorded summarises metric m over the reps that recorded it; ok is
// false when none did, so the metric is omitted instead of reported as zero
func summarizeRecorded(reps []result.Result, m string, seed int64) (stat.Summary, bool) {
	vals := make([]float64, 0, len(reps))
	for _, r := range reps {
		if v, ok := recordedValue(r, m); ok {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return stat.Summary{}, false
	}
	return stat.Summarize(vals, seed), true
}

func metricValue(r result.Result, metric string) float64 {
	switch metric {
	case "ops":
		return float64(r.Ops)
	case "mb_per_sec":
		return r.MBPerSec
	case "msgs_per_sec":
		return r.MsgsPerSec
	case "mean_ns":
		return float64(r.MeanLat)
	case "p50_ns":
		return float64(r.P50)
	case "p90_ns":
		return float64(r.P90)
	case "p99_ns":
		return float64(r.P99)
	case "p999_ns":
		return float64(r.P999)
	case "max_ns":
		return float64(r.MaxLat)
	case "e2e_p50_ns":
		return float64(r.E2EP50)
	case "e2e_p99_ns":
		return float64(r.E2EP99)
	case "e2e_p999_ns":
		return float64(r.E2EP999)
	case "send_lag_p99_ns":
		return float64(r.SendLagP99)
	case "duration_ns":
		return float64(r.DurationNs)
	case "b_per_op":
		return r.BytesPerOp
	case "allocs_per_op":
		return r.AllocsPerOp
	case "compression_ratio":
		return r.CompressionRatio
	case "bytes_per_conn":
		return r.BytesPerConn
	case "heap_inuse_per_conn":
		return r.HeapInusePerConn
	case "goroutines_per_conn":
		return r.GoroutinesPerConn
	case "idle_conns":
		return float64(r.IdleConns)
	default:
		return 0
	}
}

// readRaw parses raw.jsonl, one Result per non-blank line, tolerating non-JSON
// lines and using a large scanner buffer for big records
func readRaw(path string) ([]result.Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var out []result.Result
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	ln := 0
	for sc.Scan() {
		ln++
		line := strings.TrimSpace(sc.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var r result.Result
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, fmt.Errorf("raw.jsonl line %d: %w", ln, err)
		}
		out = append(out, r)
	}
	return out, sc.Err()
}

// aggregate groups results by cell, summarises the OK repetitions' metrics, and
// returns the sorted per-cell summaries
func aggregate(results []result.Result) []CellSummary {
	// group accumulates the repetitions of a single cell while scanning results
	type group struct {
		cell      result.Cell
		ok        []result.Result // OK reps, whose metrics get summarised
		cb        []result.Result // client-bound reps, a ranking fallback only
		nSkip     int
		nFail     int
		nCB       int
		nSS       int // server-saturated: counted only, never summarised (queue-depth artifact)
		reason    string
		asymmetry []string
		negExt    string
		asymSeen  map[string]bool
		runs      []result.Result
	}
	groups := map[string]*group{}
	var order []string

	for _, r := range results {
		recoverChurnDuration(&r)
		r = checkAccounting(r)
		k := cellKey(r.Cell)
		g, ok := groups[k]
		if !ok {
			g = &group{cell: r.Cell, asymSeen: map[string]bool{}}
			groups[k] = g
			order = append(order, k)
		}
		g.runs = append(g.runs, r)
		switch r.Status {
		case result.OK:
			g.ok = append(g.ok, r)
		case result.Skip:
			g.nSkip++
		case result.Fail:
			g.nFail++
		case result.ClientBound:
			g.nCB++
			g.cb = append(g.cb, r)
		case result.ServerSaturated:
			// Saturated percentiles measure queue depth: count only
			g.nSS++
		default:
			g.nFail++
		}
		if g.reason == "" && r.Reason != "" {
			g.reason = r.Reason
		}
		if g.negExt == "" && r.NegotiatedExt != "" {
			g.negExt = r.NegotiatedExt
		}
		for _, a := range r.Asymmetry {
			if !g.asymSeen[a] {
				g.asymSeen[a] = true
				g.asymmetry = append(g.asymmetry, a)
			}
		}
	}

	out := make([]CellSummary, 0, len(groups))
	for _, k := range order {
		g := groups[k]
		cs := CellSummary{
			Cell:          g.cell,
			Reps:          len(g.ok),
			NSkip:         g.nSkip,
			NFail:         g.nFail,
			NClientBound:  g.nCB,
			NServerSat:    g.nSS,
			Metrics:       map[string]stat.Summary{},
			Reason:        g.reason,
			Asymmetry:     g.asymmetry,
			NegotiatedExt: g.negExt,
			Status:        rollupStatus(len(g.ok), g.nFail, g.nCB, g.nSS, g.nSkip),
		}
		cs.Diagnostics, cs.NUnobserved = summarizeAccounting(g.runs)
		cs.AccountingIssues = hasAccountingIssues(g.runs)
		if len(g.ok) > 0 {
			seed := seedForKey(k)
			for _, m := range metricsForWorkload(g.cell.Workload, g.cell.Compress) {
				if su, ok := summarizeRecorded(g.ok, m, seed); ok {
					cs.Metrics[m] = su
				}
			}
		} else if cs.Status == string(result.ClientBound) && len(g.cb) > 0 {
			// No OK reps: keep client-bound metrics as one-sided bounds, but only from
			// reps without echo loss (a lossy tail is optimistic)
			seed := seedForKey(k)
			var cbSound []result.Result
			for _, r := range g.cb {
				if r.EchoLossFrac <= result.MaxEchoLossFraction && latencyScheduleComplete(r) {
					cbSound = append(cbSound, r)
				}
			}
			if len(cbSound) > 0 {
				cs.BoundMetrics = map[string]stat.Summary{}
				for _, m := range boundMetricsForWorkload(g.cell.Workload) {
					vals := make([]float64, len(cbSound))
					for i, r := range cbSound {
						vals[i] = metricValue(r, m)
					}
					cs.BoundMetrics[m] = stat.Summarize(vals, seed)
				}
			}
			// Display-only: summarise remaining (optimistic) metrics for the
			// "(under-load)" tag; allocate lazily so omitempty stays honest
			isBound := map[string]bool{}
			for _, m := range boundMetricsForWorkload(g.cell.Workload) {
				isBound[m] = true
			}
			for _, m := range metricsForWorkload(g.cell.Workload, g.cell.Compress) {
				if isBound[m] {
					continue
				}
				su, ok := summarizeRecorded(g.cb, m, seed)
				if !ok {
					continue
				}
				if cs.UnderLoadMetrics == nil {
					cs.UnderLoadMetrics = map[string]stat.Summary{}
				}
				cs.UnderLoadMetrics[m] = su
			}
		}
		out = append(out, cs)
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Cell, out[j].Cell
		if a.Lib != b.Lib {
			return a.Lib < b.Lib
		}
		if a.Workload != b.Workload {
			return a.Workload < b.Workload
		}
		if a.Payload != b.Payload {
			return a.Payload < b.Payload
		}
		if a.Size != b.Size {
			return a.Size < b.Size
		}
		if a.Conns != b.Conns {
			return a.Conns < b.Conns
		}
		if a.Rate != b.Rate {
			return a.Rate < b.Rate
		}
		if a.Compress != b.Compress {
			return boolLess(a.Compress, b.Compress)
		}
		if a.IdleTCPKeepAlive != b.IdleTCPKeepAlive {
			return a.IdleTCPKeepAlive < b.IdleTCPKeepAlive
		}
		return cellKey(a) < cellKey(b)
	})
	return out
}

// rollupStatus collapses per-rep status counts into one cell status,
// preferring OK, fail, client-bound, server-saturated, skip in that order:
// client-bound outranks server-saturated because it still yields bounds
func rollupStatus(ok, fail, cb, ss, skip int) string {
	switch {
	case ok > 0:
		return string(result.OK)
	case fail > 0:
		return string(result.Fail)
	case cb > 0:
		return string(result.ClientBound)
	case ss > 0:
		return string(result.ServerSaturated)
	case skip > 0:
		return string(result.Skip)
	default:
		return string(result.Skip)
	}
}

// boolLess orders false before true for stable sorting
func boolLess(a, b bool) bool { return !a && b }
