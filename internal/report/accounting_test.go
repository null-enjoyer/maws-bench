package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestBroadcastUndersendCannotSupplyRankedMetrics(t *testing.T) {
	r := result.Result{
		Cell:   result.Cell{Lib: "maws-engine", Workload: "broadcast", Conns: 100, Rate: 2},
		Status: result.OK, Ops: 100, P99: 1000,
		Broadcast: &result.BroadcastAccounting{
			EffectiveRate: 2, ScheduledPublishes: 2, Published: 1,
			ExpectedDeliveries: 100, DeliveredInWindow: 100, DrainStop: "complete",
		},
	}
	s := aggregate([]result.Result{r})[0]
	if s.Status != string(result.ClientBound) || s.NClientBound != 1 {
		t.Fatalf("undersent load retained success: %+v", s)
	}
	if _, _, ok := rankValue(s, "p99_ns"); ok {
		t.Fatal("undersent load entered ranking")
	}
	if !strings.Contains(strings.Join(s.Diagnostics, "\n"), "scheduled publishes=2") {
		t.Fatalf("missing offered-load evidence: %v", s.Diagnostics)
	}
	r.Broadcast.DeliveredInWindow = 99
	if got := checkAccounting(r); got.Status != result.Fail {
		t.Fatalf("undersend hid incomplete delivery: %+v", got)
	}
	r.Broadcast.DeliveredInWindow = 100
	r.Broadcast.ScheduledPublishes = 0
	if got := checkAccounting(r); got.Status != result.OK {
		t.Fatalf("legacy missing schedule treated as undersend: %+v", got)
	}
}

func TestIncompleteAccountingCannotSupplyRankedMetrics(t *testing.T) {
	for _, status := range []result.Status{result.OK, result.ClientBound} {
		for _, workload := range []string{"idle", "broadcast"} {
			t.Run(string(status)+"/"+workload, func(t *testing.T) {
				r := result.Result{
					Cell:   result.Cell{Lib: "maws-engine", Workload: workload, Conns: 100, Size: 1024},
					Status: status, Ops: 99, MsgsPerSec: 999, BytesPerConn: 1,
				}
				metric := "bytes_per_conn"
				if workload == "idle" {
					r.Idle = &result.IdleAccounting{Requested: 100, Established: 100, Live: 99, ReachedLive: true}
				} else {
					metric = "msgs_per_sec"
					r.Broadcast = &result.BroadcastAccounting{
						EffectiveRate: 1, Published: 1, ExpectedDeliveries: 100,
						DeliveredInWindow: 90, DeliveredDuringDrain: 9, DrainStop: "cap",
					}
				}
				s := aggregate([]result.Result{r})[0]
				if s.Status != string(result.Fail) || s.NFail != 1 || s.Reps != 0 {
					t.Fatalf("incomplete rep retained success: %+v", s)
				}
				if len(s.Metrics) != 0 || len(s.BoundMetrics) != 0 || len(s.UnderLoadMetrics) != 0 {
					t.Fatalf("incomplete rep supplied metrics: %+v", s)
				}
				if _, _, ok := rankValue(s, metric); ok {
					t.Fatal("incomplete rep ranked")
				}
				row := rowEntry{cell: r.Cell, byLib: map[string]CellSummary{r.Lib: s}}
				cell := projectCell(row, []string{r.Lib}, r.Lib, metric, workload == "idle", false)
				if cell.Value != nil || cell.Plot != nil || len(cell.Rel) > 0 || cell.IsBest {
					t.Fatalf("incomplete measurement leaked into projection: %+v", cell)
				}
				if len(s.Diagnostics) == 0 {
					t.Fatal("failed rep lost its accounting diagnostics")
				}
			})
		}
	}
}

func TestIdleLiveRangeExcludesUnavailableReps(t *testing.T) {
	cell := result.Cell{Lib: "maws-engine", Workload: "idle", Conns: 2}
	runs := []result.Result{
		{Cell: cell, Status: result.OK, Ops: 2, BytesPerConn: 10, Idle: &result.IdleAccounting{Requested: 2, Established: 2, Live: 2, ReachedLive: true}},
		{Cell: cell, Status: result.OK, Ops: 2, BytesPerConn: 100, Idle: &result.IdleAccounting{Requested: 2, Established: 2, Live: 2, ReachedLive: true, LiveUnavailable: true}},
		{Cell: cell, Status: result.Fail, Idle: &result.IdleAccounting{Requested: 2, Established: 0, LiveUnavailable: true, DialFailures: 2, ErrorSamples: []result.ErrorSample{{Stage: "dial", Message: "connection refused"}}}},
	}
	s := aggregate(runs)[0]
	if s.Reps != 1 || s.NFail != 2 || s.Metrics["bytes_per_conn"].Median != 10 {
		t.Fatalf("unavailable live record entered metrics: %+v", s)
	}
	notes := strings.Join(s.Diagnostics, "\n")
	for _, want := range []string{"live after hold=2,", "live unobserved in 2 reps", "dial failures=2", "dial: `connection refused`"} {
		if !strings.Contains(notes, want) {
			t.Errorf("missing %q in %s", want, notes)
		}
	}
	if strings.Contains(notes, "live after hold=0") {
		t.Fatalf("unobserved live population rendered as zero: %s", notes)
	}
	unknown := checkAccounting(runs[1])
	if unknown.Status != result.Fail || !strings.Contains(unknown.Reason, "live=unobserved") {
		t.Fatalf("matching unknown live record retained success: %+v", unknown)
	}
	onlyUnknown, _ := summarizeAccounting(runs[2:])
	if !strings.Contains(strings.Join(onlyUnknown, "\n"), "live after hold=unobserved") {
		t.Fatalf("all unavailable live reps rendered a number: %v", onlyUnknown)
	}
}

func TestConnectionErrorsRejectRankedLatencyAndBroadcast(t *testing.T) {
	for _, workload := range []string{"latency", "broadcast"} {
		for _, status := range []result.Status{result.OK, result.ClientBound} {
			t.Run(workload+"/"+string(status), func(t *testing.T) {
				r := result.Result{Cell: result.Cell{Lib: "maws-engine", Workload: workload, Conns: 1, Size: 16}, Status: status, Ops: 1, P99: 100, MsgsPerSec: 1}
				if workload == "latency" {
					r.Latency = &result.LatencyAccounting{ReadFailures: 1, ErrorSamples: []result.ErrorSample{{Stage: "read", Message: "unexpected EOF"}}}
				} else {
					r.Broadcast = &result.BroadcastAccounting{EffectiveRate: 1, Published: 1, ExpectedDeliveries: 1, DeliveredInWindow: 1, DrainStop: "complete", SubscriberReadErrors: 1, ErrorSamples: []result.ErrorSample{{Stage: "subscriber_read", Message: "unexpected EOF"}}}
				}
				s := aggregate([]result.Result{r})[0]
				if s.Status != string(result.Fail) || s.Reps != 0 || s.NFail != 1 {
					t.Fatalf("connection failure entered rankings: %+v", s)
				}
				if !strings.Contains(strings.Join(s.Diagnostics, "\n"), "unexpected EOF") {
					t.Fatalf("connection failure reason disappeared: %v", s.Diagnostics)
				}
				m := Project([]CellSummary{s}, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
				md := RenderMarkdown(m)
				html, err := RenderHTML(m)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(md), "unexpected EOF") || !strings.Contains(string(html), "unexpected EOF") {
					t.Fatal("report omitted observed connection error")
				}
			})
		}
	}
}

func TestReportErrorSamplesStayBoundedAcrossReps(t *testing.T) {
	var runs []result.Result
	for i := 0; i < 10; i++ {
		runs = append(runs, result.Result{Cell: result.Cell{Workload: "latency"}, Latency: &result.LatencyAccounting{ErrorSamples: []result.ErrorSample{
			{Stage: "read", Message: strings.Repeat("x", 1000) + "\n`"},
			{Stage: "read", Message: "second\n`example`"},
			{Stage: "read", Message: "third example"},
			{Stage: "unrecognized" + itoa(i), Message: "unbounded stage"},
		}}})
	}
	note := errorSamplesNote(runs)
	if strings.Count(note, "read: `") != 2 || strings.Contains(note, "third example") || strings.Contains(note, "unbounded stage") || strings.Contains(note, "\n") || strings.Contains(note, strings.Repeat("x", 257)) {
		t.Fatalf("report error evidence exceeded bounds: %s", note)
	}
}

func TestChurnCancellationDoesNotBecomeAFailedCycle(t *testing.T) {
	r := result.Result{Cell: result.Cell{Lib: "maws-engine", Workload: "churn"}, Status: result.Fail, Reason: "ctrl start: unavailable", Churn: &result.ChurnAccounting{Attempts: 1}}
	notes, _ := summarizeAccounting([]result.Result{r})
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "recorded attempts=1, unfinished cycles=1") || !strings.Contains(joined, "workload failures=0") {
		t.Fatalf("unfinished attempt was lost or classified as a transport failure: %s", joined)
	}
}

func TestCompleteAccountingKeepsMeasuredAndBoundResults(t *testing.T) {
	idle := result.Result{
		Cell: result.Cell{Lib: "maws-engine", Workload: "idle", Conns: 100}, Status: result.OK,
		Ops: 100, IdleConns: 100, BytesPerConn: 42,
		Idle: &result.IdleAccounting{Requested: 100, Established: 100, Live: 100, ReachedLive: true},
	}
	broadcast := result.Result{
		Cell: result.Cell{Lib: "maws-engine", Workload: "broadcast", Conns: 100}, Status: result.ClientBound,
		Ops: 100, MsgsPerSec: 10,
		Broadcast: &result.BroadcastAccounting{EffectiveRate: 1, Published: 1, ExpectedDeliveries: 100,
			DeliveredInWindow: 90, DeliveredDuringDrain: 10, DrainStop: "complete"},
	}
	for _, tc := range []struct {
		r      result.Result
		metric string
		bound  bool
	}{
		{idle, "bytes_per_conn", false},
		{broadcast, "msgs_per_sec", true},
	} {
		s := aggregate([]result.Result{tc.r})[0]
		if _, bound, ok := rankValue(s, tc.metric); !ok || bound != tc.bound {
			t.Errorf("complete %s rankable=%t bound=%t", tc.r.Workload, ok, bound)
		}
	}
}

func TestMatchingTotalsDoNotHideInvalidPopulation(t *testing.T) {
	for _, status := range []result.Status{result.OK, result.ClientBound} {
		for _, defect := range []string{"invalid delivery", "incomplete subscriber", "idle dial failure"} {
			t.Run(string(status)+"/"+defect, func(t *testing.T) {
				r := result.Result{
					Cell:   result.Cell{Lib: "maws-engine", Workload: "broadcast", Conns: 2},
					Status: status, Ops: 2, MsgsPerSec: 2,
					Broadcast: &result.BroadcastAccounting{
						EffectiveRate: 1, Published: 1, ExpectedDeliveries: 2,
						DeliveredInWindow: 2, DrainStop: "complete",
					},
				}
				metric := "msgs_per_sec"
				wantNote := "invalid deliveries=1"
				switch defect {
				case "invalid delivery":
					r.Broadcast.InvalidDeliveries = 1
				case "incomplete subscriber":
					r.Broadcast.IncompleteSubscribers = 1
					wantNote = "incomplete subscriber observations=1"
				case "idle dial failure":
					r.Workload = "idle"
					r.Broadcast = nil
					r.Idle = &result.IdleAccounting{Requested: 2, Established: 2, Live: 2, ReachedLive: true, DialFailures: 1}
					metric = "bytes_per_conn"
					wantNote = "dial failures=1"
				}
				s := aggregate([]result.Result{r})[0]
				if s.Status != string(result.Fail) || s.NFail != 1 || s.Reps != 0 {
					t.Fatalf("matching totals hid %s: %+v", defect, s)
				}
				if _, _, ok := rankValue(s, metric); ok {
					t.Fatal("invalid population entered ranking")
				}
				if notes := strings.Join(s.Diagnostics, "\n"); !strings.Contains(notes, wantNote) {
					t.Fatalf("failure observation missing: %s", notes)
				}
			})
		}
	}
}

func TestFailedPopulationCountsSurviveAlongsideCleanReps(t *testing.T) {
	cell := result.Cell{Lib: "maws-engine", Workload: "broadcast", Conns: 100}
	runs := []result.Result{
		{Cell: cell, Rep: 0, Status: result.OK, Ops: 90, MsgsPerSec: 90,
			Broadcast: &result.BroadcastAccounting{EffectiveRate: 1, Published: 1, ExpectedDeliveries: 100, DeliveredInWindow: 90, DrainStop: "cap"}},
		{Cell: cell, Rep: 1, Status: result.OK, Ops: 100, MsgsPerSec: 100,
			Broadcast: &result.BroadcastAccounting{EffectiveRate: 1, Published: 1, ExpectedDeliveries: 100, DeliveredInWindow: 100, DrainStop: "complete"}},
	}
	s := aggregate(runs)[0]
	if s.Status != string(result.OK) || s.Reps != 1 || s.NFail != 1 || repsAttempted(s) != 2 {
		t.Fatalf("mixed-rep accounting lost effective n: %+v", s)
	}
	if got := s.Metrics["msgs_per_sec"].Median; got != 100 {
		t.Errorf("failed rep entered clean median: got %v, want 100", got)
	}
	if notes := strings.Join(s.Diagnostics, "\n"); !strings.Contains(notes, "deliveries=190/200") || !strings.Contains(notes, "complete=1, cap=1") {
		t.Errorf("failed rep disappeared from diagnostics: %s", notes)
	}
}

func TestCompleteBroadcastBacklogDoesNotBecomeRankedCapacity(t *testing.T) {
	r := result.Result{
		Cell: result.Cell{Lib: "maws-engine", Workload: "broadcast", Conns: 100}, Status: result.OK, Ops: 200,
		Broadcast: &result.BroadcastAccounting{EffectiveRate: 100, Published: 2, ExpectedDeliveries: 200,
			DeliveredInWindow: 99, DeliveredDuringDrain: 101, DrainStop: "complete"},
	}
	checked := checkAccounting(r)
	if checked.Status != result.ServerSaturated || !strings.Contains(checked.Reason, "drain budget") {
		t.Fatalf("complete backlog was ranked: %+v", checked)
	}
	r.Status = result.ClientBound
	if checked := checkAccounting(r); checked.Status != result.ClientBound {
		t.Fatalf("publisher-limited attribution lost priority: %+v", checked)
	}
	short := *r.Broadcast
	short.DeliveredInWindow, short.DeliveredDuringDrain = 100, 100
	r.Broadcast, r.Status = &short, result.OK
	if checked := checkAccounting(r); checked.Status != result.OK {
		t.Fatalf("one final fan-out was treated as sustained backlog: %+v", checked)
	}
}

func TestLegacyMethodologyFootnotesDoNotInventAccounting(t *testing.T) {
	runs := []result.Result{
		{Cell: result.Cell{Lib: "maws-engine", Workload: "idle", Conns: 100}, Status: result.OK, BytesPerConn: 42,
			Asymmetry: []string{"server dropped 10 of 100 idle connections during the hold"}},
		{Cell: result.Cell{Lib: "maws-engine", Workload: "broadcast", Conns: 100}, Status: result.ClientBound, MsgsPerSec: 10,
			Asymmetry: []string{"delivered 10 of 100 expected (10.0%) - backpressure/slow-consumer drops"}},
	}
	summaries := aggregate(runs)
	for _, s := range summaries {
		if s.Status == string(result.Fail) || s.NUnobserved != 1 || len(s.Asymmetry) != 1 {
			t.Fatalf("legacy record was reinterpreted: %+v", s)
		}
		notes := strings.Join(accountingNotes(s.Cell.Workload, []CellSummary{s}), "\n")
		if !strings.Contains(notes, "stored status is retained") || !strings.Contains(notes, "cannot be reconstructed") {
			t.Errorf("legacy limitations missing: %s", notes)
		}
	}
}

func TestChurnDiagnosticsCountFailuresWithoutChangingEligibility(t *testing.T) {
	cell := result.Cell{Lib: "maws-engine", Workload: "churn", Conns: 100}
	runs := []result.Result{
		{Cell: cell, Rep: 0, Status: result.OK, Ops: 100, Fails: 4, MsgsPerSec: 100,
			Churn: &result.ChurnAccounting{Attempts: 104, DialFailures: 1, WriteFailures: 1, ReadFailures: 1, EchoFailures: 1,
				ErrorSamples: []result.ChurnErrorSample{{Stage: "read", Message: "unexpected EOF"}}}},
		{Cell: cell, Rep: 1, Status: result.OK, Ops: 50, Fails: 2, MsgsPerSec: 50},
	}
	s := aggregate(runs)[0]
	if s.Status != string(result.OK) || s.Reps != 2 || s.NUnobserved != 1 {
		t.Fatalf("failure counts changed eligibility: %+v", s)
	}
	if _, _, ok := rankValue(s, "msgs_per_sec"); !ok {
		t.Fatal("successful-cycle throughput disappeared")
	}
	if _, _, ok := rankValue(s, "fails"); ok {
		t.Fatal("failure count became a ranked metric")
	}
	notes := strings.Join(s.Diagnostics, "\n")
	for _, want := range []string{"completed cycles=150", "failures=6/156 attempts (3.8462%)", "dial=1 write=1 read=1 echo=1 unclassified=2", "read: `unexpected EOF`"} {
		if !strings.Contains(notes, want) {
			t.Errorf("missing %q in %s", want, notes)
		}
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"diagnostics"`) {
		t.Fatalf("summary lost diagnostics: %s", data)
	}
	m := Project([]CellSummary{s}, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	md := string(RenderMarkdown(m))
	if !strings.Contains(md, "failures=6/156") || !strings.Contains(md, "unexpected EOF") {
		t.Fatalf("Markdown lost diagnostic notes: %s", md)
	}
	html, err := RenderHTML(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "failures=6/156") || !strings.Contains(string(html), "unexpected EOF") {
		t.Fatal("HTML lost diagnostic notes")
	}
}

func TestCleanAccountingStaysInJSON(t *testing.T) {
	runs := []result.Result{
		{Cell: result.Cell{Lib: "maws-engine", Workload: "churn", Conns: 1}, Status: result.OK, Ops: 10,
			Churn: &result.ChurnAccounting{Attempts: 10}},
		{Cell: result.Cell{Lib: "maws-engine", Workload: "idle", Conns: 1}, Status: result.OK, Ops: 1,
			Idle: &result.IdleAccounting{Requested: 1, Established: 1, Live: 1, ReachedLive: true}},
		{Cell: result.Cell{Lib: "maws-engine", Workload: "broadcast", Conns: 1}, Status: result.OK, Ops: 1,
			Broadcast: &result.BroadcastAccounting{ExpectedDeliveries: 1, DeliveredInWindow: 1, Published: 1, ScheduledPublishes: 1}},
		{Cell: result.Cell{Lib: "maws-engine", Workload: "latency", Conns: 1}, Status: result.OK, Ops: 1,
			Latency: &result.LatencyAccounting{ScheduleVersion: 1, Planned: 1, Started: 1, Written: 1, Received: 1}},
	}
	summaries := aggregate(runs)
	for _, s := range summaries {
		if len(s.Diagnostics) == 0 || s.Status != string(result.OK) {
			t.Fatalf("missing clean accounting: %+v", s)
		}
	}
	m := Project(summaries, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	html, err := RenderHTML(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, rendered := range []string{string(RenderMarkdown(m)), string(html)} {
		for _, detail := range []string{"observed reps:", "scheduled reps:", "completed cycles="} {
			if strings.Contains(rendered, detail) {
				t.Errorf("clean report contains %q", detail)
			}
		}
	}
	data, err := json.Marshal(summaries)
	if err != nil || !strings.Contains(string(data), "completed cycles=10") {
		t.Fatalf("JSON lost accounting: %s, %v", data, err)
	}
}
