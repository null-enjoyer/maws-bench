// Package workload defines the load-generating benchmark drivers
package workload

import (
	"fmt"
	"sort"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// Archetype is the server-side shape a workload requires (which Serve* the adapter runs)
type Archetype int

// ArchEcho, ArchBroadcast, and ArchIdle are the server-side archetypes a driver
// can require
const (
	ArchEcho      Archetype = iota // echo server: reply with each received message
	ArchBroadcast                  // broadcast hub: fan each message out to all peers
	ArchIdle                       // idle server: hold connections open, no traffic
)

func (a Archetype) String() string {
	switch a {
	case ArchBroadcast:
		return "broadcast"
	case ArchIdle:
		return "idle"
	default:
		return "echo"
	}
}

// Params is the per-run configuration handed to a Driver
type Params struct {
	ChurnTiming  string            // --churn-timing; empty preserves admission-window
	EchoClient   string            // echo loop selected by --echo-client
	Payload      payload.Kind      // payload content kind
	Size         int               // payload size in bytes
	Conns        int               // concurrent connections (meaning is driver-specific)
	Rate         int               // offered message rate per second (driver-specific)
	Compress     bool              // enable permessage-deflate
	Duration     time.Duration     // measurement window length
	Warmup       time.Duration     // pre-measurement warmup period
	TargetConns  int               // desired connection count (idle workload)
	Pacing       string            // open-loop arrival pattern: PacingSpread (default) or PacingBatch
	Probes       int               // broadcast: non-subscriber echo probe connections
	ObservePhase func(Phase) error // optional process-level diagnostics outside message paths
}

// Phase identifies a workload boundary used by external diagnostics
type Phase string

// PhaseMeasureStart, PhaseMeasureEnd, PhaseDrain, and PhaseTeardown delimit workload phases
const (
	PhaseMeasureStart Phase = "measure_start"
	PhaseMeasureEnd   Phase = "measure_end"
	PhaseDrain        Phase = "drain"
	PhaseTeardown     Phase = "teardown"
)

func (p Params) observePhase(phase Phase) error {
	if p.ObservePhase != nil {
		return p.ObservePhase(phase)
	}
	return nil
}

// Pacing modes for open-loop workloads: how per-connection senders are scheduled across each send interval
const (
	// PacingSpread staggers connections evenly across one interval (open-loop default)
	PacingSpread = "spread"
	// PacingBatch phase-locks every connection to the same grid for thundering-herd bursts
	PacingBatch = "batch"
)

// NormalizePacing maps a raw pacing string to a canonical mode, defaulting to PacingSpread
func NormalizePacing(s string) string {
	if s == PacingBatch {
		return PacingBatch
	}
	return PacingSpread
}

// ValidPacing reports whether s is a recognised pacing mode (empty means the default)
func ValidPacing(s string) bool {
	return s == "" || s == PacingSpread || s == PacingBatch
}

// Driver runs one workload against a server and returns its measurement
type Driver interface {
	Kind() string         // registry key / workload label
	Archetype() Archetype // server archetype this driver needs
	Run(wsURL string, ctrl *control.Client, p Params) (result.Result, error)
}

// registry holds drivers by kind, populated from each driver file's init
var registry = map[string]Driver{}

// Register adds a driver to the registry, panicking on a duplicate kind
func Register(d Driver) {
	k := d.Kind()
	if _, dup := registry[k]; dup {
		panic("workload: duplicate " + k)
	}
	registry[k] = d
}

// Get returns the registered driver for key, or an error listing valid keys
func Get(key string) (Driver, error) {
	d, ok := registry[key]
	if !ok {
		return nil, fmt.Errorf("unknown --workload %q; valid: %v", key, Keys())
	}
	return d, nil
}

// Keys returns the registered driver kinds in sorted order
func Keys() []string {
	ks := make([]string, 0, len(registry))
	for k := range registry {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// mbPerSec returns payload throughput in decimal MB/s (ops*size bytes over the window)
func mbPerSec(ops int64, size int, window time.Duration) float64 {
	if window <= 0 {
		return 0
	}
	return float64(ops) * float64(size) / window.Seconds() / 1e6
}
