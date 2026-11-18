package workload

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestReadyChurnGatesAndCancellationAccounting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{}, 3)
	var calls atomic.Int64
	workers := prepareChurnWorkers(ctx, 3, "unused", func(ctx context.Context, _, _ string, p []byte, _ time.Time) (churnStage, error) {
		calls.Add(1)
		if string(p) != "ping" {
			t.Error("changed churn probe")
		}
		entered <- struct{}{}
		<-ctx.Done()
		return churnRead, ctx.Err()
	})
	if calls.Load() != 0 {
		t.Fatal("probe ran before first release")
	}
	workers.warmup.startFor(0)
	workers.measuredReady.Wait()
	select {
	case <-entered:
		t.Fatal("probe ran before measurement release")
	default:
	}
	workers.measure.startFor(time.Minute)
	for range 3 {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("worker did not start")
		}
	}
	cancel()
	workers.done.Wait()
	a := workers.counters.accounting()
	if a.Attempts != 3 || a.Canceled != 3 || a.ReadFailures != 0 || a.CompletedInWindow != 0 || a.CompletedDuringDrain != 0 {
		t.Fatalf("cancellation accounting: %+v", a)
	}
}

func TestReadyChurnWarmupIsQuiescentAndUnscored(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}, 1), make(chan struct{})
	workers := prepareChurnWorkers(ctx, 1, "unused", func(context.Context, string, string, []byte, time.Time) (churnStage, error) {
		entered <- struct{}{}
		<-release
		return churnEcho, nil
	})
	workers.warmup.startFor(time.Millisecond)
	<-entered
	ready := make(chan struct{})
	go func() { workers.measuredReady.Wait(); close(ready) }()
	time.Sleep(2 * time.Millisecond)
	select {
	case <-ready:
		t.Fatal("warmup reported quiescent while probe active")
	default:
	}
	close(release)
	<-ready
	if a := workers.counters.accounting(); a.Attempts != 0 || a.CompletedInWindow+a.CompletedDuringDrain != 0 {
		t.Fatalf("scored warmup: %+v", a)
	}
	cancel()
	workers.done.Wait()
}

func TestChurnCompletionBoundaryIsHalfOpen(t *testing.T) {
	end := time.Now()
	var f churnCounters
	f.completed(end.Add(-time.Nanosecond), end)
	f.completed(end, end)
	f.completed(end.Add(time.Nanosecond), end)
	a := f.accounting()
	if a.CompletedInWindow != 1 || a.CompletedDuringDrain != 2 {
		t.Fatalf("boundary: %+v", a)
	}
}

func TestReadyChurnProbeFailureStagesBalance(t *testing.T) {
	for stage := churnDial; stage < churnStageCount; stage++ {
		t.Run(stage.String(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			workers := prepareChurnWorkers(ctx, 1, "unused", func(context.Context, string, string, []byte, time.Time) (churnStage, error) {
				time.Sleep(3 * time.Millisecond)
				return stage, errors.New("probe failed")
			})
			workers.warmup.startFor(0)
			workers.measuredReady.Wait()
			workers.measure.startFor(time.Millisecond)
			workers.done.Wait()
			a := workers.counters.accounting()
			if a.Attempts != 1 || workers.counters.stages[stage].count.Load() != 1 || a.Canceled != 0 || a.CompletedDuringDrain != 0 || a.CompletedInWindow != 0 {
				t.Fatalf("stage %s: %+v", stage, a)
			}
		})
	}
}

func TestReadyChurnResourcesEncloseDrain(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var up maws.Upgrader
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if _, p, err := c.ReadMessage(); err == nil {
			time.Sleep(30 * time.Millisecond)
			_ = c.WriteMessage(maws.Binary, p)
		}
	}))
	defer s.Close()
	ctrl, err := control.Serve("127.0.0.1:0", control.Providers{})
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()
	for _, client := range []string{"gorilla", "maws"} {
		t.Run(client, func(t *testing.T) {
			previous := LoadClient()
			UseLoadClient(client)
			defer UseLoadClient(previous)
			var phases []Phase
			var start, end time.Time
			p := Params{Conns: 1, ChurnTiming: result.ChurnReadyWorkers, Duration: 20 * time.Millisecond,
				ObservePhase: func(phase Phase) error {
					phases = append(phases, phase)
					if phase == PhaseMeasureStart {
						start = time.Now()
					}
					if phase == PhaseMeasureEnd {
						end = time.Now()
					}
					return nil
				},
			}
			res, err := (churnDriver{}).Run("ws"+strings.TrimPrefix(s.URL, "http"), control.Dial(ctrl.Addr()), p)
			if err != nil || res.Status != result.OK {
				t.Fatalf("result %+v: %v", res, err)
			}
			a := res.Churn
			if a.Attempts != 1 || res.Ops != 1 || a.CompletedInWindow != 0 || a.CompletedDuringDrain != 1 || a.ResourceOps != res.Ops || res.P50 < int64(20*time.Millisecond) {
				t.Fatalf("drain cohort: %+v", res)
			}
			if a.ResourceStartAfterNs > a.AdmissionStartNs || start.UnixNano() > a.AdmissionStartNs || a.AdmissionEndNs-a.AdmissionStartNs != int64(p.Duration) || a.ResourceEndBeforeNs < a.JoinedAtNs || end.UnixNano() < a.ResourceEndAfterNs {
				t.Fatalf("intervals: %+v, phases %v/%v", a, start, end)
			}
			if got := strings.Trim(strings.Join(phaseStrings(phases), ","), ","); got != "measure_start,drain,measure_end,teardown" {
				t.Fatal(got)
			}
		})
	}
}

func phaseStrings(phases []Phase) []string {
	out := make([]string, len(phases))
	for i, p := range phases {
		out[i] = string(p)
	}
	return out
}

func TestReadyChurnDiagnosticFailureDoesNotReleaseGate(t *testing.T) {
	ctrl, err := control.Serve("127.0.0.1:0", control.Providers{})
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()
	var requests atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); http.Error(w, "unexpected", 500) }))
	defer s.Close()
	res, err := (churnDriver{}).Run("ws"+strings.TrimPrefix(s.URL, "http"), control.Dial(ctrl.Addr()), Params{
		Conns: 2, Duration: time.Second, ChurnTiming: result.ChurnReadyWorkers,
		ObservePhase: func(p Phase) error {
			if p == PhaseMeasureStart {
				return errors.New("ack EOF")
			}
			return nil
		},
	})
	if err != nil || res.Status != result.Fail || !strings.Contains(res.Reason, "ack EOF") || requests.Load() != 0 || res.Churn.Attempts != 0 {
		t.Fatalf("gate failure: %+v err=%v requests=%d", res, err, requests.Load())
	}
}

func TestChurnMethodRecordsActualDurationsAndSourceCount(t *testing.T) {
	m := ChurnMethod(Params{Warmup: 17 * time.Millisecond, Duration: 600 * time.Second}, "maws")
	if !m.Complete() || m.Timing != result.ChurnAdmissionWindow || m.Client != "maws" || *m.WarmupNs != int64(17*time.Millisecond) || *m.DurationNs != int64(600*time.Second) {
		t.Fatalf("method: %+v", m)
	}
	if n := len(loopbackSrcIPs(churnSrcIPs * connsPerSrcIP)); n != 17 {
		t.Fatalf("source rotation changed: %d", n)
	}
}
