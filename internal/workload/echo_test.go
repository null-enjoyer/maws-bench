package workload

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gatedEchoConn is a synthetic loadConn whose echoes complete only on a test-granted token, holding a round-trip in flight past the deadline
type gatedEchoConn struct {
	grants    chan struct{} // one token per permitted echo completion
	pending   chan []byte   // written payloads awaiting their echo
	completed atomic.Int64  // fully completed round-trips (test-side ground truth)
}

func newGatedEchoConn(grants int) *gatedEchoConn {
	c := &gatedEchoConn{
		grants:  make(chan struct{}, grants+16),
		pending: make(chan []byte, 1),
	}
	for i := 0; i < grants; i++ {
		c.grants <- struct{}{}
	}
	return c
}

func (c *gatedEchoConn) WriteMessage(_ int, data []byte) error {
	c.pending <- data
	return nil
}

func (c *gatedEchoConn) ReadMessage() (int, []byte, error) {
	msg := <-c.pending
	<-c.grants
	c.completed.Add(1)
	return binaryMessage, msg, nil
}

func (c *gatedEchoConn) SetReadLimit(int64) {}
func (c *gatedEchoConn) Close() error       { return nil }

// fastEchoConn echoes instantly and never blocks - the fast-drain case
type fastEchoConn struct {
	pending   chan []byte
	completed atomic.Int64
}

func newFastEchoConn() *fastEchoConn {
	return &fastEchoConn{pending: make(chan []byte, 1)}
}

func (c *fastEchoConn) WriteMessage(_ int, data []byte) error {
	c.pending <- data
	return nil
}

func (c *fastEchoConn) ReadMessage() (int, []byte, error) {
	msg := <-c.pending
	c.completed.Add(1)
	return binaryMessage, msg, nil
}

func (c *fastEchoConn) SetReadLimit(int64) {}
func (c *fastEchoConn) Close() error       { return nil }

// failWriteConn errors on the first write; Close unblocks its reader
type failWriteConn struct {
	closeOnce sync.Once
	closed    chan struct{}
}

func newFailWriteConn() *failWriteConn {
	return &failWriteConn{closed: make(chan struct{})}
}

func (c *failWriteConn) WriteMessage(int, []byte) error { return errors.New("boom") }

func (c *failWriteConn) ReadMessage() (int, []byte, error) {
	<-c.closed
	return 0, nil, errors.New("use of closed connection")
}

func (c *failWriteConn) SetReadLimit(int64) {}

func (c *failWriteConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}

// TestEchoLoopExcludesDrain verifies throughput = ops-at-deadline / configured window: a round-trip in flight at the deadline drains but doesn't inflate ops or the divisor
func TestEchoLoopExcludesDrain(t *testing.T) {
	const inWindow = 8
	const window = 200 * time.Millisecond
	const drainDelay = 150 * time.Millisecond // grant the final echo this long after the deadline

	// inWindow grants: rounds 1..inWindow complete fast, then round inWindow+1 blocks until the post-deadline grant
	c := newGatedEchoConn(inWindow)
	payload := []byte("ping")
	t0 := time.Now()
	// Anchor the grant to t0 so it fires strictly after the deadline plus drainDelay
	go func() {
		time.Sleep(time.Until(t0.Add(window + drainDelay)))
		c.grants <- struct{}{}
	}()
	ops, total, err := echoLoop([]loadConn{c}, payload, window, nil, echoConn)
	elapsed := time.Since(t0)
	if err != nil {
		t.Fatalf("echoLoop error: %v", err)
	}

	// The drained round-trip completed (correctness) ...
	if got := c.completed.Load(); got != inWindow+1 {
		t.Fatalf("completed round-trips = %d, want %d (final round must drain)", got, inWindow+1)
	}
	// ... and is counted in the completion-scoped total ...
	if total != inWindow+1 {
		t.Fatalf("echoLoop total = %d, want %d (post-drain total includes the drained op)", total, inWindow+1)
	}
	// ... but is excluded from the op count snapshotted at the deadline
	if ops != inWindow {
		t.Fatalf("echoLoop ops = %d, want %d (ops at deadline, drain excluded)", ops, inWindow)
	}
	// echoLoop waited for the drain, so the wall clock extends past the window ...
	if elapsed < window+drainDelay {
		t.Fatalf("elapsed = %v, want >= %v (loop must join the drain)", elapsed, window+drainDelay)
	}
	// ... and the divisor must be the configured window, not the drained wall clock
	if dur := echoWindow(elapsed, window); dur != window {
		t.Fatalf("echoWindow(%v, %v) = %v, want %v", elapsed, window, dur, window)
	}

	// The reported rate is the in-window rate, above the drain-diluted rate
	reported := float64(ops) / window.Seconds()
	diluted := float64(c.completed.Load()) / elapsed.Seconds()
	if reported <= diluted {
		t.Fatalf("reported rate %.1f/s not above drain-diluted rate %.1f/s", reported, diluted)
	}
}

// TestEchoLoopFastDrain: with an immediate drain the snapshot matches total
// completed work to within one in-flight round-trip per conn
func TestEchoLoopFastDrain(t *testing.T) {
	const window = 100 * time.Millisecond
	conns := make([]loadConn, 4)
	fakes := make([]*fastEchoConn, 4)
	for i := range conns {
		fakes[i] = newFastEchoConn()
		conns[i] = fakes[i]
	}

	ops, total, err := echoLoop(conns, []byte("ping"), window, nil, echoConn)
	if err != nil {
		t.Fatalf("echoLoop error: %v", err)
	}
	if ops == 0 {
		t.Fatal("echoLoop ops = 0, want > 0")
	}
	var completed int64
	for _, f := range fakes {
		completed += f.completed.Load()
	}
	if total != completed {
		t.Fatalf("echoLoop total = %d, want %d (all completed round-trips)", total, completed)
	}
	if ops > total {
		t.Fatalf("ops = %d exceeds completed round-trips %d", ops, total)
	}
	// At most one round-trip per conn may straddle the deadline snapshot
	if slack := total - ops; slack > int64(len(conns)) {
		t.Fatalf("snapshot excluded %d ops, want <= %d (one in-flight per conn)", slack, len(conns))
	}
}

// TestEchoLoopErrorReturnsEarly: a failing conn ends the loop promptly, without waiting for the full deadline
func TestEchoLoopErrorReturnsEarly(t *testing.T) {
	const window = 30 * time.Second
	t0 := time.Now()
	ops, total, err := echoLoop([]loadConn{newFailWriteConn()}, []byte("ping"), window, nil, echoConn)
	elapsed := time.Since(t0)
	if err == nil {
		t.Fatal("echoLoop error = nil, want write error")
	}
	if ops != 0 || total != 0 {
		t.Fatalf("echoLoop ops, total = %d, %d, want 0, 0", ops, total)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("echoLoop took %v after conn failure, want prompt return", elapsed)
	}
}

// TestEchoWindow verifies the divisor clamp in isolation, including the sub-window (early-exit) path
func TestEchoWindow(t *testing.T) {
	if got := echoWindow(5*time.Second, 3*time.Second); got != 3*time.Second {
		t.Fatalf("echoWindow(5s, 3s) = %v, want 3s", got)
	}
	if got := echoWindow(2*time.Second, 3*time.Second); got != 2*time.Second {
		t.Fatalf("echoWindow(2s, 3s) = %v, want 2s", got)
	}
	if got := echoWindow(3*time.Second, 3*time.Second); got != 3*time.Second {
		t.Fatalf("echoWindow(3s, 3s) = %v, want 3s", got)
	}
}
