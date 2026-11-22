package workload

import (
	"context"
	"sync"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func keepAliveFrom(s *metric.KeepAliveSample, phase string) *result.ServerKeepAlive {
	return &result.ServerKeepAlive{Phase: phase, Sampled: s.Sampled, Enabled: s.Enabled, Recovered: s.Recovered, Unresolved: s.Unresolved, Error: s.Error}
}

// keepAliveObserved prefers the window-start sample, when workload connections are open
func keepAliveObserved(s0, s1 control.Snap) *result.ServerKeepAlive {
	var fallback *result.ServerKeepAlive
	for _, s := range []struct {
		snap  control.Snap
		phase string
	}{{s0, "window_start"}, {s1, "window_end"}} {
		if s.snap.KeepAlive == nil {
			continue
		}
		out := keepAliveFrom(s.snap.KeepAlive, s.phase)
		if out.Sampled > 0 {
			return out
		}
		if fallback == nil {
			fallback = out
		}
	}
	return fallback
}

// keepAliveSamples is how many probe calls churn spreads over its sampling span
const keepAliveSamples = 3

// keepAliveProbe samples during churn traffic, whose snapshots can fall on
// quiescent boundaries. It runs inside warmup when warmup lasts at least 200ms,
// else inside the measured window, which the record discloses.
type keepAliveProbe struct {
	mu      sync.Mutex
	stopped bool
	running sync.WaitGroup
	timer   *time.Timer
	sample  *result.ServerKeepAlive
}

// start samples at spanStart+span/4, +span/2 and +3span/4 until stopped
func (k *keepAliveProbe) start(ctrl *control.Client, spanStart time.Time, span time.Duration, phase string) {
	gap := span / (keepAliveSamples + 1)
	k.running.Add(1)
	k.timer = time.AfterFunc(time.Until(spanStart.Add(gap)), func() {
		defer k.running.Done()
		for i := range keepAliveSamples {
			if i > 0 {
				time.Sleep(gap)
			}
			k.mu.Lock()
			stopped := k.stopped
			k.mu.Unlock()
			if stopped {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			s, err := ctrl.KeepAlive(ctx)
			cancel()
			if err != nil {
				s.Error = err.Error()
			}
			k.mu.Lock()
			k.add(&s, phase)
			k.mu.Unlock()
		}
	})
}

func (k *keepAliveProbe) add(s *metric.KeepAliveSample, phase string) {
	if k.sample == nil {
		k.sample = &result.ServerKeepAlive{Phase: phase, InWindow: phase == "window"}
	}
	k.sample.Samples++
	k.sample.Sampled += s.Sampled
	k.sample.Enabled += s.Enabled
	k.sample.Recovered += s.Recovered
	k.sample.Unresolved += s.Unresolved
	if s.Error != "" && k.sample.Error == "" {
		k.sample.Error = s.Error
	}
}

// schedule samples inside warmup when it lasts at least 200ms and reports whether it did
func (k *keepAliveProbe) schedule(ctrl *control.Client, warmupStart time.Time, warmup time.Duration) bool {
	if warmup < 200*time.Millisecond {
		return false
	}
	k.start(ctrl, warmupStart, warmup, "warmup")
	return true
}

// merge stops further samples and returns the probe record when it saw sockets,
// else the snapshot one
func (k *keepAliveProbe) merge(snaps *result.ServerKeepAlive) *result.ServerKeepAlive {
	k.mu.Lock()
	k.stopped = true
	k.mu.Unlock()
	if k.timer != nil && k.timer.Stop() {
		k.running.Done()
	}
	k.running.Wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.sample != nil && (k.sample.Sampled > 0 || snaps == nil) {
		return k.sample
	}
	return snaps
}
