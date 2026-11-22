package workload

import (
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// keepAliveObserved prefers the window-start sample, when workload connections are open
func keepAliveObserved(snaps ...control.Snap) *result.ServerKeepAlive {
	var fallback *result.ServerKeepAlive
	for _, s := range snaps {
		if s.KeepAlive == nil {
			continue
		}
		out := &result.ServerKeepAlive{Sampled: s.KeepAlive.Sampled, Enabled: s.KeepAlive.Enabled, Error: s.KeepAlive.Error}
		if out.Sampled > 0 {
			return out
		}
		if fallback == nil {
			fallback = out
		}
	}
	return fallback
}
