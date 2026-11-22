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

// keepAliveProbe samples once during churn traffic, whose snapshots can fall
// on quiescent boundaries. It runs mid-warmup when there is one, else mid-window.
type keepAliveProbe struct {
	once   sync.Once
	mu     sync.Mutex
	sample *result.ServerKeepAlive
}

func (k *keepAliveProbe) at(ctrl *control.Client, when time.Time, phase string) *time.Timer {
	return time.AfterFunc(time.Until(when), func() {
		k.once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			s, err := ctrl.KeepAlive(ctx)
			if err != nil {
				s.Error = err.Error()
			}
			k.mu.Lock()
			k.sample = keepAliveFrom(&s, phase)
			k.mu.Unlock()
		})
	})
}

// schedule picks the warmup midpoint when warmup lasts at least 200ms
func (k *keepAliveProbe) schedule(ctrl *control.Client, warmupStart time.Time, warmup, duration time.Duration) *time.Timer {
	if warmup >= 200*time.Millisecond {
		return k.at(ctrl, warmupStart.Add(warmup/2), "warmup")
	}
	return k.at(ctrl, warmupStart.Add(warmup+duration/2), "window")
}

// merge returns the in-traffic sample when it saw sockets, else the snapshot one
func (k *keepAliveProbe) merge(timer *time.Timer, snaps *result.ServerKeepAlive) *result.ServerKeepAlive {
	timer.Stop()
	k.once.Do(func() {})
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.sample != nil && (k.sample.Sampled > 0 || snaps == nil) {
		return k.sample
	}
	return snaps
}
