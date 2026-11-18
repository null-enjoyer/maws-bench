package report

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

// checkAccounting excludes incomplete populations even if a stored status claims success
func checkAccounting(r result.Result) result.Result {
	if r.Status != result.OK && r.Status != result.ClientBound {
		return r
	}
	var reason string
	switch r.Workload {
	case "idle":
		if a := r.Idle; a != nil && (a.Requested <= 0 || a.Established != a.Requested || !a.ReachedLive || a.LiveUnavailable || a.Live != a.Established || a.DialFailures > 0) {
			live := itoa(a.Live)
			if a.LiveUnavailable {
				live = "unobserved"
			}
			reason = fmt.Sprintf("idle population incomplete: requested=%d established=%d live=%s reached=%t dial failures=%d", a.Requested, a.Established, live, a.ReachedLive, a.DialFailures)
		}
	case "broadcast":
		if a := r.Broadcast; a != nil {
			delivered := a.DeliveredInWindow + a.DeliveredDuringDrain
			if a.ExpectedDeliveries <= 0 || delivered != a.ExpectedDeliveries || delivered != r.Ops || a.InvalidDeliveries > 0 || a.IncompleteSubscribers > 0 || a.SubscriberDialFailures > 0 || a.PublisherDialFailures > 0 || a.PublisherWriteErrors > 0 || a.SubscriberReadErrors > 0 {
				reason = fmt.Sprintf("broadcast accounting incomplete: delivered=%d expected=%d ops=%d invalid=%d incomplete subscribers=%d subscriber read errors=%d publisher write errors=%d dial failures subscriber=%d publisher=%d", delivered, a.ExpectedDeliveries, r.Ops, a.InvalidDeliveries, a.IncompleteSubscribers, a.SubscriberReadErrors, a.PublisherWriteErrors, a.SubscriberDialFailures, a.PublisherDialFailures)
			} else if r.Status == result.OK && a.ScheduledPublishes > 0 && a.Published < a.ScheduledPublishes {
				r.Status = result.ClientBound
				r.Reason = fmt.Sprintf("broadcast publisher sent %d of %d scheduled publishes", a.Published, a.ScheduledPublishes)
			} else if r.Status == result.OK && a.ExceedsDrainBudget(r.Conns) {
				r.Status = result.ServerSaturated
				r.Reason = fmt.Sprintf("broadcast backlog exceeds drain budget: deliveries during drain=%d subscribers=%d drain=%s effective publish rate=%d/s", a.DeliveredDuringDrain, r.Conns, time.Duration(a.DrainDurationNs), a.EffectiveRate)
			}
		}
	case "churn":
		if a := r.Churn; a != nil && a.Version > 0 {
			if a.Attempts != r.Ops+r.Fails+a.Canceled || r.Ops != a.CompletedInWindow+a.CompletedDuringDrain || r.Fails != a.DialFailures+a.WriteFailures+a.ReadFailures+a.EchoFailures || a.Canceled != 0 {
				reason = "invalid or canceled churn admission accounting"
			}
		}
	case "latency":
		if a := r.Latency; a != nil {
			if a.DialFailures > 0 || a.ReadFailures > 0 || a.WriteFailures > 0 {
				reason = fmt.Sprintf("latency I/O failures: dial=%d read=%d write=%d", a.DialFailures, a.ReadFailures, a.WriteFailures)
			} else if a.ScheduleVersion > 0 {
				if a.InvalidEchoes > 0 || a.DuplicateEchoes > 0 || a.Received != r.Ops || a.Received > a.Written || a.Written > a.Started || a.Started > a.Planned || a.Missed != a.Planned-a.Started || a.MissingEchoes != a.Written-a.Received {
					reason = "invalid latency schedule/echo accounting"
				} else if !latencyScheduleComplete(r) {
					r.Status = result.ClientBound
					r.Reason = fmt.Sprintf("incomplete latency schedule: planned=%d started=%d written=%d received=%d", a.Planned, a.Started, a.Written, a.Received)
				}
			}
		}

	}
	if reason != "" {
		r.Status = result.Fail
		r.Reason = reason
	}
	return r
}

func summarizeAccounting(runs []result.Result) ([]string, int) {
	if len(runs) == 0 {
		return nil, 0
	}
	var observed []result.Result
	unobserved := 0
	for _, r := range runs {
		if r.Status == result.Skip {
			continue
		}
		var have bool
		switch r.Workload {
		case "idle":
			have = r.Idle != nil
		case "broadcast":
			have = r.Broadcast != nil
		case "churn":
			have = r.Churn != nil
		case "latency":
			have = r.Latency != nil
		default:
			continue
		}
		if have {
			observed = append(observed, r)
		} else {
			unobserved++
		}
	}
	var notes []string
	switch runs[0].Workload {
	case "idle":
		if len(observed) > 0 {
			notes = []string{idleAccountingNote(observed)}
		}
	case "broadcast":
		if len(observed) > 0 {
			notes = []string{broadcastAccountingNote(observed)}
		}
	case "churn":
		notes = churnAccountingNotes(runs)
	case "latency":
		if len(observed) > 0 {
			var dial, read, write int64
			for _, r := range observed {
				dial += r.Latency.DialFailures
				read += r.Latency.ReadFailures
				write += r.Latency.WriteFailures
			}
			notes = []string{fmt.Sprintf("%d observed reps: connection failures dial=%d read=%d write=%d", len(observed), dial, read, write)}
			var planned, started, written, received, missed, missing, invalid, duplicates int64
			var measured int
			for _, r := range observed {
				a := r.Latency
				if a.ScheduleVersion == 0 {
					continue
				}
				measured++
				planned += a.Planned
				started += a.Started
				written += a.Written
				received += a.Received
				missed += a.Missed
				missing += a.MissingEchoes
				invalid += a.InvalidEchoes
				duplicates += a.DuplicateEchoes
			}
			if measured > 0 {
				notes = append(notes, fmt.Sprintf("%d scheduled reps: planned=%d started=%d written=%d received=%d missed writes=%d missing echoes=%d invalid=%d duplicates=%d", measured, planned, started, written, received, missed, missing, invalid, duplicates))
			}

		}
	}
	if runs[0].Workload != "churn" {
		if note := errorSamplesNote(runs); note != "" {
			notes = append(notes, note)
		}
	}
	return notes, unobserved
}

func idleAccountingNote(runs []result.Result) string {
	requested := make([]int, 0, len(runs))
	established := make([]int, 0, len(runs))
	live := make([]int, 0, len(runs))
	var failures int64
	reached := 0
	liveUnavailable := 0
	for _, r := range runs {
		a := r.Idle
		requested = append(requested, a.Requested)
		established = append(established, a.Established)
		if a.LiveUnavailable {
			liveUnavailable++
		} else {
			live = append(live, a.Live)
		}
		failures += a.DialFailures
		if a.ReachedLive {
			reached++
		}
	}
	liveRange := "unobserved"
	if len(live) > 0 {
		liveRange = intRange(live)
	}
	note := fmt.Sprintf("%d observed reps: requested=%s, established=%s, live after hold=%s, live target reached=%d/%d, dial failures=%d",
		len(runs), intRange(requested), intRange(established), liveRange, reached, len(runs), failures)
	if liveUnavailable > 0 {
		note += fmt.Sprintf(", live unobserved in %d reps", liveUnavailable)
	}
	return note
}

func broadcastAccountingNote(runs []result.Result) string {
	rates := make([]int, 0, len(runs))
	var published, expected, inWindow, duringDrain, readErrors, writeErrors, subDial, pubDial, invalid, maxDrain int64
	var scheduled, maxPublishLag int64
	scheduleObserved := 0
	var incomplete int
	stops := map[string]int{}
	for _, r := range runs {
		a := r.Broadcast
		if a.ScheduledPublishes > 0 {
			scheduleObserved++
			scheduled += a.ScheduledPublishes
		}
		maxPublishLag = max(maxPublishLag, a.MaxPublishLagNs)
		rates = append(rates, a.EffectiveRate)
		published += a.Published
		expected += a.ExpectedDeliveries
		inWindow += a.DeliveredInWindow
		duringDrain += a.DeliveredDuringDrain
		readErrors += a.SubscriberReadErrors
		writeErrors += a.PublisherWriteErrors
		subDial += a.SubscriberDialFailures
		pubDial += a.PublisherDialFailures
		invalid += a.InvalidDeliveries
		incomplete += a.IncompleteSubscribers
		maxDrain = max(maxDrain, a.DrainDurationNs)
		stops[a.DrainStop]++
	}
	var stopNotes []string
	for _, stop := range []string{"complete", "quiet", "cap", "publish_error"} {
		if n := stops[stop]; n > 0 {
			stopNotes = append(stopNotes, fmt.Sprintf("%s=%d", stop, n))
		}
	}
	note := fmt.Sprintf("%d observed reps: effective publish rate=%s/s, publishes=%d, deliveries=%d/%d (%d in window, %d during drain), invalid deliveries=%d, incomplete subscriber observations=%d, drain stops %s, longest drain=%s, subscriber read errors=%d, publisher write errors=%d, dial failures subscriber=%d publisher=%d",
		len(runs), intRange(rates), published, inWindow+duringDrain, expected, inWindow, duringDrain, invalid, incomplete, strings.Join(stopNotes, ", "), time.Duration(maxDrain), readErrors, writeErrors, subDial, pubDial)
	if scheduleObserved > 0 {
		note += fmt.Sprintf(", scheduled publishes=%d (%d/%d reps observed)", scheduled, scheduleObserved, len(runs))
	}
	if maxPublishLag > 0 {
		note += fmt.Sprintf(", longest recorded publisher lag=%s", time.Duration(maxPublishLag))
	}
	return note
}

func churnAccountingNotes(runs []result.Result) []string {
	var completed, failures, slow, dial, write, read, echo, unclassified, recordedAttempts, canceled, inWindow, drain int64
	observedSplit := 0
	for _, r := range runs {
		completed += r.Ops
		failures += r.Fails
		slow += r.SlowHandshakes
		if a := r.Churn; a != nil {
			recordedAttempts += max(a.Attempts, r.Ops+r.Fails+a.Canceled)
			canceled += a.Canceled
			if a.Version > 0 {
				observedSplit++
				inWindow += a.CompletedInWindow
				drain += a.CompletedDuringDrain
			}
			dial += a.DialFailures
			write += a.WriteFailures
			read += a.ReadFailures
			echo += a.EchoFailures
		} else {
			recordedAttempts += r.Ops + r.Fails
			unclassified += r.Fails
		}
	}
	attempts := completed + failures + canceled
	if attempts == 0 {
		if recordedAttempts > 0 {
			return []string{fmt.Sprintf("recorded attempts=%d, unfinished cycles=%d, completed cycles=0, workload failures=0", recordedAttempts, recordedAttempts)}
		}
		return nil
	}
	notes := []string{fmt.Sprintf("completed cycles=%d, failures=%d/%d attempts (%.4f%%), failure stages dial=%d write=%d read=%d echo=%d unclassified=%d, successful cycles >=500ms=%d",
		completed, failures, attempts, 100*float64(failures)/float64(attempts), dial, write, read, echo, unclassified, slow)}
	if observedSplit > 0 {
		notes = append(notes, fmt.Sprintf("%d reps with completion boundaries: in window=%d, during drain=%d, canceled=%d", observedSplit, inWindow, drain, canceled))
	}
	if recordedAttempts > attempts {
		notes = append(notes, fmt.Sprintf("recorded attempts=%d, unfinished cycles=%d", recordedAttempts, recordedAttempts-attempts))
	}
	if note := errorSamplesNote(runs); note != "" {
		notes = append(notes, note)
	}
	return notes
}

func errorSamplesNote(runs []result.Result) string {
	stages := []string{"dial", "write", "read", "echo", "subscriber_dial", "publisher_dial", "subscriber_read", "publisher_write"}
	samples := make([][]string, len(stages))
	for _, r := range runs {
		var observed []result.ErrorSample
		switch r.Workload {
		case "idle":
			if r.Idle != nil {
				observed = r.Idle.ErrorSamples
			}
		case "broadcast":
			if r.Broadcast != nil {
				observed = r.Broadcast.ErrorSamples
			}
		case "latency":
			if r.Latency != nil {
				observed = r.Latency.ErrorSamples
			}
		case "churn":
			if r.Churn != nil {
				observed = r.Churn.ErrorSamples
			}
		}
		for _, sample := range observed {
			i := slices.Index(stages, sample.Stage)
			if i < 0 || len(samples[i]) >= 2 {
				continue
			}
			message := strings.ReplaceAll(sample.Message, "`", "'")
			message = strings.Join(strings.Fields(message), " ")
			if len(message) > 256 {
				message = message[:256]
			}
			message = strings.ToValidUTF8(message, "?")
			if !slices.Contains(samples[i], message) {
				samples[i] = append(samples[i], message)
			}
		}
	}
	var notes []string
	for i, stage := range stages {
		for _, message := range samples[i] {
			notes = append(notes, stage+": `"+message+"`")
		}
	}
	if len(notes) == 0 {
		return ""
	}
	return "observed error samples: " + strings.Join(notes, ", ")
}

func intRange(values []int) string {
	lo, hi := values[0], values[0]
	for _, v := range values[1:] {
		lo, hi = min(lo, v), max(hi, v)
	}
	if lo == hi {
		return itoa(lo)
	}
	return fmt.Sprintf("%d-%d", lo, hi)
}

func hasAccountingIssues(runs []result.Result) bool {
	for _, r := range runs {
		if r.Status != result.OK && r.Status != result.Skip || r.Fails > 0 {
			return true
		}
	}
	return errorSamplesNote(runs) != ""
}

func accountingNotes(wl string, summaries []CellSummary) []string {
	_, varying := buildRows(summaries)
	var notes []string
	unobserved := false
	for _, s := range summaries {
		unobserved = unobserved || s.NUnobserved > 0
		if !s.AccountingIssues && s.NFail == 0 && s.NClientBound == 0 && s.NServerSat == 0 {
			continue
		}
		label := libLabel(s.Cell.Lib) + " (" + rowLabel(s.Cell, varying) + "): "
		for _, note := range s.Diagnostics {
			notes = append(notes, label+note)
		}
	}
	if unobserved {
		notes = append(notes, "Some "+wl+" records lack accounting data. Their stored status is retained. Missing observations cannot be reconstructed. See raw.jsonl and summary.json.")
	}
	return notes
}
