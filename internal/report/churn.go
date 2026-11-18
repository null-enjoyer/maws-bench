package report

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func churnMethodKey(c result.Cell) string {
	if c.Workload != "churn" {
		return ""
	}
	b, _ := json.Marshal(c.ChurnMethod)
	return methodAxis("churn", string(b))
}

func churnMethodLabel(c result.Cell) string {
	if c.Workload != "churn" {
		return ""
	}
	m := c.ChurnMethod
	if m == nil {
		return "churn timing/client/warmup/window unknown"
	}
	timing, client := m.Timing, m.Client
	if timing == "" {
		timing = "timing unknown"
	}
	if client == "" {
		client = "client unknown"
	}
	duration := func(n *int64) string {
		if n == nil {
			return "unknown"
		}
		return time.Duration(*n).String()
	}
	return fmt.Sprintf("%s v%d, %s, warmup %s/window %s", timing, m.Version, client, duration(m.WarmupNs), duration(m.DurationNs))
}

func churnDisclosure(c result.Cell) string {
	if c.Workload != "churn" {
		return ""
	}
	if !c.ChurnMethod.Complete() {
		return "Churn method: " + churnMethodLabel(c) + ". Historical score/resource boundaries are unknown; only explicitly recorded client and durations are recovered. Not eligible for regression comparison."
	}
	s := "Churn method: " + churnMethodLabel(c) + ". Ops, rate and latency include all successful cycles admitted in the window, including drain; rate divides by configured admission duration. Probe is binary ping (4 bytes), independent of size metadata; source rotation uses 17 loopback IPs. "
	if c.ChurnMethod != nil && c.ChurnMethod.Timing == result.ChurnReadyWorkers {
		return s + "Workers and histograms are ready before release; warmup is quiescent before measurement. Allocation snapshots and acknowledged diagnostic CPU boundaries enclose release through drain; denominators are the same successful-cycle cohort (failed attempts also consume resources). measure_end follows drain; admission_end_ns is the admission deadline. Snapshot/RPC and diagnostic overhead remain included; resource cost is not isolated successful-operation cost."
	}
	return s + "Legacy allocation/CPU snapshot intervals do not enclose the complete admission cohort: startup may precede the first snapshot and drain follows the last. Per-op resources are approximate and not a matched completed-cycle cost. Unknown historical timing settings are not inferred or eligible for regression comparison."
}

func recoverChurnDuration(r *result.Result) {
	if r.Workload != "churn" || r.ChurnMethod != nil {
		return
	}
	m := &result.ChurnMethod{}
	if r.DurationNs > 0 {
		n := r.DurationNs
		m.DurationNs = &n
	}
	r.ChurnMethod = m
}

type archivedChurnPlan struct {
	Cell     result.Cell `json:"cell"`
	Duration string      `json:"duration"`
	Warmup   string      `json:"warmup"`
}

// Recovery uses only explicit data. A missing selector/version is never guessed
// from a filename or today's defaults. Conflicting plan entries stay unknown.
func (h archivedMethods) recoverChurn(c *result.Cell) {
	if c.Workload != "churn" || c.ChurnMethod.Complete() {
		return
	}
	if c.ChurnMethod == nil {
		c.ChurnMethod = &result.ChurnMethod{}
	}
	m := c.ChurnMethod
	if m.Client == "" {
		m.Client = h.LoadClient
	}
	var match *archivedChurnPlan
	for _, plan := range h.Plans {
		h.recover(&plan.Cell, nil)
		a, b := *c, plan.Cell
		a.ChurnMethod, b.ChurnMethod = nil, nil
		if cellKey(a) != cellKey(b) {
			continue
		}
		if m.DurationNs != nil {
			d, err := time.ParseDuration(plan.Duration)
			if err != nil || int64(d) != *m.DurationNs {
				continue
			}
		}
		if match != nil && (match.Duration != plan.Duration || match.Warmup != plan.Warmup) {
			return
		}
		cp := plan
		match = &cp
	}
	if match == nil {
		return
	}
	if m.DurationNs == nil {
		if d, err := time.ParseDuration(match.Duration); err == nil && d > 0 {
			n := int64(d)
			m.DurationNs = &n
		}
	}
	if m.WarmupNs == nil {
		if d, err := time.ParseDuration(match.Warmup); err == nil && d >= 0 {
			n := int64(d)
			m.WarmupNs = &n
		}
	}
}
