package workload

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// fakeEchoConn echoes writes back, optionally dropping/failing/delaying, to exercise runLatency's drain and saturation gates without a server
type fakeEchoConn struct {
	delay      time.Duration // per-echo delay before delivery
	delayEvery int           // apply delay only to every Nth write (0 = delay all)
	dropEvery  int           // drop every Nth write (0 = never drop)
	failAfter  int           // writes after the Nth return an error (0 = never fail)

	mu     sync.Mutex
	n      int // writes seen, for the drop/delay/fail patterns
	closed bool
	out    chan []byte
}

func newFakeEchoConn(delay time.Duration, dropEvery int) *fakeEchoConn {
	return &fakeEchoConn{delay: delay, dropEvery: dropEvery, out: make(chan []byte, 1<<16)}
}

func (c *fakeEchoConn) WriteMessage(_ int, data []byte) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return io.ErrClosedPipe
	}
	c.n++
	n := c.n
	c.mu.Unlock()
	if c.failAfter > 0 && n > c.failAfter {
		return io.ErrUnexpectedEOF
	}
	if c.dropEvery > 0 && n%c.dropEvery == 0 {
		return nil
	}
	msg := append([]byte(nil), data...) // the driver reuses its payload buffer
	delay := c.delay
	if c.delayEvery > 0 && n%c.delayEvery != 0 {
		delay = 0
	}
	if delay <= 0 {
		c.deliver(msg)
		return nil
	}
	time.AfterFunc(delay, func() { c.deliver(msg) })
	return nil
}

func (c *fakeEchoConn) deliver(msg []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.out <- msg:
	default: // buffer full; tests never come close to 64k in-flight echoes
	}
}

func (c *fakeEchoConn) ReadMessage() (int, []byte, error) {
	msg, ok := <-c.out
	if !ok {
		return 0, nil, io.EOF
	}
	return binaryMessage, msg, nil
}

func (c *fakeEchoConn) SetReadLimit(int64) {}

func (c *fakeEchoConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.out)
	}
	return nil
}

// testCtrlClient serves a real in-process control plane so runLatency's snapshots succeed without a benchmark server
func testCtrlClient(t *testing.T) *control.Client {
	t.Helper()
	srv, err := control.Serve("127.0.0.1:0", control.Providers{})
	if err != nil {
		t.Fatalf("control.Serve: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	c := control.Dial(srv.Addr())
	if err := c.WaitReady(5 * time.Second); err != nil {
		t.Fatalf("control not ready: %v", err)
	}
	return c
}

// shortDrain shrinks the send grace and drain cap so tests don't pay the production waits; restored on cleanup
func shortDrain(t *testing.T, grace, drainCap time.Duration) {
	t.Helper()
	og, oc := latencySendGrace, latencyDrainCap
	latencySendGrace, latencyDrainCap = grace, drainCap
	t.Cleanup(func() { latencySendGrace, latencyDrainCap = og, oc })
}

func runFakeLatency(t *testing.T, conns []loadConn, p Params) result.Result {
	t.Helper()
	res, err := runLatency(conns, "", testCtrlClient(t), p)
	if err != nil {
		t.Fatalf("runLatency: %v", err)
	}
	return res
}

// TestLatencyCleanRunIsOK pins the happy path: prompt echoes give ok with zero loss and no saturation gate
func TestLatencyCleanRunIsOK(t *testing.T) {
	shortDrain(t, 100*time.Millisecond, 300*time.Millisecond)
	conns := []loadConn{newFakeEchoConn(0, 0), newFakeEchoConn(0, 0)}
	p := Params{Conns: 2, Size: 64, Rate: 200, Duration: 400 * time.Millisecond}
	res := runFakeLatency(t, conns, p)
	if res.Status != result.OK {
		t.Fatalf("status = %q (%s), want ok", res.Status, res.Reason)
	}
	if res.EchoLossFrac != 0 {
		t.Errorf("echo_loss_frac = %v, want 0 on a lossless run", res.EchoLossFrac)
	}
	if res.Ops == 0 {
		t.Error("ops = 0, want in-window round-trips")
	}
	if res.Latency == nil || res.Latency.ReadFailures != 0 || res.Latency.WriteFailures != 0 || len(res.Latency.ErrorSamples) != 0 {
		t.Fatalf("intentional teardown became a failure: %+v", res.Latency)
	}
}

func TestLatencyClosedPeerKeepsReadEvidence(t *testing.T) {
	shortDrain(t, 5*time.Millisecond, 20*time.Millisecond)
	for _, client := range []string{"gorilla", "maws"} {
		t.Run(client, func(t *testing.T) {
			previous := LoadClient()
			UseLoadClient(client)
			defer UseLoadClient(previous)
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var up maws.Upgrader
				c, err := up.Upgrade(w, r)
				if err != nil {
					return
				}
				defer c.CloseNow()
				typ, msg, err := c.ReadMessage()
				if err == nil {
					_ = c.WriteMessage(typ, msg)
				}
			}))
			defer peer.Close()
			var phases []Phase
			res, err := (latencyDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), testCtrlClient(t), Params{
				Conns: 1, Size: 16, Rate: 200, Duration: 40 * time.Millisecond,
				ObservePhase: func(phase Phase) error { phases = append(phases, phase); return nil },
			})
			if err != nil || res.Status != result.Fail || res.Latency == nil || res.Latency.ReadFailures != 1 {
				t.Fatalf("closed peer result=%+v err=%v", res, err)
			}
			found := false
			for _, sample := range res.Latency.ErrorSamples {
				found = found || sample.Stage == "read" && sample.Message != "" && len(sample.Message) <= 256
			}
			if !found {
				t.Fatalf("closed peer reason missing: %+v", res.Latency)
			}
			if !reflect.DeepEqual(phases, []Phase{PhaseMeasureStart, PhaseMeasureEnd, PhaseDrain, PhaseTeardown}) {
				t.Fatalf("phase order=%v", phases)
			}
		})
	}
}

func TestLatencyControlFailureJoinsWithoutCountingTeardown(t *testing.T) {
	for _, client := range []string{"gorilla", "maws"} {
		t.Run(client, func(t *testing.T) {
			previous := LoadClient()
			UseLoadClient(client)
			defer UseLoadClient(previous)
			received, closed := make(chan struct{}), make(chan struct{})
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(closed)
				var up maws.Upgrader
				c, err := up.Upgrade(w, r)
				if err != nil {
					return
				}
				defer c.CloseNow()
				if _, _, err := c.ReadMessage(); err == nil {
					close(received)
					_, _, _ = c.ReadMessage()
				}
			}))
			defer peer.Close()
			ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				select {
				case <-received:
				case <-time.After(time.Second):
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer ctrl.Close()
			start := time.Now()
			res, err := (latencyDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), control.Dial(strings.TrimPrefix(ctrl.URL, "http://")), Params{Conns: 1, Size: 16, Rate: 1, Duration: time.Minute})
			if err != nil || res.Status != result.Fail || !strings.Contains(res.Reason, "ctrl start") || res.Latency == nil || res.Latency.ReadFailures != 0 || res.Latency.WriteFailures != 0 || len(res.Latency.ErrorSamples) != 0 {
				t.Fatalf("control teardown result=%+v err=%v", res, err)
			}
			if time.Since(start) >= time.Second {
				t.Fatal("writer timer delayed control failure teardown")
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("peer remained open")
			}
		})
	}
}

// TestLatencyEchoLossMarksServerSaturated: with 10% of echoes dropped, the drain hits the cap, loss is recorded, and the rep is server_saturated
func TestLatencyEchoLossMarksServerSaturated(t *testing.T) {
	shortDrain(t, 100*time.Millisecond, 250*time.Millisecond)
	conns := []loadConn{newFakeEchoConn(0, 10)} // drop every 10th echo
	p := Params{Conns: 1, Size: 64, Rate: 100, Duration: 500 * time.Millisecond}
	res := runFakeLatency(t, conns, p)
	if res.Status != result.ServerSaturated {
		t.Fatalf("status = %q (%s), want server_saturated", res.Status, res.Reason)
	}
	if res.EchoLossFrac <= result.MaxEchoLossFraction || res.EchoLossFrac > 0.2 {
		t.Errorf("echo_loss_frac = %v, want ~0.1 (above gate %v, below 0.2)",
			res.EchoLossFrac, result.MaxEchoLossFraction)
	}
	if res.Ops == 0 {
		t.Error("ops = 0, want the non-dropped echoes counted")
	}
}

// TestLatencyStandingQueueP50MarksServerSaturated: echoes all return but median RTT is several intervals long, so the p50 gate marks server_saturated
func TestLatencyStandingQueueP50MarksServerSaturated(t *testing.T) {
	shortDrain(t, 100*time.Millisecond, 2*time.Second)
	// rate 100 / 1 conn = 10ms interval; a 60ms echo delay is 6x the interval, past the 4x gate and the 1ms floor
	conns := []loadConn{newFakeEchoConn(60*time.Millisecond, 0)}
	p := Params{Conns: 1, Size: 64, Rate: 100, Duration: 400 * time.Millisecond}
	res := runFakeLatency(t, conns, p)
	if res.Status != result.ServerSaturated {
		t.Fatalf("status = %q (%s), want server_saturated", res.Status, res.Reason)
	}
	if res.EchoLossFrac != 0 {
		t.Fatalf("echo_loss_frac = %v, want 0 (gate must fire on p50, not loss)", res.EchoLossFrac)
	}
	if res.P50 < 40*time.Millisecond.Nanoseconds() {
		t.Errorf("p50 = %v ns, want >= the 60ms echo delay region", res.P50)
	}
}

// TestLatencyTailP99MarksServerSaturated: only every 10th echo is delayed, so p50 and loss gates stay silent and the queueing shows only in p99
func TestLatencyTailP99MarksServerSaturated(t *testing.T) {
	shortDrain(t, 100*time.Millisecond, 2*time.Second)
	// rate 200 / 1 conn = 5ms interval -> threshold max(1ms, 4x5ms) = 20ms; a 60ms delay on every 10th echo puts p99 ~60ms while p50 stays ~us
	c := newFakeEchoConn(60*time.Millisecond, 0)
	c.delayEvery = 10
	p := Params{Conns: 1, Size: 64, Rate: 200, Duration: 500 * time.Millisecond}
	res := runFakeLatency(t, []loadConn{c}, p)
	if res.Status != result.ServerSaturated {
		t.Fatalf("status = %q (%s), want server_saturated via the p99 tail gate", res.Status, res.Reason)
	}
	if res.EchoLossFrac != 0 {
		t.Fatalf("echo_loss_frac = %v, want 0 (gate must fire on p99, not loss)", res.EchoLossFrac)
	}
	if !strings.Contains(res.Reason, "p99") {
		t.Errorf("reason = %q, want the p99 tail diagnosis (not the median gate)", res.Reason)
	}
	if thr := int64(20 * time.Millisecond); res.P50 >= thr || res.P99 <= thr {
		t.Errorf("p50 = %d, p99 = %d: want p50 under and p99 over the %dns threshold", res.P50, res.P99, thr)
	}
}

// TestLatencyWriteErrorDoesNotCountAsLoss: an errored in-window write is un-counted from sent, so the drain finishes and it isn't echo loss/saturation
func TestLatencyWriteErrorDoesNotCountAsLoss(t *testing.T) {
	shortDrain(t, 100*time.Millisecond, 300*time.Millisecond)
	c := newFakeEchoConn(0, 0)
	c.failAfter = 5 // writes 1-5 echo fine; write 6 (in-window) errors
	p := Params{Conns: 1, Size: 64, Rate: 100, Duration: 400 * time.Millisecond}
	res := runFakeLatency(t, []loadConn{c}, p)
	if res.Status != result.Fail {
		t.Fatalf("status = %q (%s), want fail for interrupted measurement", res.Status, res.Reason)
	}
	if res.EchoLossFrac != 0 {
		t.Errorf("echo_loss_frac = %v, want 0: the errored write must be un-counted from sent", res.EchoLossFrac)
	}
	if res.Ops != 5 {
		t.Errorf("ops = %d, want the 5 successfully echoed sends", res.Ops)
	}
	if res.Latency == nil || res.Latency.WriteFailures != 1 || res.Latency.ReadFailures != 0 || len(res.Latency.ErrorSamples) != 1 || res.Latency.ErrorSamples[0].Stage != "write" {
		t.Fatalf("write failure evidence missing or teardown counted: %+v", res.Latency)
	}
}

// TestLatencyAdaptiveDrainWaitsForLateEchoes: echo delay (150ms) exceeds the send grace, so the adaptive drain waits until recv == sent and stays ok
func TestLatencyAdaptiveDrainWaitsForLateEchoes(t *testing.T) {
	shortDrain(t, 50*time.Millisecond, 2*time.Second)
	// rate 20 / 1 conn = 50ms interval: threshold 4x50ms = 200ms > 150ms delay
	conns := []loadConn{newFakeEchoConn(150*time.Millisecond, 0)}
	p := Params{Conns: 1, Size: 64, Rate: 20, Duration: 500 * time.Millisecond}
	res := runFakeLatency(t, conns, p)
	if res.EchoLossFrac != 0 {
		t.Fatalf("echo_loss_frac = %v, want 0: adaptive drain must wait for echoes landing after the send grace", res.EchoLossFrac)
	}
	if res.Status != result.OK {
		t.Fatalf("status = %q (%s), want ok", res.Status, res.Reason)
	}
}
