package main

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

type runTotals struct {
	Planned         int `json:"planned"`
	Recorded        int `json:"recorded"`
	OK              int `json:"ok"`
	Fail            int `json:"fail"`
	ClientBound     int `json:"client_bound"`
	ServerSaturated int `json:"server_saturated"`
	Skip            int `json:"skip"`
}

type healthGroup struct {
	Lib      string        `json:"lib"`
	Workload string        `json:"workload"`
	Status   result.Status `json:"status"`
	Reasons  []string      `json:"reasons"`
	Count    int           `json:"count"`
}

type runtimeIssue struct {
	Lib      string   `json:"lib"`
	Workload string   `json:"workload"`
	Phase    string   `json:"phase"`
	Reasons  []string `json:"reasons"`
	Count    int      `json:"count"`
}

type churnCycleTotals struct {
	Canceled                            int64 `json:"canceled"`
	Succeeded                           int64 `json:"succeeded"`
	Failed                              int64 `json:"failed"`
	AttemptsLowerBound                  int64 `json:"attempts_lower_bound"`
	ObservedUnfinished                  int64 `json:"observed_unfinished"`
	RepetitionsWithoutAttemptAccounting int   `json:"repetitions_without_attempt_accounting"`
}

type churnHealthGroup struct {
	Lib                         string           `json:"lib"`
	Cycles                      churnCycleTotals `json:"cycles"`
	RepetitionsWithFailedCycles int              `json:"repetitions_with_failed_cycles"`
	Reasons                     []string         `json:"reasons,omitempty"`
}

type runHealth struct {
	Schema         int                `json:"schema"`
	Status         string             `json:"status"`
	Totals         runTotals          `json:"totals"`
	AffectedGroups []healthGroup      `json:"affected_groups,omitempty"`
	RuntimeIssues  []runtimeIssue     `json:"runtime_issues,omitempty"`
	ArtifactErrors []string           `json:"artifact_errors,omitempty"`
	Diagnostics    diagnosticsState   `json:"diagnostics"`
	ChurnCycles    *churnCycleTotals  `json:"churn_cycles,omitempty"`
	ChurnGroups    []churnHealthGroup `json:"churn_groups,omitempty"`
	groups         map[healthGroupKey]*healthGroup
	churnGroups    map[string]*churnHealthGroup
}

type healthGroupKey struct {
	lib, workload string
	status        result.Status
}

type runtimeIssueKey struct {
	lib, workload, phase string
}

func newRunHealth(plans []plan) *runHealth {
	h := &runHealth{Schema: 1, groups: make(map[healthGroupKey]*healthGroup), churnGroups: make(map[string]*churnHealthGroup)}
	for _, p := range plans {
		h.Totals.Planned += p.reps
	}
	return h
}

func (h *runHealth) record(r result.Result) {
	h.Totals.Recorded++
	switch r.Status {
	case result.OK:
		h.Totals.OK++
	case result.Fail:
		h.Totals.Fail++
	case result.ClientBound:
		h.Totals.ClientBound++
	case result.ServerSaturated:
		h.Totals.ServerSaturated++
	case result.Skip:
		h.Totals.Skip++
	default:
		h.ArtifactErrors = append(h.ArtifactErrors, fmt.Sprintf("unrecognized result status %q for %s", r.Status, cellLabel(r.Cell)))
	}
	if r.Workload == "churn" && r.Status != result.Skip {
		h.recordChurn(r)
	}
	if r.Status != result.OK {
		reason := r.Reason
		if reason == "" {
			reason = string(r.Status)
		}
		key := healthGroupKey{lib: r.Lib, workload: r.Workload, status: r.Status}
		group := h.groups[key]
		if group == nil {
			group = &healthGroup{Lib: r.Lib, Workload: r.Workload, Status: r.Status}
			h.groups[key] = group
		}
		group.Count++
		group.Reasons = addReasonSample(group.Reasons, reason)
	}
}

func (h *runHealth) recordChurn(r result.Result) {
	if h.ChurnCycles == nil {
		h.ChurnCycles = &churnCycleTotals{}
	}
	group := h.churnGroups[r.Lib]
	if group == nil {
		group = &churnHealthGroup{Lib: r.Lib}
		h.churnGroups[r.Lib] = group
	}
	finished := r.Ops + r.Fails
	if r.Churn != nil {
		finished += r.Churn.Canceled
	}
	attempts := finished
	if r.Churn != nil {
		attempts = max(r.Churn.Attempts, finished)
	}
	for _, counts := range []*churnCycleTotals{h.ChurnCycles, &group.Cycles} {
		counts.Succeeded += r.Ops
		counts.Failed += r.Fails
		if r.Churn != nil {
			counts.Canceled += r.Churn.Canceled
		}
		counts.AttemptsLowerBound += attempts
		if r.Churn == nil {
			counts.RepetitionsWithoutAttemptAccounting++
		} else {
			counts.ObservedUnfinished += attempts - finished
		}
	}
	if r.Fails > 0 {
		group.RepetitionsWithFailedCycles++
		if r.Reason != "" {
			group.Reasons = addReasonSample(group.Reasons, r.Reason)
		}
		if r.Churn != nil {
			for _, sample := range r.Churn.ErrorSamples {
				group.Reasons = addReasonSample(group.Reasons, sample.Stage+": "+sample.Message)
			}
		}
	}
}

func (h *runHealth) finish(diag *runDiagnostics) {
	h.AffectedGroups = h.AffectedGroups[:0]
	for _, group := range h.groups {
		h.AffectedGroups = append(h.AffectedGroups, *group)
	}
	sort.Slice(h.AffectedGroups, func(i, j int) bool {
		a, b := h.AffectedGroups[i], h.AffectedGroups[j]
		return fmt.Sprintf("%s\x00%s\x00%s", a.Lib, a.Workload, a.Status) < fmt.Sprintf("%s\x00%s\x00%s", b.Lib, b.Workload, b.Status)
	})
	h.ChurnGroups = h.ChurnGroups[:0]
	for _, group := range h.churnGroups {
		if group.Cycles.Failed > 0 || group.Cycles.ObservedUnfinished > 0 || group.Cycles.RepetitionsWithoutAttemptAccounting > 0 {
			h.ChurnGroups = append(h.ChurnGroups, *group)
		}
	}
	sort.Slice(h.ChurnGroups, func(i, j int) bool { return h.ChurnGroups[i].Lib < h.ChurnGroups[j].Lib })
	h.Diagnostics, h.RuntimeIssues = diag.state()
	h.Status = "ok"
	if h.Totals.ClientBound > 0 || h.Totals.ServerSaturated > 0 || h.Totals.Skip > 0 || len(h.ChurnGroups) > 0 || h.Diagnostics.Status == "capped" || h.Diagnostics.Status == "partial" || h.Diagnostics.Status == "unsupported" {
		h.Status = "diagnostic"
	}
	if h.Totals.Recorded != h.Totals.Planned {
		h.Status = "incomplete"
	} else if h.Totals.Fail > 0 || len(h.RuntimeIssues) > 0 || len(h.ArtifactErrors) > 0 || h.Diagnostics.Status == "error" {
		h.Status = "failed"
	}
}

func (h *runHealth) failed() bool {
	return h.Status == "failed" || h.Status == "incomplete"
}

func (h *runHealth) print(w io.Writer) {
	t := h.Totals
	_, _ = fmt.Fprintf(w, "health: %s planned=%d recorded=%d ok=%d fail=%d client_bound=%d server_saturated=%d skip=%d diagnostics=%s",
		h.Status, t.Planned, t.Recorded, t.OK, t.Fail, t.ClientBound, t.ServerSaturated, t.Skip, h.Diagnostics.Status)
	if c := h.ChurnCycles; c != nil {
		_, _ = fmt.Fprintf(w, " churn_cycles_succeeded=%d churn_cycles_failed=%d churn_cycle_attempts_lower_bound=%d", c.Succeeded, c.Failed, c.AttemptsLowerBound)
		if c.Canceled > 0 {
			_, _ = fmt.Fprintf(w, " churn_cycles_canceled=%d", c.Canceled)
		}
		if c.ObservedUnfinished > 0 {
			_, _ = fmt.Fprintf(w, " churn_cycles_unfinished_observed=%d", c.ObservedUnfinished)
		}
		if c.RepetitionsWithoutAttemptAccounting > 0 {
			_, _ = fmt.Fprintf(w, " churn_attempts_unobserved_reps=%d", c.RepetitionsWithoutAttemptAccounting)
		}
	}
	_, _ = fmt.Fprintln(w)
	for i, group := range h.AffectedGroups {
		if i == 8 {
			_, _ = fmt.Fprintf(w, "  %d more affected groups in health.json\n", len(h.AffectedGroups)-i)
			break
		}
		_, _ = fmt.Fprintf(w, "  %s/%s %s x%d: %s\n", group.Lib, group.Workload, group.Status, group.Count, strings.Join(group.Reasons, "; "))
	}
	for i, group := range h.ChurnGroups {
		if i == 4 {
			_, _ = fmt.Fprintf(w, "  %d more churn groups in health.json\n", len(h.ChurnGroups)-i)
			break
		}
		_, _ = fmt.Fprintf(w, "  %s/churn cycles: succeeded=%d failed=%d attempts_lower_bound=%d unfinished_observed=%d attempts_unobserved_reps=%d reps_with_failed_cycles=%d",
			group.Lib, group.Cycles.Succeeded, group.Cycles.Failed, group.Cycles.AttemptsLowerBound, group.Cycles.ObservedUnfinished, group.Cycles.RepetitionsWithoutAttemptAccounting, group.RepetitionsWithFailedCycles)
		if len(group.Reasons) > 0 {
			_, _ = fmt.Fprintf(w, ": %s", strings.Join(group.Reasons, "; "))
		}
		_, _ = fmt.Fprintln(w)
	}
	for i, issue := range h.RuntimeIssues {
		if i == 4 {
			_, _ = fmt.Fprintf(w, "  %d more runtime issue groups in health.json\n", len(h.RuntimeIssues)-i)
			break
		}
		_, _ = fmt.Fprintf(w, "  %s/%s %s x%d: %s\n", issue.Lib, issue.Workload, issue.Phase, issue.Count, strings.Join(issue.Reasons, "; "))
	}
	for _, err := range h.ArtifactErrors {
		_, _ = fmt.Fprintf(w, "  artifact: %s\n", oneLine(err))
	}
	if h.Diagnostics.Error != "" {
		_, _ = fmt.Fprintf(w, "  diagnostics: %s\n", oneLine(h.Diagnostics.Error))
	}
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func addReasonSample(samples []string, reason string) []string {
	reason = boundedText(oneLine(reason), 512)
	for _, sample := range samples {
		if sample == reason {
			return samples
		}
	}
	if len(samples) < 3 {
		return append(samples, reason)
	}
	return samples
}
