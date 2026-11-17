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

type churnFailures struct {
	attempts atomic.Int64
	stages   [churnStageCount]failureStage
}

func (f *churnFailures) record(stage churnStage, err error) {
	f.stages[stage].record(err)
}

func (f *churnFailures) accounting() *result.ChurnAccounting {
	a := &result.ChurnAccounting{
		Attempts:      f.attempts.Load(),
		DialFailures:  f.stages[churnDial].count.Load(),
		WriteFailures: f.stages[churnWrite].count.Load(),
		ReadFailures:  f.stages[churnRead].count.Load(),
		EchoFailures:  f.stages[churnEcho].count.Load(),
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

// Run scores cycles whose dial starts inside the measurement window
func (churnDriver) Run(wsURL string, ctrl *control.Client, p Params) (result.Result, error) {
	conc := p.Conns
	if conc < 1 {
		conc = 1
	}
	srcIPs := loopbackSrcIPs(churnSrcIPs * connsPerSrcIP)
	probe := []byte("ping")
	measureStart := time.Now().Add(p.Warmup)
	measureEnd := measureStart.Add(p.Duration)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var cycles, slowCycles, srcRot atomic.Int64
	var failures churnFailures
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
					failures.attempts.Add(1)
				}
				deadline := td.Add(churnProbeTimeout)
				probeCtx, stopProbe := context.WithDeadline(ctx, deadline)
				stage, err := churnProbe(probeCtx, wsURL, src, probe, deadline)
				stopProbe()
				if err != nil {
					if inWindow && ctx.Err() == nil {
						failures.record(stage, err)
					}
					continue
				}
				if inWindow {
					lat := time.Since(td).Nanoseconds()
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
	s0, err := ctrl.Snapshot(false)
	var s1 control.Snap
	var ctrlReason string
	if err != nil {
		ctrlReason = "ctrl start: " + err.Error()
	} else {
		p.observePhase(PhaseMeasureStart)
		time.Sleep(time.Until(measureEnd))
		p.observePhase(PhaseMeasureEnd)
		s1, err = ctrl.Snapshot(false)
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
	accounting := failures.accounting()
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
