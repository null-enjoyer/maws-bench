package main

import (
	"context"
	"fmt"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
)

const (
	// Long churn diagnostics reserve a bounded observation window after clients exit
	cleanupMinDuration = time.Minute
	cleanupWaitTimeout = 5 * time.Second
	cleanupReadTimeout = 2 * time.Second
	cleanupPollPeriod  = 25 * time.Millisecond
)

type cleanupDelta struct {
	FDs            *int   `json:"fds,omitempty"`
	Goroutines     int    `json:"goroutines"`
	HeapInuse      int64  `json:"heap_inuse"`
	HeapObjects    int64  `json:"heap_objects"`
	ResidentBytes  *int64 `json:"resident_bytes,omitempty"`
	ResidentSource string `json:"resident_source,omitempty"`
}

type cleanupObservation struct {
	ElapsedNs int64             `json:"elapsed_ns"`
	Settled   bool              `json:"settled"`
	Resources control.Resources `json:"resources"`
	Delta     *cleanupDelta     `json:"delta_from_cold_baseline,omitempty"`
}

type cleanupOutcome struct {
	LiveDrained   bool               `json:"live_drained"`
	LiveAvailable bool               `json:"live_available"`
	LastLive      int                `json:"last_live"`
	TimedOut      bool               `json:"timed_out"`
	WaitNs        int64              `json:"wait_ns"`
	Reason        string             `json:"reason,omitempty"`
	Baseline      *control.Resources `json:"cold_settled_baseline,omitempty"`
	Settled       *control.Resources `json:"settled,omitempty"`
	Delta         *cleanupDelta      `json:"settled_delta,omitempty"`
}

// observeBaseline samples the fresh server before load starts, including cold pools
func observeBaseline(ctrlAddr string) (control.Resources, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupReadTimeout)
	defer cancel()
	s, err := control.Dial(ctrlAddr).Resources(ctx, true)
	if err != nil {
		return s, fmt.Errorf("cleanup baseline: %w", err)
	}
	if !s.LiveAvailable {
		return s, fmt.Errorf("cleanup baseline: live connection count unavailable")
	}
	if s.Live != 0 {
		return s, fmt.Errorf("cleanup baseline: fresh server has %d live connections", s.Live)
	}
	return s, nil
}

// observeCleanup runs after load workers join and before the server is terminated
func observeCleanup(ctrlAddr string, baseline *control.Resources, emit func(string, any)) (out cleanupOutcome, err error) {
	started := time.Now()
	out.Baseline = baseline
	defer func() {
		if err != nil {
			out.Reason = err.Error()
		}
		emit("cleanup_outcome", out)
	}()
	cl := control.Dial(ctrlAddr)
	ctx, cancel := context.WithTimeout(context.Background(), cleanupWaitTimeout)
	defer cancel()
	snapshots := [...]time.Duration{0, 250 * time.Millisecond, time.Second}
	next := 0
	for ctx.Err() == nil {
		elapsed := time.Since(started)
		if next < len(snapshots) && elapsed >= snapshots[next] {
			s, readErr := cl.Resources(ctx, false)
			if readErr != nil {
				return out, fmt.Errorf("cleanup resources: %w", readErr)
			}
			if err := out.observeLive(s.Live, s.LiveAvailable, time.Since(started)); err != nil {
				return out, err
			}
			emit("cleanup_resources", cleanupObservation{
				ElapsedNs: time.Since(started).Nanoseconds(), Resources: s, Delta: resourceDelta(baseline, s),
			})
			next++
			continue
		}
		if !out.LiveDrained {
			pollCtx, stopPoll := context.WithTimeout(ctx, cleanupReadTimeout)
			s, readErr := cl.Live(pollCtx)
			stopPoll()
			if readErr != nil {
				if ctx.Err() != nil {
					break
				}
				return out, fmt.Errorf("cleanup live count: %w", readErr)
			}
			if err := out.observeLive(s.Live, s.Available, time.Since(started)); err != nil {
				return out, err
			}
		}
		timer := time.NewTimer(cleanupPollPeriod)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	if !out.LiveDrained {
		out.WaitNs = time.Since(started).Nanoseconds()
		out.TimedOut = true
		out.Reason = fmt.Sprintf("live connections did not return to zero within %s (last %d)", cleanupWaitTimeout, out.LastLive)
	}
	// The same collection boundary permits a retained-memory comparison. Pool
	// retention and runtime growth can produce positive deltas without a leak.
	settleCtx, stopSettle := context.WithTimeout(context.Background(), cleanupReadTimeout)
	defer stopSettle()
	s, readErr := cl.Resources(settleCtx, true)
	if readErr != nil {
		return out, fmt.Errorf("cleanup settled resources: %w", readErr)
	}
	out.Settled = &s
	delta := resourceDelta(baseline, s)
	out.Delta = delta
	out.LiveAvailable = s.LiveAvailable
	out.LastLive = s.Live
	if !s.LiveAvailable {
		return out, fmt.Errorf("cleanup live connection count unavailable")
	}
	if s.Live != 0 {
		out.LiveDrained = false
		out.TimedOut = true
		out.Reason = fmt.Sprintf("live connections remain after settle (last %d)", s.Live)
	}
	emit("cleanup_resources", cleanupObservation{
		ElapsedNs: time.Since(started).Nanoseconds(), Settled: true, Resources: s, Delta: delta,
	})
	return out, nil
}

func (o *cleanupOutcome) observeLive(live int, available bool, elapsed time.Duration) error {
	o.LastLive = live
	o.LiveAvailable = available
	if !available {
		return fmt.Errorf("cleanup live connection count unavailable")
	}
	if live == 0 && !o.LiveDrained {
		o.LiveDrained = true
		o.WaitNs = elapsed.Nanoseconds()
	}
	return nil
}

func resourceDelta(base *control.Resources, end control.Resources) *cleanupDelta {
	if base == nil {
		return nil
	}
	d := cleanupDelta{
		Goroutines:  end.Mem.Goroutines - base.Mem.Goroutines,
		HeapInuse:   int64(end.Mem.HeapInuse) - int64(base.Mem.HeapInuse),
		HeapObjects: int64(end.Mem.HeapObjects) - int64(base.Mem.HeapObjects),
	}
	if base.FDsAvailable && end.FDsAvailable {
		fds := end.FDs - base.FDs
		d.FDs = &fds
	}
	if base.RSSOk && end.RSSOk && base.RSSSource == end.RSSSource {
		resident := int64(end.RSS) - int64(base.RSS)
		d.ResidentBytes = &resident
		d.ResidentSource = end.RSSSource
	}
	return &d
}
