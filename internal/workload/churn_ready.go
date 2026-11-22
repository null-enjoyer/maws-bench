package workload

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// A round is immutable after release. Closing the gate publishes its clock to
// every worker, after every worker has acknowledged readiness.
type churnRound struct {
	release    chan struct{}
	start, end time.Time
}

func newChurnRound() *churnRound { return &churnRound{release: make(chan struct{})} }
func (r *churnRound) startFor(duration time.Duration) {
	r.start = time.Now()
	r.end = r.start.Add(duration)
	close(r.release)
}

type churnProbeFunc func(context.Context, string, string, []byte, time.Time) (churnStage, error)

type readyChurnWorkers struct {
	warmup, measure            *churnRound
	ready, measuredReady, done sync.WaitGroup
	hists                      []*metric.Hist
	counters                   churnCounters
	slow                       atomic.Int64
	srcRot                     atomic.Int64
}

func prepareChurnWorkers(ctx context.Context, n int, wsURL string, probe churnProbeFunc) *readyChurnWorkers {
	if n < 1 {
		n = 1
	}
	w := &readyChurnWorkers{warmup: newChurnRound(), measure: newChurnRound(), hists: make([]*metric.Hist, n)}
	srcIPs := loopbackSrcIPs(churnSrcIPs * connsPerSrcIP)
	payload := []byte("ping")
	w.ready.Add(n)
	w.measuredReady.Add(n)
	w.done.Add(n)
	for i := range w.hists {
		w.hists[i] = metric.NewHist(1, 60e9, 3)
		go func(h *metric.Hist) {
			defer w.done.Done()
			w.ready.Done()
			w.runRound(ctx, w.warmup, false, wsURL, srcIPs, payload, h, probe)
			w.measuredReady.Done()
			w.runRound(ctx, w.measure, true, wsURL, srcIPs, payload, h, probe)
		}(w.hists[i])
	}
	w.ready.Wait()
	return w
}

func (w *readyChurnWorkers) runRound(ctx context.Context, r *churnRound, measured bool, wsURL string, srcIPs []string, payload []byte, h *metric.Hist, probe churnProbeFunc) {
	select {
	case <-ctx.Done():
		return
	case <-r.release:
	}
	for ctx.Err() == nil {
		src := srcIPs[int(w.srcRot.Add(1))%len(srcIPs)]
		admitted := time.Now()
		if !admitted.Before(r.end) {
			return
		}
		if measured {
			w.counters.attempts.Add(1)
		}
		deadline := admitted.Add(churnProbeTimeout)
		probeCtx, stop := context.WithDeadline(ctx, deadline)
		stage, err := probe(probeCtx, wsURL, src, payload, deadline)
		stop()
		completed := time.Now()
		if !measured {
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				w.counters.canceled.Add(1)
			} else {
				w.counters.record(stage, err)
			}
			continue
		}
		w.counters.completed(completed, r.end)
		lat := completed.Sub(admitted).Nanoseconds()
		if lat >= slowChurnCycleNanos {
			w.slow.Add(1)
		}
		if lat > 0 {
			h.Record(lat)
		}
	}
}

func runChurnReady(wsURL string, ctrl *control.Client, p Params) (result.Result, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workers := prepareChurnWorkers(ctx, p.Conns, wsURL, churnProbe)
	workers.warmup.startFor(p.Warmup)
	var keepAlive keepAliveProbe
	keepAliveTimer := time.AfterFunc(time.Hour, func() {})
	if p.Warmup >= 200*time.Millisecond {
		keepAliveTimer = keepAlive.schedule(ctrl, workers.warmup.start, p.Warmup, p.Duration)
	}
	// Finish warmup probes before taking the resource baseline. Workers remain
	// alive at the second gate, with their already allocated histograms.
	workers.measuredReady.Wait()
	startBefore := time.Now()
	s0, err := ctrl.Snapshot(false)
	startAfter := time.Now()
	var s1 control.Snap
	var endBefore, endAfter time.Time
	var ctrlReason string
	if err != nil {
		ctrlReason = "ctrl start: " + err.Error()
		cancel()
	} else {
		if err := p.observePhase(PhaseMeasureStart); err != nil {
			ctrlReason = "measure start diagnostics: " + err.Error()
			cancel()
		} else {
			workers.measure.startFor(p.Duration)
			if p.Warmup < 200*time.Millisecond {
				keepAliveTimer.Stop()
				keepAliveTimer = keepAlive.at(ctrl, workers.measure.start.Add(p.Duration/2), "window")
			}
			time.Sleep(time.Until(workers.measure.end))
			// Admission ends here; the measurement cohort/resource interval includes
			// the bounded in-flight drain, so measure_end is emitted only after join.
			p.observePhase(PhaseDrain)
		}
	}
	workers.done.Wait()
	joined := time.Now()
	if ctrlReason == "" {
		endBefore = time.Now()
		s1, err = ctrl.Snapshot(false)
		endAfter = time.Now()
		if phaseErr := p.observePhase(PhaseMeasureEnd); phaseErr != nil {
			ctrlReason = "measure end diagnostics: " + phaseErr.Error()
		}
		if err != nil {
			ctrlReason = "ctrl end: " + err.Error()
		}
	}
	p.observePhase(PhaseTeardown)
	a := workers.counters.accounting()
	if !workers.measure.start.IsZero() {
		a.AdmissionStartNs, a.AdmissionEndNs = workers.measure.start.UnixNano(), workers.measure.end.UnixNano()
	}
	a.JoinedAtNs = joined.UnixNano()
	a.ResourceStartBeforeNs, a.ResourceStartAfterNs = startBefore.UnixNano(), startAfter.UnixNano()
	if !endBefore.IsZero() {
		a.ResourceEndBeforeNs, a.ResourceEndAfterNs = endBefore.UnixNano(), endAfter.UnixNano()
	}
	a.ResourceInterval = "quiescent-before-release-to-after-drain; all admitted successes including drain"
	hs := a.CompletedInWindow + a.CompletedDuringDrain
	a.ResourceOps = hs
	res, err := finishChurn(p, workers.hists, hs, workers.slow.Load(), a, s0, s1, ctrlReason)
	res.KeepAliveObserved = keepAlive.merge(keepAliveTimer, res.KeepAliveObserved)
	return res, err
}
