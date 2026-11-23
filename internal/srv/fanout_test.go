package srv

import (
	"context"
	"errors"
	"math/rand/v2"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/metric"
)

type fakeSub struct {
	id  int
	mu  sync.Mutex
	got []fakeMsg
}

type fakeMsg struct{ pub, seq int }

func (s *fakeSub) record(m fakeMsg) {
	s.mu.Lock()
	s.got = append(s.got, m)
	s.mu.Unlock()
}

func (s *fakeSub) received() []fakeMsg {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]fakeMsg(nil), s.got...)
}

func newTestFanout(t *testing.T, workers int) *Fanout {
	t.Helper()
	f, err := NewFanout(workers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f
}

// drainFanout waits until every admitted recipient has finished
func drainFanout(t *testing.T, f *Fanout) metric.FanoutStats {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s := f.Stats()
		if s.InFlightRecipients == 0 {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("fan-out did not drain: %+v", s)
		}
		time.Sleep(time.Millisecond)
	}
}

func checkFanoutBalance(t *testing.T, s metric.FanoutStats) {
	t.Helper()
	if s.Targeted != s.Written+s.WriteErrors+s.Canceled || s.InFlightRecipients != 0 {
		t.Fatalf("fan-out accounting does not balance: %+v", s)
	}
}

func TestFanoutRejectsZeroWorkers(t *testing.T) {
	if _, err := NewFanout(0); err == nil {
		t.Fatal("zero workers accepted")
	}
}

// TestFanoutGroupsStayDisjoint checks the group index against a model under random joins and leaves
func TestFanoutGroupsStayDisjoint(t *testing.T) {
	h := newFanoutHub[int, struct{}](newTestFanout(t, 4))
	rng := rand.New(rand.NewPCG(1, 2))
	live := map[int]bool{}
	for i := range 4000 {
		c := rng.IntN(300)
		if live[c] {
			h.leave(c)
			delete(live, c)
		} else {
			h.join(c, struct{}{})
			live[c] = true
		}
		if i%97 != 0 {
			continue
		}
		seen := map[int]bool{}
		sizes := make([]int, len(h.groups))
		for g, grp := range h.groups {
			sizes[g] = len(grp.members)
			for idx, e := range grp.members {
				if seen[e.conn] || h.at[e.conn] != (fanoutPos{g, idx}) {
					t.Fatalf("member %d duplicated or misindexed at %d/%d", e.conn, g, idx)
				}
				seen[e.conn] = true
			}
		}
		if len(seen) != len(live) || h.size() != len(live) {
			t.Fatalf("members %d, model %d", len(seen), len(live))
		}
	}
	// Joins into an empty hub stay balanced
	h2 := newFanoutHub[int, struct{}](newTestFanout(t, 4))
	for c := range 100 {
		h2.join(c, struct{}{})
	}
	for g, grp := range h2.groups {
		if len(grp.members) != 25 {
			t.Fatalf("group %d has %d members", g, len(grp.members))
		}
	}
}

// TestFanoutSnapshotAtPublish checks that a publish targets the members present
// when it was published, whatever joins or leaves before its writes run
func TestFanoutSnapshotAtPublish(t *testing.T) {
	f := newTestFanout(t, 2)
	h := newFanoutHub[*fakeSub, struct{}](f)
	subs := make([]*fakeSub, 4)
	for i := range subs {
		subs[i] = &fakeSub{id: i}
		h.join(subs[i], struct{}{})
	}
	gate := make(chan struct{})
	h.publish(nil, func(s *fakeSub, _ struct{}) error {
		<-gate
		s.record(fakeMsg{0, 0})
		return nil
	})
	late := &fakeSub{id: 9}
	h.join(late, struct{}{})
	h.leave(subs[0])
	close(gate)
	drainFanout(t, f)
	for _, s := range subs {
		if got := s.received(); len(got) != 1 {
			t.Fatalf("member %d present at publish received %d", s.id, len(got))
		}
	}
	if got := late.received(); len(got) != 0 {
		t.Fatalf("late joiner received %d", len(got))
	}
	// The next publish sees the new membership
	h.publish(nil, func(s *fakeSub, _ struct{}) error { s.record(fakeMsg{0, 1}); return nil })
	s := drainFanout(t, f)
	if len(subs[0].received()) != 1 || len(late.received()) != 1 {
		t.Fatal("second publish did not use the changed membership")
	}
	checkFanoutBalance(t, s)
	if s.Targeted != 8 || s.Written != 8 || s.Publishes != 2 {
		t.Fatalf("stats %+v", s)
	}
}

// TestFanoutPublisherOrderPerSubscriber publishes from several goroutines while
// members churn: each subscriber sees each publisher's messages in order, once
func TestFanoutPublisherOrderPerSubscriber(t *testing.T) {
	f := newTestFanout(t, 4)
	h := newFanoutHub[*fakeSub, struct{}](f)
	const stable, publishers, msgs = 40, 3, 300
	subs := make([]*fakeSub, stable)
	for i := range subs {
		subs[i] = &fakeSub{id: i}
		h.join(subs[i], struct{}{})
	}
	pubs := make([]*fakeSub, publishers)
	for p := range pubs {
		pubs[p] = &fakeSub{id: 1000 + p}
		h.join(pubs[p], struct{}{})
	}
	var churners []*fakeSub
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			c := &fakeSub{id: 2000 + i}
			churners = append(churners, c)
			h.join(c, struct{}{})
			runtime.Gosched()
			h.leave(c)
		}
	})
	var pwg sync.WaitGroup
	for p := range publishers {
		pwg.Go(func() {
			for seq := range msgs {
				m := fakeMsg{p, seq}
				h.publish(pubs[p], func(s *fakeSub, _ struct{}) error {
					s.record(m)
					return nil
				})
			}
		})
	}
	pwg.Wait()
	close(stop)
	wg.Wait()
	s := drainFanout(t, f)
	checkFanoutBalance(t, s)
	check := func(sub *fakeSub, complete bool) {
		last := map[int]int{}
		count := map[int]int{}
		for _, m := range sub.received() {
			if prev, ok := last[m.pub]; ok && m.seq <= prev {
				t.Fatalf("subscriber %d got publisher %d seq %d after %d", sub.id, m.pub, m.seq, prev)
			}
			last[m.pub] = m.seq
			count[m.pub]++
		}
		if !complete {
			return
		}
		for p := range publishers {
			want := msgs
			if sub == pubs[p] {
				want = 0
			}
			if count[p] != want {
				t.Fatalf("subscriber %d got %d of publisher %d's %d", sub.id, count[p], p, want)
			}
		}
	}
	for _, sub := range subs {
		check(sub, true)
	}
	for _, sub := range pubs {
		check(sub, true)
	}
	for _, sub := range churners {
		check(sub, false)
	}
}

// TestFanoutFullQueueBlocksPublisher checks the bounded queue: a full worker
// blocks the publisher instead of dropping, and every recipient is written
func TestFanoutFullQueueBlocksPublisher(t *testing.T) {
	f := newTestFanout(t, 1)
	h := newFanoutHub[*fakeSub, struct{}](f)
	sub := &fakeSub{}
	h.join(sub, struct{}{})
	gate := make(chan struct{})
	send := func(s *fakeSub, _ struct{}) error {
		<-gate
		s.record(fakeMsg{})
		return nil
	}
	// One job runs and FanoutQueueDepth wait
	for range FanoutQueueDepth + 1 {
		h.publish(nil, send)
	}
	published := make(chan struct{})
	go func() {
		h.publish(nil, send)
		close(published)
	}()
	select {
	case <-published:
		t.Fatal("publish returned while the worker queue was full")
	case <-time.After(50 * time.Millisecond):
	}
	close(gate)
	<-published
	s := drainFanout(t, f)
	checkFanoutBalance(t, s)
	if s.BlockedEnqueues == 0 || s.BlockedNs <= 0 || s.MaxQueued != FanoutQueueDepth {
		t.Fatalf("blocked enqueue not recorded: %+v", s)
	}
	if int64(len(sub.received())) != s.Publishes || s.Written != s.Publishes || s.Canceled != 0 {
		t.Fatalf("received %d of %d publishes: %+v", len(sub.received()), s.Publishes, s)
	}
}

// TestFanoutSlowMemberDelaysOnlyItsGroup holds one member's write: members of
// other groups still receive every publish, its group mates wait behind it
func TestFanoutSlowMemberDelaysOnlyItsGroup(t *testing.T) {
	f := newTestFanout(t, 2)
	h := newFanoutHub[*fakeSub, struct{}](f)
	slow, mate, other := &fakeSub{id: 0}, &fakeSub{id: 2}, &fakeSub{id: 1}
	h.join(slow, struct{}{})  // group 0
	h.join(other, struct{}{}) // group 1
	h.join(mate, struct{}{})  // group 0
	gate := make(chan struct{})
	for seq := range 3 {
		h.publish(nil, func(s *fakeSub, _ struct{}) error {
			if s == slow {
				<-gate
			}
			s.record(fakeMsg{0, seq})
			return nil
		})
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(other.received()) < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(other.received()) != 3 {
		t.Fatal("a slow member stalled another group")
	}
	if got := len(mate.received()); got != 0 {
		t.Fatalf("group mate written %d times past the blocked member", got)
	}
	close(gate)
	checkFanoutBalance(t, drainFanout(t, f))
	if len(mate.received()) != 3 || len(slow.received()) != 3 {
		t.Fatal("blocked group did not finish")
	}
}

func TestFanoutWriteErrorsAreNotWrites(t *testing.T) {
	f := newTestFanout(t, 3)
	h := newFanoutHub[int, struct{}](f)
	for c := range 9 {
		h.join(c, struct{}{})
	}
	h.publish(-1, func(c int, _ struct{}) error {
		if c%3 == 0 {
			return errors.New("closed")
		}
		return nil
	})
	s := drainFanout(t, f)
	checkFanoutBalance(t, s)
	if s.WriteErrors != 3 || s.Written != 6 {
		t.Fatalf("stats %+v", s)
	}
}

// TestFanoutShutdownDrains lets queued jobs finish within the drain budget
func TestFanoutShutdownDrains(t *testing.T) {
	f := newTestFanout(t, 2)
	h := newFanoutHub[int, struct{}](f)
	for c := range 4 {
		h.join(c, struct{}{})
	}
	var writes atomic.Int64
	for range 10 {
		h.publish(-1, func(int, struct{}) error {
			time.Sleep(100 * time.Microsecond)
			writes.Add(1)
			return nil
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	f.Shutdown(ctx)
	s := f.Stats()
	checkFanoutBalance(t, s)
	if s.Canceled != 0 || s.Written != 40 || writes.Load() != 40 {
		t.Fatalf("drain lost writes: %+v", s)
	}
	if h.publish(-1, func(int, struct{}) error { return nil }) {
		t.Fatal("publish admitted after shutdown")
	}
	if s := f.Stats(); s.RejectedPublishes != 1 || s.Targeted != 40 {
		t.Fatalf("rejected publish counted as targeted: %+v", s)
	}
}

// TestFanoutCloseCancelsBlockedPublisher closes the pool while a worker is
// stuck and a publisher waits on its full queue: the publisher is released,
// the queued recipients are canceled, and Close waits for the stuck write
func TestFanoutCloseCancelsBlockedPublisher(t *testing.T) {
	f, err := NewFanout(1)
	if err != nil {
		t.Fatal(err)
	}
	h := newFanoutHub[int, struct{}](f)
	h.join(1, struct{}{})
	h.join(2, struct{}{})
	started := make(chan struct{}, 1)
	gate := make(chan struct{})
	send := func(int, struct{}) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		return nil
	}
	h.publish(0, send)
	<-started
	for range FanoutQueueDepth {
		h.publish(0, send)
	}
	blocked := make(chan bool)
	go func() { blocked <- h.publish(0, send) }()
	deadline := time.Now().Add(5 * time.Second)
	for f.Stats().BlockedEnqueues == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	closed := make(chan struct{})
	go func() {
		f.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while a write was in progress")
	case <-time.After(50 * time.Millisecond):
	}
	close(gate)
	<-closed
	admitted := <-blocked
	s := f.Stats()
	checkFanoutBalance(t, s)
	if s.Canceled == 0 || s.Written == 0 {
		t.Fatalf("close did not cancel the queue after the running write: %+v", s)
	}
	if admitted && s.Publishes != FanoutQueueDepth+2 || !admitted && s.RejectedPublishes != 1 {
		t.Fatalf("blocked publisher admitted=%v, stats %+v", admitted, s)
	}
	f.Close()
}

// TestFanoutReleasesPayloadAndMembers checks that finished jobs keep neither the
// payload nor the recipient snapshot while the pool stays open
func TestFanoutReleasesPayloadAndMembers(t *testing.T) {
	f := newTestFanout(t, 2)
	h := newFanoutHub[*fakeSub, struct{}](f)
	var membersFreed, payloadFreed atomic.Int64
	func() {
		for i := range 4 {
			s := &fakeSub{id: i}
			runtime.AddCleanup(s, func(*atomic.Int64) { membersFreed.Add(1) }, &membersFreed)
			h.join(s, struct{}{})
		}
		payload := make([]byte, 1<<20)
		runtime.AddCleanup(&payload[0], func(*atomic.Int64) { payloadFreed.Add(1) }, &payloadFreed)
		h.publish(nil, func(s *fakeSub, _ struct{}) error {
			s.record(fakeMsg{seq: int(payload[0])})
			return nil
		})
	}()
	drainFanout(t, f)
	for g := range h.groups {
		for len(h.groups[g].members) > 0 {
			h.leave(h.groups[g].members[0].conn)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for (payloadFreed.Load() != 1 || membersFreed.Load() != 4) && time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
	if payloadFreed.Load() != 1 || membersFreed.Load() != 4 {
		t.Fatalf("retained after completion: payload freed %d, members freed %d of 4", payloadFreed.Load(), membersFreed.Load())
	}
}

// TestFanoutShutdownRacesPublishers exercises concurrent publish, membership
// churn and shutdown under the race detector
func TestFanoutShutdownRacesPublishers(t *testing.T) {
	for range 20 {
		f, err := NewFanout(3)
		if err != nil {
			t.Fatal(err)
		}
		h := newFanoutHub[int, struct{}](f)
		for c := range 30 {
			h.join(c, struct{}{})
		}
		var wg sync.WaitGroup
		for p := range 4 {
			wg.Go(func() {
				for i := range 200 {
					h.publish(p, func(int, struct{}) error { return nil })
					if i%10 == 0 {
						h.leave(100 + p)
						h.join(100+p, struct{}{})
					}
				}
			})
		}
		time.Sleep(time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		f.Shutdown(ctx)
		cancel()
		wg.Wait()
		f.Close()
		s := f.Stats()
		checkFanoutBalance(t, s)
		if s.Publishes+s.RejectedPublishes != 800 {
			t.Fatalf("publishes %d + rejected %d != 800", s.Publishes, s.RejectedPublishes)
		}
	}
}
