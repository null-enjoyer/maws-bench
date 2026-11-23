package srv

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// FanoutQueueDepth is how many group jobs each worker queue holds before a
// publisher blocks
const FanoutQueueDepth = result.BroadcastFanoutQueueDepth

// Fanout runs broadcast writes on a fixed set of persistent workers, one per
// disjoint recipient group. A worker runs its group's jobs in enqueue order.
// Publishing enqueues one job per nonempty group and returns before the writes
// run, so the published payload must be owned by the jobs. A full queue blocks
// the publisher: nothing is dropped while the pool is open.
type Fanout struct {
	queues []chan fanoutJob
	// Publishers hold mu shared while enqueuing, so closing the queues under
	// the exclusive lock never races a send
	mu     sync.RWMutex
	closed bool
	cancel atomic.Bool
	done   sync.WaitGroup

	publishes, rejected, jobs, targeted, written, failed, canceled atomic.Int64
	blocked, blockedNs, maxQueued                                  atomic.Int64
}

// fanoutJob writes one published message to one group snapshot
type fanoutJob struct {
	recipients int64
	run        func(cancel *atomic.Bool) (written, failed, canceled int64)
}

// NewFanout starts workers persistent fan-out workers
func NewFanout(workers int) (*Fanout, error) {
	if workers < 1 {
		return nil, errors.New("srv: fan-out needs at least one worker")
	}
	f := &Fanout{queues: make([]chan fanoutJob, workers)}
	for i := range f.queues {
		q := make(chan fanoutJob, FanoutQueueDepth)
		f.queues[i] = q
		f.done.Add(1)
		go f.work(q)
	}
	return f, nil
}

// Workers is the number of workers and recipient groups
func (f *Fanout) Workers() int { return len(f.queues) }

func (f *Fanout) work(q chan fanoutJob) {
	defer f.done.Done()
	for job := range q {
		w, e, c := job.run(&f.cancel)
		f.written.Add(w)
		f.failed.Add(e)
		f.canceled.Add(c)
	}
}

// dispatch enqueues jobs[g] on worker g in group order. It admits every job or,
// after shutdown began, none.
func (f *Fanout) dispatch(jobs []fanoutJob) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.closed {
		f.rejected.Add(1)
		return false
	}
	f.publishes.Add(1)
	for g, job := range jobs {
		if job.recipients == 0 {
			continue
		}
		q := f.queues[g]
		f.targeted.Add(job.recipients)
		f.jobs.Add(1)
		select {
		case q <- job:
		default:
			f.blocked.Add(1)
			start := time.Now()
			q <- job
			f.blockedNs.Add(int64(time.Since(start)))
		}
		for n := int64(len(q)); ; {
			m := f.maxQueued.Load()
			if n <= m || f.maxQueued.CompareAndSwap(m, n) {
				break
			}
		}
	}
	return true
}

// Shutdown refuses new publishes, lets the workers drain their queues until ctx
// is done, then cancels the remaining recipients, and returns once every
// worker has exited. Canceled recipients are counted, never reported as written.
func (f *Fanout) Shutdown(ctx context.Context) {
	if ctx.Err() != nil {
		f.cancel.Store(true)
	}
	stop := context.AfterFunc(ctx, func() { f.cancel.Store(true) })
	defer stop()
	f.mu.Lock()
	first := !f.closed
	f.closed = true
	f.mu.Unlock()
	if first {
		for _, q := range f.queues {
			close(q)
		}
	}
	f.done.Wait()
}

// Close cancels queued recipients and stops the workers
func (f *Fanout) Close() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.Shutdown(ctx)
}

// Stats samples the counters. Concurrent workers can make the in-flight gauge
// momentarily stale, never negative.
func (f *Fanout) Stats() metric.FanoutStats {
	s := metric.FanoutStats{Workers: len(f.queues), QueueDepth: FanoutQueueDepth}
	s.Written = f.written.Load()
	s.WriteErrors = f.failed.Load()
	s.Canceled = f.canceled.Load()
	s.Publishes = f.publishes.Load()
	s.RejectedPublishes = f.rejected.Load()
	s.Jobs = f.jobs.Load()
	s.Targeted = f.targeted.Load()
	s.BlockedEnqueues = f.blocked.Load()
	s.BlockedNs = f.blockedNs.Load()
	s.MaxQueued = f.maxQueued.Load()
	s.InFlightRecipients = max(0, s.Targeted-s.Written-s.WriteErrors-s.Canceled)
	return s
}

// fanoutHub keeps broadcast membership in disjoint groups, one per Fanout
// worker. A member joins the smallest group and stays there, so one worker
// writes it and a publisher's messages reach it in publish order.
type fanoutHub[C comparable, V any] struct {
	fan    *Fanout
	mu     sync.Mutex
	groups []fanoutGroup[C, V]
	at     map[C]fanoutPos
}

type fanoutEntry[C comparable, V any] struct {
	conn C
	val  V
}

type fanoutGroup[C comparable, V any] struct {
	members []fanoutEntry[C, V]
	// snap is an immutable copy of members shared by queued jobs; nil after a change
	snap []fanoutEntry[C, V]
}

type fanoutPos struct{ group, index int }

func newFanoutHub[C comparable, V any](f *Fanout) *fanoutHub[C, V] {
	return &fanoutHub[C, V]{fan: f, groups: make([]fanoutGroup[C, V], f.Workers()), at: map[C]fanoutPos{}}
}

func (h *fanoutHub[C, V]) join(c C, v V) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.at[c]; ok {
		return
	}
	g := 0
	for i := range h.groups {
		if len(h.groups[i].members) < len(h.groups[g].members) {
			g = i
		}
	}
	grp := &h.groups[g]
	h.at[c] = fanoutPos{g, len(grp.members)}
	grp.members = append(grp.members, fanoutEntry[C, V]{c, v})
	grp.snap = nil
}

// leave removes c and returns its value. A job snapshotted earlier can still write c.
func (h *fanoutHub[C, V]) leave(c C) (v V, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	pos, ok := h.at[c]
	if !ok {
		return v, false
	}
	delete(h.at, c)
	grp := &h.groups[pos.group]
	last := len(grp.members) - 1
	v = grp.members[pos.index].val
	if pos.index != last {
		moved := grp.members[last]
		grp.members[pos.index] = moved
		h.at[moved.conn] = pos
	}
	grp.members[last] = fanoutEntry[C, V]{}
	grp.members = grp.members[:last]
	grp.snap = nil
	return v, true
}

// size is the member count
func (h *fanoutHub[C, V]) size() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.at)
}

// publish snapshots the membership and dispatches send for every member except
// from. send must own everything it references until the last job finishes. It
// reports false when the pool has shut down and nothing was enqueued.
func (h *fanoutHub[C, V]) publish(from C, send func(C, V) error) bool {
	jobs := make([]fanoutJob, len(h.groups))
	h.mu.Lock()
	fromPos, fromMember := h.at[from]
	for g := range h.groups {
		grp := &h.groups[g]
		if len(grp.members) == 0 {
			continue
		}
		if grp.snap == nil {
			grp.snap = slices.Clone(grp.members)
		}
		snap := grp.snap
		n := int64(len(snap))
		if fromMember && fromPos.group == g {
			n--
		}
		jobs[g] = fanoutJob{recipients: n, run: func(cancel *atomic.Bool) (written, failed, canceled int64) {
			for _, e := range snap {
				if e.conn == from {
					continue
				}
				if cancel.Load() {
					canceled++
					continue
				}
				if send(e.conn, e.val) != nil {
					failed++
				} else {
					written++
				}
			}
			return written, failed, canceled
		}}
	}
	h.mu.Unlock()
	return h.fan.dispatch(jobs)
}
