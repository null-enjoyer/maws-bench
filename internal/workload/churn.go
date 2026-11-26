package workload

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(churnDriver{}) }

// churnDriver measures complete dial, echo, and transport-close cycles
type churnDriver struct{}

func (churnDriver) Kind() string         { return "churn" }
func (churnDriver) Archetype() Archetype { return ArchEcho }

const (
	churnSrcIPs         = 16
	churnProbeTimeout   = 15 * time.Second
	slowChurnCycleNanos = 500 * int64(time.Millisecond)
)

type churnStage int

const (
	churnDial churnStage = iota
	churnWrite
	churnRead
	churnEcho
	churnStageCount
)

func (s churnStage) String() string { return [...]string{"dial", "write", "read", "echo"}[s] }

type churnCounters struct {
	attempts             atomic.Int64
	completedInWindow    atomic.Int64
	completedDuringDrain atomic.Int64
	canceled             atomic.Int64
	stages               [churnStageCount]failureStage
}

func (f *churnCounters) record(stage churnStage, err error) {
	f.stages[stage].record(err)
}

func (f *churnCounters) accounting() *result.ChurnAccounting {
	a := &result.ChurnAccounting{
		Attempts:             f.attempts.Load(),
		Version:              1,
		CompletedInWindow:    f.completedInWindow.Load(),
		CompletedDuringDrain: f.completedDuringDrain.Load(),
		Canceled:             f.canceled.Load(),
		DialFailures:         f.stages[churnDial].count.Load(),
		WriteFailures:        f.stages[churnWrite].count.Load(),
		ReadFailures:         f.stages[churnRead].count.Load(),
		EchoFailures:         f.stages[churnEcho].count.Load(),
	}
	for stage := churnDial; stage < churnStageCount; stage++ {
		a.ErrorSamples = f.stages[stage].appendSamples(a.ErrorSamples, stage.String())
	}
	return a
}

type churnDeadlines interface {
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

func churnProbe(ctx context.Context, wsURL, srcIP string, probe []byte, deadline time.Time) (churnStage, error) {
	nd, err := baseDialer(srcIP)
	if err != nil {
		return churnDial, err
	}
	c, resp, err := dialWithContext(ctx, wsURL, false, nd.DialContext)
	closeResp(resp)
	if err != nil {
		return churnDial, err
	}
	defer func() { _ = c.Close() }()
	stopClose := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stopClose()
	dc, ok := c.(churnDeadlines)
	if !ok {
		return churnWrite, fmt.Errorf("load client cannot set socket deadlines")
	}
	if err := dc.SetWriteDeadline(deadline); err != nil {
		return churnWrite, err
	}
	if err := dc.SetReadDeadline(deadline); err != nil {
		return churnRead, err
	}
	if err := c.WriteMessage(binaryMessage, probe); err != nil {
		return churnWrite, err
	}
	typ, data, err := c.ReadMessage()
	if err != nil {
		return churnRead, err
	}
	if typ != binaryMessage {
		return churnEcho, fmt.Errorf("echo type %d, expected %d", typ, binaryMessage)
	}
	if !bytes.Equal(data, probe) {
		return churnEcho, fmt.Errorf("echo payload mismatch: received %d bytes, expected %d", len(data), len(probe))
	}
	return churnEcho, nil
}

// ChurnMethod stamps actual client and configured durations, not payload metadata.
func ChurnMethod(p Params, client string) *result.ChurnMethod {
	timing := p.ChurnTiming
	if timing == "" {
		timing = result.ChurnAdmissionWindow
	}
	warmup, duration := p.Warmup.Nanoseconds(), p.Duration.Nanoseconds()
	return &result.ChurnMethod{Version: 1, Timing: timing, Client: client, WarmupNs: &warmup, DurationNs: &duration}
}

// Both policies score successful cycles admitted in [start,end), including drain.
func (churnDriver) Run(wsURL string, ctrl *control.Client, p Params) (result.Result, error) {
	if p.Duration <= 0 || p.Warmup < 0 {
		return result.Result{}, fmt.Errorf("churn requires positive duration and nonnegative warmup")
	}
	switch p.ChurnTiming {
	case "", result.ChurnAdmissionWindow:
		return runChurnAdmission(wsURL, ctrl, p)
	case result.ChurnReadyWorkers:
		return runChurnReady(wsURL, ctrl, p)
	default:
		return result.Result{}, fmt.Errorf("unknown churn timing %q", p.ChurnTiming)
	}
}

// runChurnAdmission starts the clock before launching workers and snapshots before drain
func runChurnAdmission(wsURL string, ctrl *control.Client, p Params) (result.Result, error) {
	conc := p.Conns
	if conc < 1 {
		conc = 1
	}
	srcIPs := loopbackSrcIPs(churnSrcIPs * connsPerSrcIP)
	probe := []byte("ping")
	warmupStart := time.Now()
	measureStart := warmupStart.Add(p.Warmup)
	measureEnd := measureStart.Add(p.Duration)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var keepAlive keepAliveProbe
	if !keepAlive.schedule(ctrl, warmupStart, p.Warmup) {
		keepAlive.start(ctrl, measureStart, p.Duration, "window")
	}

	var cycles, slowCycles, srcRot atomic.Int64
	var counters churnCounters
	hists := make([]*metric.Hist, conc)
	var wg sync.WaitGroup
	for w := 0; w < conc; w++ {
		hists[w] = metric.NewHist(1, 60e9, 3)
		wg.Add(1)
		go func(h *metric.Hist) {
			defer wg.Done()
			for ctx.Err() == nil {
				src := srcIPs[int(srcRot.Add(1))%len(srcIPs)]
				td := time.Now()
				if !td.Before(measureEnd) {
					return
				}
				inWindow := !td.Before(measureStart)
				if inWindow {
					counters.attempts.Add(1)
				}
				deadline := td.Add(churnProbeTimeout)
				probeCtx, stopProbe := context.WithDeadline(ctx, deadline)
				stage, err := churnProbe(probeCtx, wsURL, src, probe, deadline)
				stopProbe()
				if err != nil {
					if inWindow {
						if ctx.Err() != nil {
							counters.canceled.Add(1)
						} else {
							counters.record(stage, err)
						}
					}
					continue
				}
				if inWindow {
					completed := time.Now()
					lat := completed.Sub(td).Nanoseconds()
					counters.completed(completed, measureEnd)
					cycles.Add(1)
					if lat >= slowChurnCycleNanos {
						slowCycles.Add(1)
					}
					if lat > 0 {
						h.Record(lat)
					}
				}
			}
		}(hists[w])
	}

	time.Sleep(time.Until(measureStart))
	startBefore := time.Now()
	s0, err := ctrl.Snapshot(false)
	startAfter := time.Now()
	var endBefore, endAfter time.Time
	var s1 control.Snap
	var ctrlReason string
	if err != nil {
		ctrlReason = "ctrl start: " + err.Error()
	} else {
		p.observePhase(PhaseMeasureStart)
		time.Sleep(time.Until(measureEnd))
		p.observePhase(PhaseMeasureEnd)
		endBefore = time.Now()
		s1, err = ctrl.Snapshot(false)
		endAfter = time.Now()
		if err != nil {
			ctrlReason = "ctrl end: " + err.Error()
		}
	}
	if ctrlReason != "" {
		p.observePhase(PhaseTeardown)
		cancel()
	} else {
		p.observePhase(PhaseDrain)
	}
	wg.Wait()
	if ctrlReason == "" {
		p.observePhase(PhaseTeardown)
	}

	hs, slow := cycles.Load(), slowCycles.Load()
	accounting := counters.accounting()
	accounting.AdmissionStartNs, accounting.AdmissionEndNs = measureStart.UnixNano(), measureEnd.UnixNano()
	accounting.JoinedAtNs = time.Now().UnixNano()
	accounting.ResourceStartBeforeNs, accounting.ResourceStartAfterNs = startBefore.UnixNano(), startAfter.UnixNano()
	if !endBefore.IsZero() {
		accounting.ResourceEndBeforeNs, accounting.ResourceEndAfterNs = endBefore.UnixNano(), endAfter.UnixNano()
	}
	accounting.ResourceInterval = "unmatched admission-window interval: start-snapshot to admission-end-snapshot; denominator includes drain and startup successes outside snapshots"
	accounting.ResourceOps = hs
	res, err := finishChurn(p, hists, hs, slow, accounting, s0, s1, ctrlReason)
	res.KeepAliveObserved = keepAlive.merge(res.KeepAliveObserved)
	return res, err
}

func (f *churnCounters) completed(at, end time.Time) {
	if at.Before(end) {
		f.completedInWindow.Add(1)
	} else {
		f.completedDuringDrain.Add(1)
	}
}

func finishChurn(p Params, hists []*metric.Hist, hs, slow int64, accounting *result.ChurnAccounting, s0, s1 control.Snap, ctrlReason string) (result.Result, error) {
	nf := accounting.DialFailures + accounting.WriteFailures + accounting.ReadFailures + accounting.EchoFailures
	res := result.Result{
		Status:         result.OK,
		Ops:            hs,
		DurationNs:     p.Duration.Nanoseconds(),
		Fails:          nf,
		SlowHandshakes: slow,
		Churn:          accounting,
	}
	if ctrlReason != "" {
		res.Status = result.Fail
		res.Reason = ctrlReason
		return res, nil
	}
	res.ServerRuntime = &s1.Runtime
	res.KeepAliveObserved = keepAliveObserved(s0, s1)
	if hs == 0 {
		res.Status = result.Fail
		res.Reason = "zero churn cycles completed"
		return res, nil
	}
	merged := metric.NewHist(1, 60e9, 3)
	for _, h := range hists {
		merged.Merge(h)
	}
	attr := metric.Attribute(s0.Mem, s1.Mem, hs)
	res.MsgsPerSec = float64(hs) / p.Duration.Seconds()
	res.P50 = merged.Percentile(50)
	res.P90 = merged.Percentile(90)
	res.P99 = merged.Percentile(99)
	res.P999 = merged.Percentile(99.9)
	res.MaxLat = merged.Max()
	res.MeanLat = int64(merged.Mean())
	res.BytesPerOp = attr.BytesPerOp
	res.AllocsPerOp = attr.AllocsPerOp
	recordServerHeap(&res, s0, s1)
	res.Goroutines = s1.Mem.Goroutines
	res.GCPauseP99 = s1.Mem.GCPauseP99
	res.RSSStart = s0.RSS
	res.RSSEnd = s1.RSS
	res.RSSSource = s0.RSSSource
	res.Asymmetry = churnAsymmetry(hs, nf, slow)
	return res, nil
}

func churnAsymmetry(hs, fails, slow int64) []string {
	var notes []string
	if fails > hs/10 {
		notes = append(notes, "high churn failure count during dial/echo cycles")
	}
	if slow*100 > hs {
		notes = append(notes, fmt.Sprintf("%d of %d dial/echo/close cycles took >=500ms; the aggregate cycle latency does not identify the delayed stage", slow, hs))
	}
	return notes
}
