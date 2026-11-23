package workload

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(latencyDriver{}) }

// latencyDriver measures client-observed application RTT under a fixed offered load
type latencyDriver struct{}

func (latencyDriver) Kind() string         { return "latency" }
func (latencyDriver) Archetype() Archetype { return ArchEcho }

const (
	// lagThresholdNanos is how far a send may slip past its grid time before it counts as late (large vs server p99 so jitter is ignored)
	lagThresholdNanos = int64(50 * time.Millisecond)

	// maxLateFraction: reject as client-bound only when >1% of in-window sends were late (systematic lag, not a lone outlier)
	maxLateFraction = 0.01

	// Standing-queue signals: an RTT percentile several intervals long means the server serves slower than offered
	saturatedRTTIntervals  = 4
	saturatedRTTFloorNanos = int64(time.Millisecond)
)

// Grace permits only scheduled in-window writes, followed by a bounded echo drain
var (
	latencySendGrace = 500 * time.Millisecond
	latencyDrainCap  = 5 * time.Second
	latencyDrainPoll = 5 * time.Millisecond
)

// Run opens p.Conns connections and drives runLatency, counting only in-window sends
func (latencyDriver) Run(wsURL string, ctrl *control.Client, p Params) (result.Result, error) {
	n := p.Conns
	if n < 1 {
		n = 1
	}
	if _, _, err := latencySchedule(n, p); err != nil {
		return result.Result{Status: result.Fail, Reason: err.Error()}, nil
	}
	conns := make([]loadConn, 0, n)
	var negExt string
	// Spread dials across loopback source IPs so the generator isn't capped at one address's ~28k ephemeral ports
	srcIPs := loopbackSrcIPs(n)
	for i := 0; i < n; i++ {
		src := srcIPs[(i/connsPerSrcIP)%len(srcIPs)]
		c, resp, err := dial(wsURL, p.Compress, src)
		if err != nil {
			closeResp(resp)
			p.observePhase(PhaseTeardown)
			closeAll(conns)
			var failures failureStage
			failures.record(err)
			return result.Result{Status: result.Fail, Reason: "dial: " + err.Error(), Latency: &result.LatencyAccounting{
				DialFailures: failures.count.Load(),
				ErrorSamples: failures.appendSamples(nil, "dial"),
			}}, nil
		}
		if i == 0 {
			negExt = negotiatedExt(resp)
		}
		closeResp(resp)
		conns = append(conns, c)
	}
	return runLatency(conns, negExt, ctrl, p)
}

// actual publishes each send to the reader. The writer owns written, and the reader
// owns receivedAt. Aggregation reads both only after their goroutines have joined.
type latencySample struct {
	actual     atomic.Int64
	receivedAt int64
	written    bool
}

const latencyJournalLimit = 256 << 20

// latencyWorker owns a connection's schedule, reusable payload and observation journal
type latencyWorker struct {
	conn          loadConn
	payload       []byte
	phase         time.Duration
	firstMeasured int
	samples       []latencySample
	started       int64
	written       int64
	received      atomic.Int64
	writerDone    atomic.Bool
	writeTimedOut atomic.Bool
	invalid       int64
	duplicates    int64
	readFailures  failureStage
	writeFailures failureStage
}

type latencyWindow struct {
	start, measureStart, measureEnd, sendEnd time.Time
	interval                                 time.Duration
}

// gridCount counts phase+j*interval strictly before end, without floating-point rounding
func gridCount(end, phase, interval time.Duration) int64 {
	if end <= phase {
		return 0
	}
	return 1 + int64((end-phase-1)/interval)
}

func latencyPhase(i, n int, interval time.Duration, pacing string) time.Duration {
	if NormalizePacing(pacing) == PacingBatch {
		return 0
	}
	return interval/time.Duration(n)*time.Duration(i) + interval%time.Duration(n)*time.Duration(i)/time.Duration(n)
}

func latencySchedule(n int, p Params) (time.Duration, int64, error) {
	if n <= 0 || int64(n) > (1<<63-1)/int64(time.Second) || p.Duration <= 0 || p.Warmup < 0 || p.Warmup > 24*time.Hour || p.Duration > 24*time.Hour-p.Warmup {
		return 0, 0, fmt.Errorf("latency requires connections and a positive window, at most 24h including warmup")
	}
	rate := p.Rate
	if rate <= 0 {
		rate = 10000
	}
	interval := time.Second * time.Duration(n) / time.Duration(rate)
	if interval == 0 {
		return 0, 0, fmt.Errorf("latency rate exceeds nanosecond schedule precision")
	}
	var entries int64
	for i := 0; i < n; i++ {
		phase := latencyPhase(i, n, interval, p.Pacing)
		entries += gridCount(p.Warmup+p.Duration, phase, interval)
		if entries > latencyJournalLimit/int64(unsafe.Sizeof(latencySample{})) {
			return 0, 0, fmt.Errorf("latency observation journal exceeds %d bytes; reduce rate, warmup or duration", latencyJournalLimit)
		}
	}
	return interval, entries * int64(unsafe.Sizeof(latencySample{})), nil
}

func prepareLatency(conns []loadConn, p Params) ([]latencyWorker, time.Duration, int64, error) {
	interval, journalBytes, err := latencySchedule(len(conns), p)
	if err != nil {
		return nil, 0, 0, err
	}
	workers := make([]latencyWorker, len(conns))
	for i := range workers {
		w := &workers[i]
		w.conn = conns[i]
		w.phase = latencyPhase(i, len(conns), interval, p.Pacing)
		w.firstMeasured = int(gridCount(p.Warmup, w.phase, interval))
		w.samples = make([]latencySample, gridCount(p.Warmup+p.Duration, w.phase, interval))
		w.payload = payload.Gen(p.Payload, max(p.Size, 16))
	}
	return workers, interval, journalBytes, nil
}

func (w *latencyWorker) read(window *latencyWindow, closing <-chan struct{}) {
	base := window.start.Add(w.phase).UnixNano()
	for {
		typ, msg, err := w.conn.ReadMessage()
		now := time.Now().UnixNano()
		if err != nil {
			select {
			case <-closing:
			default:
				w.readFailures.record(err)
			}
			return
		}
		if typ != binaryMessage || len(msg) != len(w.payload) || !bytes.Equal(msg[16:], w.payload[16:]) {
			w.invalid++
			continue
		}
		actual := int64(binary.BigEndian.Uint64(msg[:8]))
		intended := int64(binary.BigEndian.Uint64(msg[8:16]))
		offset := intended - base
		if intended < base || offset < 0 || offset%int64(window.interval) != 0 || offset/int64(window.interval) >= int64(len(w.samples)) {
			w.invalid++
			continue
		}
		j := int(offset / int64(window.interval))
		sample := &w.samples[j]
		if actual <= 0 || actual > now || actual != sample.actual.Load() {
			w.invalid++
			continue
		}
		if sample.receivedAt != 0 {
			w.duplicates++
			continue
		}
		sample.receivedAt = now
		if j >= w.firstMeasured {
			w.received.Add(1)
		}
	}
}

func (w *latencyWorker) write(window *latencyWindow, timer *time.Timer, closing <-chan struct{}) {
	defer w.writerDone.Store(true)
	if c, ok := w.conn.(interface{ SetWriteDeadline(time.Time) error }); ok {
		if err := c.SetWriteDeadline(window.sendEnd); err != nil {
			w.writeFailures.record(err)
			return
		}
	}
	base := window.start.Add(w.phase)
	for j := range w.samples {
		target := base.Add(time.Duration(j) * window.interval)
		if d := time.Until(target); d > 0 {
			timer.Reset(d)
			select {
			case <-timer.C:
			case <-closing:
				return
			}
		}
		select {
		case <-closing:
			return
		default:
		}
		now := time.Now()
		if !now.Before(window.sendEnd) {
			return
		}
		if j < w.firstMeasured && !now.Before(window.measureEnd) {
			continue
		}
		sample := &w.samples[j]
		actual := now.UnixNano()
		binary.BigEndian.PutUint64(w.payload[:8], uint64(actual))
		binary.BigEndian.PutUint64(w.payload[8:16], uint64(target.UnixNano()))
		sample.actual.Store(actual)
		if j >= w.firstMeasured {
			w.started++
		}
		if err := w.conn.WriteMessage(binaryMessage, w.payload); err != nil {
			select {
			case <-closing:
			default:
				w.writeFailures.record(err)
			}
			return
		}
		sample.written = true
		if j >= w.firstMeasured {
			w.written++
		}
	}
}

func latencyDrained(workers []latencyWorker) bool {
	for i := range workers {
		w := &workers[i]
		if !w.writerDone.Load() || w.received.Load() < w.written {
			return false
		}
	}
	return true
}

// runLatency prepares the complete run before starting its common clock
func runLatency(conns []loadConn, negExt string, ctrl *control.Client, p Params) (result.Result, error) {
	workers, interval, journalBytes, err := prepareLatency(conns, p)
	if err != nil {
		p.observePhase(PhaseTeardown)
		closeAll(conns)
		return result.Result{Status: result.Fail, Reason: err.Error()}, nil
	}
	return driveLatency(workers, interval, journalBytes, negExt, ctrl, p)
}

// driveLatency owns and joins the prepared readers and writers before collecting observations
func driveLatency(workers []latencyWorker, interval time.Duration, journalBytes int64, negExt string, ctrl *control.Client, p Params) (res result.Result, runErr error) {
	var wg, ready sync.WaitGroup
	closing := make(chan struct{})
	stopConns := sync.OnceFunc(func() {
		p.observePhase(PhaseTeardown)
		close(closing)
		for i := range workers {
			_ = workers[i].conn.Close()
		}
	})
	accounting := &result.LatencyAccounting{
		ScheduleVersion: 1, IntervalNs: int64(interval), WarmupNs: int64(p.Warmup),
		WindowNs: int64(p.Duration), SendGraceNs: int64(latencySendGrace), DrainCapNs: int64(latencyDrainCap),
		JournalBytes: journalBytes, JournalLimitBytes: latencyJournalLimit,
	}
	if NormalizePacing(p.Pacing) == PacingBatch {
		accounting.BurstMessages = len(workers)
	} else {
		accounting.BurstMessages = 1
	}
	accounting.BurstBytes = int64(accounting.BurstMessages) * int64(max(p.Size, 16))
	for i := range workers {
		accounting.Planned += int64(len(workers[i].samples) - workers[i].firstMeasured)
	}
	// Histograms aggregate the joined journals at full precision
	rtt := metric.NewHist(1, 60e9, 3)
	e2e := metric.NewHist(1, 60e9, 3)
	lag := metric.NewHist(1, 60e9, 3)
	var window latencyWindow
	start := make(chan struct{})
	for i := range workers {
		w := &workers[i]
		wg.Add(2)
		ready.Add(2)
		go func() {
			defer wg.Done()
			ready.Done()
			<-start
			w.read(&window, closing)
		}()
		go func() {
			defer wg.Done()
			timer := time.NewTimer(time.Hour)
			timer.Stop()
			defer timer.Stop()
			ready.Done()
			<-start
			w.write(&window, timer, closing)
		}()
	}
	ready.Wait()
	window.start = time.Now()
	window.measureStart = window.start.Add(p.Warmup)
	window.measureEnd = window.measureStart.Add(p.Duration)
	window.sendEnd = window.measureEnd.Add(latencySendGrace)
	window.interval = interval
	accounting.StartedAtNs = window.start.UnixNano()
	close(start)
	sendWatchDone := make(chan struct{})
	sendWatch := time.AfterFunc(time.Until(window.sendEnd), func() {
		defer close(sendWatchDone)
		for i := range workers {
			w := &workers[i]
			if !w.writerDone.Load() {
				w.writeTimedOut.Store(true)
				_ = w.conn.Close()
			}
		}
	})
	defer func() {
		if !sendWatch.Stop() {
			<-sendWatchDone
		}
		stopConns()
		wg.Wait()
		collectLatency(&res, workers, window, p, accounting, rtt, e2e, lag)
	}()

	time.Sleep(time.Until(window.measureStart))
	s0, err := ctrl.Snapshot(false)
	if err != nil {
		return result.Result{Status: result.Fail, Reason: "ctrl start: " + err.Error()}, nil
	}
	p.observePhase(PhaseMeasureStart)
	time.Sleep(time.Until(window.measureEnd))
	p.observePhase(PhaseMeasureEnd)
	s1, err := ctrl.Snapshot(false)
	if err != nil {
		return result.Result{Status: result.Fail, Reason: "ctrl end: " + err.Error()}, nil
	}
	p.observePhase(PhaseDrain)
	time.Sleep(time.Until(window.sendEnd))
	drainDeadline := window.sendEnd.Add(latencyDrainCap)
	for !latencyDrained(workers) && time.Now().Before(drainDeadline) {
		time.Sleep(latencyDrainPoll)
	}
	stopConns()
	wg.Wait()
	var got int64
	for i := range workers {
		got += workers[i].received.Load()
	}
	attribution := metric.Attribute(s0.Mem, s1.Mem, got)
	res = result.Result{
		ServerRuntime: &s1.Runtime, KeepAliveObserved: keepAliveObserved(s0, s1), Status: result.OK, Goroutines: s1.Mem.Goroutines, GCPauseP99: s1.Mem.GCPauseP99,
		BytesPerOp: attribution.BytesPerOp, AllocsPerOp: attribution.AllocsPerOp,
		RSSStart: s0.RSS, RSSEnd: s1.RSS, RSSSource: s0.RSSSource, NegotiatedExt: negExt,
	}
	recordServerHeap(&res, s0, s1)
	return res, nil
}

func appendLatencyErrors(dst []result.ErrorSample, failures *failureStage, stage string) []result.ErrorSample {
	for _, sample := range failures.appendSamples(nil, stage) {
		count, duplicate := 0, false
		for _, previous := range dst {
			if previous.Stage == stage {
				count++
			}
			duplicate = duplicate || previous == sample
		}
		if count < errorSamplesPerStage && !duplicate {
			dst = append(dst, sample)
		}
	}
	return dst
}

func collectLatency(res *result.Result, workers []latencyWorker, window latencyWindow, p Params, accounting *result.LatencyAccounting, rtt, e2e, lag *metric.Hist) {
	for i := range workers {
		w := &workers[i]
		accounting.Started += w.started
		accounting.Written += w.written
		accounting.InvalidEchoes += w.invalid
		accounting.DuplicateEchoes += w.duplicates
		accounting.ReadFailures += w.readFailures.count.Load()
		writeFailures := w.writeFailures.count.Load()
		if w.writeTimedOut.Load() && writeFailures == 0 {
			w.writeFailures.record(os.ErrDeadlineExceeded)
			writeFailures = 1
		}
		accounting.WriteFailures += writeFailures
		accounting.ErrorSamples = appendLatencyErrors(accounting.ErrorSamples, &w.readFailures, "read")
		accounting.ErrorSamples = appendLatencyErrors(accounting.ErrorSamples, &w.writeFailures, "write")
		base := window.start.Add(w.phase).UnixNano()
		for j := w.firstMeasured; j < len(w.samples); j++ {
			sample := &w.samples[j]
			actual := sample.actual.Load()
			if actual == 0 {
				continue
			}
			intended := base + int64(j)*int64(window.interval)
			sendLag := actual - intended
			lag.Record(max(sendLag, 1))
			accounting.MaxSendLagNs = max(accounting.MaxSendLagNs, sendLag)
			if sendLag > lagThresholdNanos {
				accounting.Late++
			}
			if sample.written && sample.receivedAt != 0 {
				accounting.Received++
				rtt.Record(max(sample.receivedAt-actual, 1))
				e2e.Record(max(sample.receivedAt-intended, 1))
			}
		}
	}
	accounting.Missed = accounting.Planned - accounting.Started
	accounting.MissingEchoes = accounting.Written - accounting.Received
	res.Latency = accounting
	res.Ops = accounting.Received
	res.DurationNs = int64(p.Duration)
	res.MsgsPerSec = float64(res.Ops) / p.Duration.Seconds()
	res.MBPerSec = mbPerSec(res.Ops, max(p.Size, 16), p.Duration)
	res.P50, res.P90, res.P99, res.P999 = rtt.Percentile(50), rtt.Percentile(90), rtt.Percentile(99), rtt.Percentile(99.9)
	res.MaxLat, res.MeanLat = rtt.Max(), int64(rtt.Mean())
	res.E2EP50, res.E2EP99, res.E2EP999 = e2e.Percentile(50), e2e.Percentile(99), e2e.Percentile(99.9)
	res.SendLagP99 = lag.Percentile(99)
	if accounting.Written > 0 {
		res.EchoLossFrac = float64(accounting.MissingEchoes) / float64(accounting.Written)
	}
	classifyLatency(res, window.interval)
}

func classifyLatency(res *result.Result, interval time.Duration) {
	a := res.Latency
	switch {
	case res.Status == result.Fail:
		return
	case a.ReadFailures > 0 || a.WriteFailures > 0:
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("latency I/O failures: read=%d write=%d", a.ReadFailures, a.WriteFailures)
	case a.InvalidEchoes > 0 || a.DuplicateEchoes > 0:
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("invalid latency echoes: corrupt/unexpected=%d duplicate=%d", a.InvalidEchoes, a.DuplicateEchoes)
	case a.Planned == 0:
		res.Status = result.Fail
		res.Reason = "no sends scheduled in measurement window; raise rate or duration, or use spread pacing"
	case a.Missed > 0 || a.Written < a.Planned:
		res.Status = result.ClientBound
		res.Reason = fmt.Sprintf("incomplete latency schedule: planned=%d started=%d written=%d received=%d", a.Planned, a.Started, a.Written, a.Received)
	case float64(a.Late)/float64(a.Planned) > maxLateFraction:
		res.Status = result.ClientBound
		res.Reason = fmt.Sprintf("generator lagged on %.2f%% of scheduled sends (%d/%d > %s, worst %s)",
			float64(a.Late)/float64(a.Planned)*100, a.Late, a.Planned, time.Duration(lagThresholdNanos), time.Duration(a.MaxSendLagNs))
	case a.Received == 0:
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("no usable echoes returned for %d successful writes", a.Written)
	case res.EchoLossFrac > result.MaxEchoLossFraction:
		res.Status = result.ServerSaturated
		res.Reason = fmt.Sprintf("%.2f%% of in-window echoes (%d/%d) missing after %s drain; percentiles have a truncated tail",
			res.EchoLossFrac*100, a.MissingEchoes, a.Written, latencyDrainCap)
	case res.P50 > saturatedRTTFloorNanos && res.P50 > int64(saturatedRTTIntervals)*int64(interval):
		res.Status = result.ServerSaturated
		res.Reason = fmt.Sprintf("median application RTT %s exceeds %dx per-connection interval %s; sustained end-to-end queueing", time.Duration(res.P50), saturatedRTTIntervals, interval)
	case res.P99 > saturatedRTTFloorNanos && res.P99 > int64(saturatedRTTIntervals)*int64(interval):
		res.Status = result.ServerSaturated
		res.Reason = fmt.Sprintf("p99 application RTT %s exceeds %dx per-connection interval %s; end-to-end tail queueing", time.Duration(res.P99), saturatedRTTIntervals, interval)
	}
}
