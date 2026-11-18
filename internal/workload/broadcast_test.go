package workload

import (
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

type broadcastTestConn struct {
	write     func([]byte) error
	typ       int
	messages  chan []byte
	closed    chan struct{}
	closeOnce sync.Once
}

func newBroadcastTestConn() *broadcastTestConn {
	return &broadcastTestConn{typ: binaryMessage, messages: make(chan []byte, 256), closed: make(chan struct{})}
}

func (c *broadcastTestConn) WriteMessage(_ int, msg []byte) error {
	return c.write(append([]byte(nil), msg...))
}

func (c *broadcastTestConn) ReadMessage() (int, []byte, error) {
	select {
	case msg := <-c.messages:
		return c.typ, msg, nil
	case <-c.closed:
		return 0, nil, io.EOF
	}
}

func (c *broadcastTestConn) SetReadLimit(int64) {}

func (c *broadcastTestConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}

func shortBroadcastDrain(t *testing.T) {
	t.Helper()
	quiet, savedCap, poll := broadcastDrainQuiet, broadcastDrainCap, broadcastDrainPoll
	broadcastDrainQuiet, broadcastDrainCap, broadcastDrainPoll = 40*time.Millisecond, 100*time.Millisecond, time.Millisecond
	t.Cleanup(func() { broadcastDrainQuiet, broadcastDrainCap, broadcastDrainPoll = quiet, savedCap, poll })
}

func runFakeBroadcast(t *testing.T, sub, pub *broadcastTestConn, p Params) result.Result {
	t.Helper()
	p.Size = 16
	res, err := runBroadcast([]loadConn{sub}, pub, "", testCtrlClient(t), p)
	if err != nil {
		t.Fatalf("runBroadcast: %v", err)
	}
	if res.Broadcast == nil {
		t.Fatal("broadcast accounting missing")
	}
	if got := res.Broadcast.DeliveredInWindow + res.Broadcast.DeliveredDuringDrain; got != res.Ops {
		t.Fatalf("window + drain = %d, ops = %d", got, res.Ops)
	}
	if res.Broadcast.EffectiveRate != p.Rate {
		t.Fatalf("effective rate = %d, want %d", res.Broadcast.EffectiveRate, p.Rate)
	}
	return res
}

func TestBroadcastPreservesOfferedRate(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer peer.Close()
	const rate = 5000
	res, err := (broadcastDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), nil, Params{Conns: 1000, Rate: rate})
	if err != nil || res.Broadcast == nil || res.Broadcast.EffectiveRate != rate {
		t.Fatalf("offered rate changed: result=%+v err=%v", res, err)
	}
}

func TestBroadcastRejectsRateBeyondClockResolution(t *testing.T) {
	var requests atomic.Int64
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer peer.Close()
	res, err := (broadcastDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), nil, Params{Conns: 1, Rate: 1_000_000_001})
	if err != nil || res.Status != result.Fail || !strings.Contains(res.Reason, "clock resolution") || requests.Load() != 0 {
		t.Fatalf("invalid rate reached dial: result=%+v requests=%d err=%v", res, requests.Load(), err)
	}
}

func TestBroadcastRationalPublishGrid(t *testing.T) {
	for index, want := range []time.Duration{0, 333_333_333, 666_666_666, time.Second} {
		if got := broadcastPublishOffset(int64(index), 3); got != want {
			t.Fatalf("publish %d offset=%s want=%s", index, got, want)
		}
	}
	for _, tc := range []struct {
		offset time.Duration
		rate   int
		want   int64
	}{
		{0, 3, 0},
		{time.Second, 3, 3},
		{time.Second + time.Nanosecond, 3, 4},
		{time.Hour, 1_000_000_000, time.Hour.Nanoseconds()},
	} {
		if got := broadcastPublishesBefore(tc.offset, tc.rate); got != tc.want {
			t.Fatalf("publishes before %s at %d/s=%d want=%d", tc.offset, tc.rate, got, tc.want)
		}
	}
	start, end := 400*time.Millisecond, time.Second
	if got := broadcastPublishesBefore(end, 3) - broadcastPublishesBefore(start, 3); got != 1 {
		t.Fatalf("measured publishes=%d want=1", got)
	}
}

func TestBroadcastIncompleteDeliveryFails(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	var writes atomic.Int64
	pub.write = func(msg []byte) error {
		if writes.Add(1)%2 == 0 {
			sub.messages <- msg
		}
		return nil
	}
	res := runFakeBroadcast(t, sub, pub, Params{Rate: 100, Duration: 60 * time.Millisecond})
	if res.Status != result.Fail || !strings.Contains(res.Reason, "expected deliveries") {
		t.Fatalf("incomplete outcome = %s %q, want fail with accounting reason", res.Status, res.Reason)
	}
	if a := res.Broadcast; a.Published != writes.Load() || a.ExpectedDeliveries != a.Published || res.Ops >= a.ExpectedDeliveries || a.DrainStop != "quiet" {
		t.Fatalf("incomplete accounting: %+v, ops = %d, writes = %d", a, res.Ops, writes.Load())
	}
	if res.Broadcast.SubscriberReadErrors != 0 {
		t.Fatalf("intentional teardown counted as %d read errors", res.Broadcast.SubscriberReadErrors)
	}
}

func TestBroadcastDuplicateCannotReplaceAnotherSubscriber(t *testing.T) {
	shortBroadcastDrain(t)
	first, second, pub := newBroadcastTestConn(), newBroadcastTestConn(), newBroadcastTestConn()
	pub.write = func(msg []byte) error {
		first.messages <- msg
		first.messages <- msg
		return nil
	}
	res, err := runBroadcast([]loadConn{first, second}, pub, "", testCtrlClient(t), Params{Rate: 1, Size: 16, Duration: 20 * time.Millisecond})
	if err != nil || res.Status != result.Fail || res.Broadcast == nil {
		t.Fatalf("duplicate outcome = %+v, err = %v", res, err)
	}
	if a := res.Broadcast; a.Published != 1 || a.ExpectedDeliveries != 2 || res.Ops != 1 || a.InvalidDeliveries != 1 || a.IncompleteSubscribers != 1 {
		t.Fatalf("duplicate accounting: %+v, ops = %d", a, res.Ops)
	}
}

func TestBroadcastDuplicateFailsEvenWhenAllPublishesArrive(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	var writes int
	pub.write = func(msg []byte) error {
		writes++
		sub.messages <- msg
		if writes == 1 {
			sub.messages <- msg
		}
		return nil
	}
	res := runFakeBroadcast(t, sub, pub, Params{Rate: 100, Duration: 60 * time.Millisecond})
	if a := res.Broadcast; res.Status != result.Fail || res.Ops != a.ExpectedDeliveries || a.InvalidDeliveries != 1 || a.IncompleteSubscribers != 0 {
		t.Fatalf("complete duplicated outcome = %s %q, accounting = %+v, ops = %d", res.Status, res.Reason, a, res.Ops)
	}
}

func TestBroadcastChecksEachSubscriberCount(t *testing.T) {
	shortBroadcastDrain(t)
	first, second, pub := newBroadcastTestConn(), newBroadcastTestConn(), newBroadcastTestConn()
	pub.write = func(msg []byte) error {
		first.messages <- msg
		extra := append([]byte(nil), msg...)
		binary.BigEndian.PutUint64(extra[:8], binary.BigEndian.Uint64(msg[:8])+1)
		first.messages <- extra
		return nil
	}
	res, err := runBroadcast([]loadConn{first, second}, pub, "", testCtrlClient(t), Params{Rate: 1, Size: 16, Duration: 20 * time.Millisecond})
	if err != nil || res.Status != result.Fail || res.Broadcast == nil {
		t.Fatalf("unbalanced outcome = %+v, err = %v", res, err)
	}
	if a := res.Broadcast; res.Ops != a.ExpectedDeliveries || a.InvalidDeliveries != 0 || a.IncompleteSubscribers != 2 {
		t.Fatalf("unbalanced accounting: %+v, ops = %d", a, res.Ops)
	}
	if res.Broadcast.JournalOverflows != 1 || !strings.Contains(res.Reason, "journal overflowed") {
		t.Fatalf("extra unique delivery did not expose journal overflow: %+v, reason=%q", res.Broadcast, res.Reason)
	}
}

func TestBroadcastRejectsUnexpectedFrameShape(t *testing.T) {
	for _, invalid := range []string{"opcode", "size"} {
		t.Run(invalid, func(t *testing.T) {
			shortBroadcastDrain(t)
			sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
			if invalid == "opcode" {
				sub.typ = textMessage
			}
			pub.write = func(msg []byte) error {
				if invalid == "size" {
					msg = append(msg, 0)
				}
				sub.messages <- msg
				return nil
			}
			res := runFakeBroadcast(t, sub, pub, Params{Rate: 1, Duration: 20 * time.Millisecond})
			if a := res.Broadcast; res.Status != result.Fail || a.InvalidDeliveries != 1 || res.Ops != 0 || a.IncompleteSubscribers != 1 {
				t.Fatalf("unexpected %s outcome = %s %q, accounting = %+v, ops = %d", invalid, res.Status, res.Reason, a, res.Ops)
			}
		})
	}
}

func TestBroadcastIncompleteDeliveryOverridesPublisherLag(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	var writes int
	pub.write = func([]byte) error {
		writes++
		if writes == 1 {
			time.Sleep(240 * time.Millisecond)
		}
		return nil
	}
	res := runFakeBroadcast(t, sub, pub, Params{Rate: 100, Duration: 280 * time.Millisecond})
	if res.Status != result.Fail || !strings.Contains(res.Reason, "expected deliveries") {
		t.Fatalf("lagging incomplete outcome = %s %q, want delivery failure", res.Status, res.Reason)
	}
	if res.Broadcast.Published < 2 || res.Ops != 0 {
		t.Fatalf("lagging accounting: %+v, ops = %d", res.Broadcast, res.Ops)
	}
}

func TestBroadcastDrainsCohortAndCancelsPublisherTimer(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	pub.write = func(msg []byte) error {
		timer := time.AfterFunc(50*time.Millisecond, func() {
			select {
			case sub.messages <- msg:
			case <-sub.closed:
			}
		})
		t.Cleanup(func() { timer.Stop() })
		return nil
	}
	started := time.Now()
	res := runFakeBroadcast(t, sub, pub, Params{Rate: 1, Duration: 20 * time.Millisecond})
	if res.Status != result.OK {
		t.Fatalf("complete delayed cohort = %s %q", res.Status, res.Reason)
	}
	if a := res.Broadcast; a.Published != 1 || a.DeliveredInWindow != 0 || a.DeliveredDuringDrain != 1 || a.DrainStop != "complete" {
		t.Fatalf("delayed accounting: %+v", a)
	}
	if res.Ops != 1 || res.MsgsPerSec != 0 || res.MBPerSec != 0 {
		t.Fatalf("drain deliveries entered measured throughput: ops=%d msgs/s=%v MB/s=%v", res.Ops, res.MsgsPerSec, res.MBPerSec)
	}
	if elapsed := time.Since(started); elapsed >= 500*time.Millisecond {
		t.Fatalf("next publisher timer delayed shutdown by %s", elapsed)
	}
}

func TestBroadcastCompleteBacklogIsSaturated(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	var mu sync.Mutex
	var pending [][]byte
	pub.write = func(msg []byte) error {
		mu.Lock()
		pending = append(pending, msg)
		mu.Unlock()
		return nil
	}
	res := runFakeBroadcast(t, sub, pub, Params{
		Rate: 100, Duration: 40 * time.Millisecond,
		ObservePhase: func(phase Phase) error {
			if phase == PhaseDrain {
				mu.Lock()
				for _, msg := range pending {
					sub.messages <- msg
				}
				mu.Unlock()
			}
			return nil
		},
	})
	if a := res.Broadcast; res.Status != result.ServerSaturated || a.Published < 2 || res.Ops != a.ExpectedDeliveries || a.DrainStop != "complete" {
		t.Fatalf("complete backlog outcome = %s %q, accounting=%+v", res.Status, res.Reason, a)
	}
}

func TestBroadcastMissingScheduledPublishesIsClientBound(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	release := make(chan struct{})
	pub.write = func(msg []byte) error {
		<-release
		sub.messages <- msg
		return nil
	}
	res := runFakeBroadcast(t, sub, pub, Params{
		Rate: 100, Duration: 40 * time.Millisecond,
		ObservePhase: func(phase Phase) error {
			if phase == PhaseDrain {
				close(release)
			}
			return nil
		},
	})
	if a := res.Broadcast; res.Status != result.ClientBound || a.ScheduledPublishes != 4 || a.Published != 1 || res.Ops != a.ExpectedDeliveries || !strings.Contains(res.Reason, "scheduled publishes") {
		t.Fatalf("under-offered complete cohort = %s %q, accounting=%+v", res.Status, res.Reason, a)
	}
}

func TestBroadcastDrainBudget(t *testing.T) {
	for _, tc := range []struct {
		name    string
		drain   int64
		elapsed time.Duration
		want    bool
	}{
		{"final fanout", 100, time.Second, false},
		{"multiple fanouts", 101, time.Second, true},
		{"scheduler slack", 100, 1100 * time.Millisecond, false},
		{"long drain", 100, 1100*time.Millisecond + time.Nanosecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := result.BroadcastAccounting{EffectiveRate: 1, DeliveredDuringDrain: tc.drain, DrainDurationNs: tc.elapsed.Nanoseconds()}
			if got := a.ExceedsDrainBudget(100); got != tc.want {
				t.Fatalf("ExceedsDrainBudget=%t want=%t, accounting=%+v", got, tc.want, a)
			}
		})
	}
}

func TestBroadcastExcludesWarmupPublishes(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	var writes atomic.Int64
	pub.write = func(msg []byte) error {
		writes.Add(1)
		sub.messages <- msg
		return nil
	}
	res := runFakeBroadcast(t, sub, pub, Params{Rate: 100, Warmup: 30 * time.Millisecond, Duration: 40 * time.Millisecond})
	if res.Status != result.OK || res.Ops != res.Broadcast.Published || res.Broadcast.Published >= writes.Load() {
		t.Fatalf("warmup outcome = %s, ops = %d, accounting = %+v, writes = %d", res.Status, res.Ops, res.Broadcast, writes.Load())
	}
}

func TestBroadcastInterruptsStalledPublisher(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	pub.write = func([]byte) error {
		<-pub.closed
		return io.ErrClosedPipe
	}
	started := time.Now()
	res := runFakeBroadcast(t, sub, pub, Params{Rate: 100, Duration: 20 * time.Millisecond})
	if res.Status != result.Fail || res.Reason != "publisher write did not finish before drain stopped" {
		t.Fatalf("stalled publisher outcome = %s %q", res.Status, res.Reason)
	}
	if res.Broadcast.Published != 0 || res.Broadcast.ExpectedDeliveries != 0 || res.Broadcast.DrainStop != "quiet" {
		t.Fatalf("stalled accounting: %+v", res.Broadcast)
	}
	if res.Broadcast.PublisherWriteErrors != 0 || res.Broadcast.SubscriberReadErrors != 0 || len(res.Broadcast.ErrorSamples) != 0 {
		t.Fatalf("forced publisher close became a real failure: %+v", res.Broadcast)
	}
	if elapsed := time.Since(started); elapsed >= 500*time.Millisecond {
		t.Fatalf("stalled write delayed shutdown by %s", elapsed)
	}
}

func TestBroadcastClosedSubscriberKeepsReadEvidence(t *testing.T) {
	shortBroadcastDrain(t)
	for _, client := range []string{"gorilla", "maws"} {
		t.Run(client, func(t *testing.T) {
			previous := LoadClient()
			UseLoadClient(client)
			defer UseLoadClient(previous)
			var connections atomic.Int32
			subscriber := make(chan *maws.Conn, 1)
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Assign the role before the upgrade response permits the next dial
				isSubscriber := connections.Add(1) == 1
				var up maws.Upgrader
				c, err := up.Upgrade(w, r)
				if err != nil {
					return
				}
				defer c.CloseNow()
				if isSubscriber {
					subscriber <- c
					_, _, _ = c.ReadMessage()
					return
				}
				sub := <-subscriber
				for {
					if _, _, err := c.ReadMessage(); err != nil {
						return
					}
					_ = sub.CloseNow()
				}
			}))
			defer peer.Close()
			res, err := (broadcastDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), testCtrlClient(t), Params{Conns: 1, Size: 16, Rate: 200, Duration: 40 * time.Millisecond})
			if err != nil || res.Status != result.Fail || res.Broadcast == nil || res.Broadcast.SubscriberReadErrors != 1 || res.Broadcast.PublisherWriteErrors != 0 {
				t.Fatalf("closed subscriber result=%+v err=%v", res, err)
			}
			if len(res.Broadcast.ErrorSamples) != 1 || res.Broadcast.ErrorSamples[0].Stage != "subscriber_read" || res.Broadcast.ErrorSamples[0].Message == "" {
				t.Fatalf("subscriber failure reason missing: %+v", res.Broadcast)
			}
		})
	}
}

func TestBroadcastPublisherFailureKeepsWriteEvidence(t *testing.T) {
	shortBroadcastDrain(t)
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	pub.write = func([]byte) error { return io.ErrClosedPipe }
	res := runFakeBroadcast(t, sub, pub, Params{Rate: 100, Duration: 20 * time.Millisecond})
	if res.Status != result.Fail || res.Broadcast.PublisherWriteErrors != 1 || res.Broadcast.SubscriberReadErrors != 0 || res.Broadcast.DrainStop != "publish_error" {
		t.Fatalf("publisher failure result=%+v", res)
	}
	if len(res.Broadcast.ErrorSamples) != 1 || res.Broadcast.ErrorSamples[0].Stage != "publisher_write" || res.Broadcast.ErrorSamples[0].Message != io.ErrClosedPipe.Error() {
		t.Fatalf("publisher write evidence missing: %+v", res.Broadcast)
	}
}

func TestBroadcastSnapshotFailureJoinsIO(t *testing.T) {
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	entered := make(chan struct{})
	pub.write = func([]byte) error {
		close(entered)
		<-pub.closed
		return io.ErrClosedPipe
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-entered
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	started := time.Now()
	res, err := runBroadcast([]loadConn{sub}, pub, "", control.Dial(strings.TrimPrefix(srv.URL, "http://")), Params{Rate: 100, Size: 16, Duration: time.Second})
	if err != nil || res.Status != result.Fail || !strings.Contains(res.Reason, "ctrl start") {
		t.Fatalf("snapshot failure outcome = %+v, err = %v", res, err)
	}
	for name, c := range map[string]*broadcastTestConn{"subscriber": sub, "publisher": pub} {
		select {
		case <-c.closed:
		default:
			t.Fatalf("%s remained open after snapshot failure", name)
		}
	}
	if elapsed := time.Since(started); elapsed >= 500*time.Millisecond {
		t.Fatalf("snapshot failure delayed shutdown by %s", elapsed)
	}
}
