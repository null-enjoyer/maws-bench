package workload

import (
	"encoding/binary"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

// newProbeTestConn echoes each text write after delay
func newProbeTestConn(delay time.Duration) *broadcastTestConn {
	c := newBroadcastTestConn()
	c.typ = textMessage
	c.write = func(msg []byte) error {
		if delay > 0 {
			time.AfterFunc(delay, func() { c.messages <- msg })
			return nil
		}
		c.messages <- msg
		return nil
	}
	return c
}

func runProbedBroadcast(t *testing.T, probes []loadConn, p Params) result.Result {
	t.Helper()
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	pub.write = func(msg []byte) error {
		sub.messages <- msg
		return nil
	}
	p.Size = 16
	res, err := runBroadcastProbed([]loadConn{sub}, probes, pub, "", testCtrlClient(t), p)
	if err != nil {
		t.Fatal(err)
	}
	if res.Broadcast == nil || res.Broadcast.Probe == nil {
		t.Fatalf("probe accounting missing: %+v", res)
	}
	return res
}

func TestBroadcastProbesTimeEchoes(t *testing.T) {
	probes := []loadConn{newProbeTestConn(0), newProbeTestConn(0)}
	res := runProbedBroadcast(t, probes, Params{Rate: 100, Duration: 200 * time.Millisecond})
	pr := res.Broadcast.Probe
	if res.Status != result.OK {
		t.Fatalf("status %s %q, probe %+v", res.Status, res.Reason, pr)
	}
	ticks := int64(200 * time.Millisecond / result.BroadcastProbeInterval)
	if pr.Conns != 2 || pr.Sent < 2*ticks-4 || pr.Sent > 2*ticks+2 || pr.Echoed != pr.Sent || pr.Stray != 0 || pr.Errors != 0 {
		t.Fatalf("probe accounting %+v, want about %d sent", pr, 2*ticks)
	}
	if pr.P99 <= 0 || pr.P99 > int64(50*time.Millisecond) || pr.IntervalNs != int64(result.BroadcastProbeInterval) || pr.Size != result.BroadcastProbeBytes {
		t.Fatalf("probe latency %+v", pr)
	}
}

// TestBroadcastProbesSkipTicksWhileWaiting delays every echo past two ticks:
// the missed ticks are skipped, not sent late, and each still scores the time
// from its schedule to the delayed echo
func TestBroadcastProbesSkipTicksWhileWaiting(t *testing.T) {
	delay := 2*result.BroadcastProbeInterval + result.BroadcastProbeInterval/2
	res := runProbedBroadcast(t, []loadConn{newProbeTestConn(delay)}, Params{Rate: 100, Duration: 300 * time.Millisecond})
	pr := res.Broadcast.Probe
	if res.Status != result.OK || pr.Skipped < pr.Sent || pr.Echoed != pr.Sent || pr.Samples != pr.Echoed+pr.Skipped || pr.P99 < int64(delay) || pr.P50 > int64(delay) {
		t.Fatalf("status %s %q, probe %+v", res.Status, res.Reason, pr)
	}
}

func TestBroadcastProbeStrayMessageFails(t *testing.T) {
	probe := newProbeTestConn(0)
	var once atomic.Bool
	probe.write = func(msg []byte) error {
		if once.CompareAndSwap(false, true) {
			probe.messages <- []byte("not the echo")
		}
		probe.messages <- msg
		return nil
	}
	res := runProbedBroadcast(t, []loadConn{probe}, Params{Rate: 100, Duration: 100 * time.Millisecond})
	if pr := res.Broadcast.Probe; res.Status != result.Fail || pr.Stray != 1 || !strings.Contains(res.Reason, "stray") {
		t.Fatalf("status %s %q, probe %+v", res.Status, res.Reason, pr)
	}
}

func TestBroadcastProbeMissingEchoFails(t *testing.T) {
	probe := newProbeTestConn(0)
	var writes atomic.Int64
	probe.write = func(msg []byte) error {
		if writes.Add(1) < 3 {
			probe.messages <- msg
		}
		return nil
	}
	res := runProbedBroadcast(t, []loadConn{probe}, Params{Rate: 100, Duration: 100 * time.Millisecond})
	if pr := res.Broadcast.Probe; res.Status != result.Fail || pr.Echoed >= pr.Sent || pr.Errors != 0 {
		t.Fatalf("status %s %q, probe %+v", res.Status, res.Reason, pr)
	}
}

// TestBroadcastSubscriberAccounting separates duplicates, reordering and loss per subscriber
func TestBroadcastSubscriberAccounting(t *testing.T) {
	shortBroadcastDrain(t)
	first, second, third, pub := newBroadcastTestConn(), newBroadcastTestConn(), newBroadcastTestConn(), newBroadcastTestConn()
	var writes atomic.Int64
	pub.write = func(msg []byte) error {
		n := writes.Add(1)
		first.messages <- msg
		if n == 2 {
			first.messages <- msg
			earlier := append([]byte(nil), msg...)
			binary.BigEndian.PutUint64(earlier[:8], binary.BigEndian.Uint64(msg[:8])-1)
			first.messages <- earlier
		}
		if n%2 == 0 {
			second.messages <- msg
		}
		third.messages <- msg
		return nil
	}
	res, err := runBroadcast([]loadConn{first, second, third}, pub, "", testCtrlClient(t), Params{Rate: 100, Size: 16, Duration: 100 * time.Millisecond})
	if err != nil || res.Broadcast == nil {
		t.Fatalf("result %+v, err %v", res, err)
	}
	a := res.Broadcast
	if a.DuplicateDeliveries != 1 || a.ReorderedDeliveries != 1 || a.InvalidDeliveries != 2 {
		t.Fatalf("duplicate/reorder accounting %+v", a)
	}
	if a.MaxSubscriberReceived != a.Published || a.MinSubscriberReceived >= a.Published || a.LostDeliveries != a.Published-a.MinSubscriberReceived {
		t.Fatalf("loss accounting %+v", a)
	}
	if res.Status != result.Fail {
		t.Fatalf("status %s", res.Status)
	}
}

// TestBroadcastProbeStallWeighsByLength stalls one echo for ten ticks: the
// skipped ticks score too, so the stall weighs about ten samples, not one
func TestBroadcastProbeStallWeighsByLength(t *testing.T) {
	probe := newProbeTestConn(0)
	var writes atomic.Int64
	probe.write = func(msg []byte) error {
		if writes.Add(1) == 5 {
			time.AfterFunc(10*result.BroadcastProbeInterval, func() { probe.messages <- msg })
			return nil
		}
		probe.messages <- msg
		return nil
	}
	res := runProbedBroadcast(t, []loadConn{probe}, Params{Rate: 100, Duration: 400 * time.Millisecond})
	pr := res.Broadcast.Probe
	if res.Status != result.OK || pr.Skipped < 8 || pr.Samples != pr.Echoed+pr.Skipped || pr.Mean < int64(8*time.Millisecond) {
		t.Fatalf("status %s %q, probe %+v", res.Status, res.Reason, pr)
	}
}
