package workload

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(echoDriver{}) }

// echoDriver measures sustained request/response throughput: every conn ping-pongs a fixed payload as fast as it can
type echoDriver struct{}

func (echoDriver) Kind() string         { return "echo" }
func (echoDriver) Archetype() Archetype { return ArchEcho }

// Run dials p.Conns connections, optionally warms up, then runs the echo loop and attributes server memory/alloc deltas
func (echoDriver) Run(wsURL string, ctrl *control.Client, p Params) (result.Result, error) {
	smallBuffered := result.EffectiveEchoClient(p.EchoClient, p.Size, p.Compress) == result.EchoSmallBuffered
	worker := echoConn
	if smallBuffered {
		worker = smallBufferedEchoConn
	}
	payload := payload.Gen(p.Payload, p.Size)

	var inbound inboundCounter
	conns := make([]loadConn, 0, p.Conns)
	defer func() {
		p.observePhase(PhaseTeardown)
		closeAll(conns)
	}()
	var negExt string
	srcIPs := loopbackSrcIPs(p.Conns)
	for i := 0; i < p.Conns; i++ {
		src := srcIPs[(i/connsPerSrcIP)%len(srcIPs)]
		c, resp, err := dialCounting(wsURL, p.Compress, &inbound, src)
		if err != nil {
			closeResp(resp)
			return result.Result{Status: result.Fail, Reason: "dial: " + boundedErrorMessage(err)}, nil
		}
		if i == 0 {
			negExt = negotiatedExt(resp)
		}
		closeResp(resp)
		if smallBuffered {
			wrapped, err := newEchoReuseReader(c, p.Size)
			if err != nil {
				_ = c.Close()
				return result.Result{}, err
			}
			c = wrapped
		}
		conns = append(conns, c)
	}

	if p.Warmup > 0 {
		_, _, _ = echoLoop(conns, payload, p.Warmup, nil, worker)
	}

	s0, err := ctrl.Snapshot(false)
	if err != nil {
		return result.Result{Status: result.Fail, Reason: "ctrl start: " + err.Error()}, nil
	}
	p.observePhase(PhaseMeasureStart)
	inStart := inbound.Load()
	t0 := time.Now()
	ops, total, loopErr := echoLoop(conns, payload, p.Duration, func(phase Phase) { _ = p.observePhase(phase) }, worker)
	dur := echoWindow(time.Since(t0), p.Duration)
	inWire := inbound.Load() - inStart
	s1, err := ctrl.Snapshot(false)
	if err != nil {
		return result.Result{Status: result.Fail, Reason: "ctrl end: " + err.Error()}, nil
	}
	if loopErr != nil {
		return result.Result{Status: result.Fail, Reason: "echo: " + boundedErrorMessage(loopErr), Ops: ops}, nil
	}
	if ops == 0 {
		return result.Result{Status: result.Fail, Reason: "zero round-trips"}, nil
	}

	res := result.Result{
		ServerRuntime:     &s1.Runtime,
		KeepAliveObserved: keepAliveObserved(s0, s1),
		Status:            result.OK,
		Ops:               ops,
		DurationNs:        dur.Nanoseconds(),
		MBPerSec:          mbPerSec(ops, p.Size, dur),
		MsgsPerSec:        float64(ops) / dur.Seconds(),
		// Mean per-round-trip latency = window * concurrency / ops
		MeanLat:    int64(float64(dur.Nanoseconds()) * float64(p.Conns) / float64(ops)),
		Goroutines: s1.Mem.Goroutines,
		GCPauseP99: s1.Mem.GCPauseP99,
		RSSStart:   s0.RSS,
		RSSEnd:     s1.RSS,
		RSSSource:  s0.RSSSource,
	}
	// Post-drain memory deltas pair with the post-drain total op count
	attr := metric.Attribute(s0.Mem, s1.Mem, total)
	res.BytesPerOp = attr.BytesPerOp
	res.AllocsPerOp = attr.AllocsPerOp
	recordServerHeap(&res, s0, s1)
	res.NegotiatedExt = negExt
	// Compression ratio = logical payload bytes / on-wire bytes read; >1 = wire smaller
	if p.Compress && inWire > 0 {
		res.CompressionRatio = float64(total) * float64(p.Size) / float64(inWire)
	}
	return res, nil
}

// echoWindow clamps measured wall clock to the window so the post-deadline drain never dilutes throughput
func echoWindow(elapsed, window time.Duration) time.Duration {
	if elapsed > window {
		return window
	}
	return elapsed
}

type echoWorker func(loadConn, []byte, time.Time, *atomic.Int64, func(error))

// echoLoop snapshots completed operations at the deadline and then drains in-flight replies.
func echoLoop(conns []loadConn, payload []byte, d time.Duration, observe func(Phase), worker echoWorker) (snapped, total int64, err error) {
	deadline := time.Now().Add(d)
	var ops atomic.Int64
	var firstErr error
	var errOnce sync.Once
	fail := func(err error) {
		errOnce.Do(func() {
			firstErr = err
			closeAll(conns) // release peers blocked in their final round trip
		})
	}
	var wg sync.WaitGroup
	for _, c := range conns {
		wg.Add(1)
		go func(c loadConn) {
			defer wg.Done()
			worker(c, payload, deadline, &ops, fail)
		}(c)
	}
	drained := make(chan struct{})
	go func() {
		wg.Wait()
		close(drained)
	}()
	// Snapshot ops at the deadline; in-flight round-trips still drain but must not inflate it
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-timer.C:
		snapped = ops.Load()
	case <-drained: // every conn exited before the deadline (error path)
		snapped = ops.Load()
	}
	if observe != nil {
		observe(PhaseMeasureEnd)
		observe(PhaseDrain)
	}
	<-drained
	return snapped, ops.Load(), firstErr
}

type echoRead struct {
	n   int
	err error
}

// echoConn ping-pongs payload on one conn full-duplex (reader goroutine per echo), always joining the reader before return
func echoConn(c loadConn, payload []byte, deadline time.Time, ops *atomic.Int64, fail func(error)) {
	start := make(chan struct{})
	done := make(chan echoRead)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for range start {
			_, msg, err := c.ReadMessage()
			done <- echoRead{len(msg), err}
		}
	}()
	defer func() {
		close(start)
		<-readerDone
	}()

	for time.Now().Before(deadline) {
		start <- struct{}{} // reader begins reading this round's echo
		if err := c.WriteMessage(binaryMessage, payload); err != nil {
			_ = c.Close() // unblock the in-flight ReadMessage so the reader can exit
			<-done
			fail(err)
			return
		}
		res := <-done
		if res.err != nil {
			fail(res.err)
			return
		}
		if res.n != len(payload) {
			fail(errLen(res.n, len(payload)))
			return
		}
		ops.Add(1)
	}
}

// smallBufferedEchoConn handles one outstanding request with a single worker.
func smallBufferedEchoConn(c loadConn, payload []byte, deadline time.Time, ops *atomic.Int64, fail func(error)) {
	for time.Now().Before(deadline) {
		if err := c.WriteMessage(binaryMessage, payload); err != nil {
			fail(err)
			return
		}
		_, msg, err := c.ReadMessage()
		if err != nil {
			fail(err)
			return
		}
		if len(msg) != len(payload) {
			fail(errLen(len(msg), len(payload)))
			return
		}
		ops.Add(1)
	}
}

func closeAll(conns []loadConn) {
	for _, c := range conns {
		if c != nil {
			_ = c.Close()
		}
	}
}

type lenErr struct{ got, want int }

func (e lenErr) Error() string {
	return "echo length " + itoa(e.got) + " != " + itoa(e.want)
}
func errLen(got, want int) error { return lenErr{got, want} }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
