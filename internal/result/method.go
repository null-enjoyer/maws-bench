package result

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// EngineMethod records the requested policy. Zero acceptors uses the original
// listener without SO_REUSEPORT. Zero workers follows the server's CPU affinity.
type EngineMethod struct {
	Admission string `json:"admission"`
	Acceptors int    `json:"acceptors"`
	Workers   int    `json:"workers"`
	// Spin is default, disabled or a positive poll-cycle count
	Spin string `json:"spin"`
	// SpinBudget is the budget the linked maws resolved Spin to. Empty is
	// unknown, as in results recorded before the field existed.
	SpinBudget string `json:"spin_budget,omitempty"`
}

// SpinOption maps Spin to EngineOptions.SpinBudget: default 0, disabled -1, or the count
func (m EngineMethod) SpinOption() (int, error) {
	switch m.Spin {
	case "", "default":
		return 0, nil
	case "disabled":
		return -1, nil
	}
	n, err := strconv.Atoi(m.Spin)
	if err != nil || n <= 0 || strconv.Itoa(n) != m.Spin {
		return 0, fmt.Errorf("engine spin %q invalid (want default, disabled or a positive count)", m.Spin)
	}
	return n, nil
}

// ValidAdmission accepts the zero-value HTTP policy used by adapter callers.
func (m EngineMethod) ValidAdmission() bool {
	switch m.Admission {
	case "", "http", "direct":
		return true
	default:
		return false
	}
}

// EngineProvider reports which adapters share the maws Engine configuration.
func EngineProvider(lib string) bool {
	return lib == "maws-engine" || lib == "maws-engine-klauspost"
}

const (
	EchoBaseline      = "baseline"
	EchoSmallBuffered = "small-buffered"
)

// EffectiveEchoClient keeps streaming reads and writes concurrent for large or
// compressed traffic. Every server adapter uses the same eligibility test.
func EffectiveEchoClient(requested string, size int, compress bool) string {
	if requested == EchoSmallBuffered && !compress && size >= 1 && size <= 1024 {
		return EchoSmallBuffered
	}
	return EchoBaseline
}

// Broadcast fan-out methods. Prepared frames a published message once with the
// adapter's own prepared or broadcaster facility, never a WriteMessage fallback.
const (
	BroadcastWriteMessage = "write-message"
	BroadcastPrepared     = "prepared"
)

// BroadcastFanoutSerial writes every subscriber in the publisher's handler.
// "parallel-N" hands each publish to N persistent application workers, each
// owning a disjoint recipient group, with BroadcastFanoutQueueDepth jobs per
// worker queue before the publisher blocks.
const (
	BroadcastFanoutSerial     = "serial"
	BroadcastFanoutQueueDepth = 16
)

// BroadcastFanoutWorkers returns 0 for serial and N for parallel-N with N >= 2
func BroadcastFanoutWorkers(fanout string) (int, error) {
	if fanout == BroadcastFanoutSerial {
		return 0, nil
	}
	if n, ok := strings.CutPrefix(fanout, "parallel-"); ok {
		if workers, err := strconv.Atoi(n); err == nil && workers >= 2 && workers <= 1024 && strconv.Itoa(workers) == n {
			return workers, nil
		}
	}
	return 0, fmt.Errorf("broadcast fan-out %q invalid (want serial or parallel-N, 2 <= N <= 1024)", fanout)
}

// Broadcast probes are non-subscriber connections that send a small text
// message on a fixed schedule and time its echo while the fan-out runs
const (
	BroadcastProbeInterval = 10 * time.Millisecond
	BroadcastProbeBytes    = 64
	MaxBroadcastProbes     = 1024
)

// Churn timing policies are separate measurement methods, never pooled.
const (
	ChurnAdmissionWindow = "admission-window"
	ChurnReadyWorkers    = "ready-workers"
)

// ChurnMethod records effective settings. Historical omissions stay unknown:
// nil durations differ from a recorded zero warmup; version 0/timing "" are unknown.
type ChurnMethod struct {
	Version    int    `json:"version"`
	Timing     string `json:"timing"`
	Client     string `json:"client"`
	WarmupNs   *int64 `json:"warmup_ns"`
	DurationNs *int64 `json:"duration_ns"`
}

func (m *ChurnMethod) Complete() bool {
	return m != nil && m.Version > 0 && (m.Timing == ChurnAdmissionWindow || m.Timing == ChurnReadyWorkers) &&
		m.Client != "" && m.WarmupNs != nil && *m.WarmupNs >= 0 && m.DurationNs != nil && *m.DurationNs > 0
}

// PlacementExplicit applies each CPU list to its own child before exec.
const PlacementExplicit = "explicit-physical-cores-v1"

// Placement records requested per-process CPU affinity and GOMAXPROCS. Nil means
// the children inherited the orchestrator's affinity and environment.
type Placement struct {
	Policy           string `json:"policy"`
	ServerCPUs       string `json:"server_cpus"`
	LoadCPUs         string `json:"load_cpus"`
	ServerGOMAXPROCS int    `json:"server_gomaxprocs"`
	LoadGOMAXPROCS   int    `json:"load_gomaxprocs"`
}

// Server TCP keepalive policies for accepted workload sockets. Idle cells keep
// IdleTCPKeepAliveDisabled instead.
const (
	// KeepAliveAdapterDefault leaves each adapter's own accept behavior: Go's
	// 15 s default for net.Listener adapters, off for fib's native accept
	KeepAliveAdapterDefault = "adapter-default"
	// KeepAliveDisabled makes no keepalive setsockopt and leaves SO_KEEPALIVE off
	KeepAliveDisabled = "disabled"
	// KeepAliveEnabled15s sets SO_KEEPALIVE with idle 15 s, interval 15 s, count 9
	KeepAliveEnabled15s = "enabled-15s"
)

// ValidServerKeepAlive accepts the recorded server keepalive policies
func ValidServerKeepAlive(policy string) bool {
	switch policy {
	case KeepAliveAdapterDefault, KeepAliveDisabled, KeepAliveEnabled15s:
		return true
	}
	return false
}

// ServerKeepAlive records the adapter's effective policy and a bounded sample of
// accepted sockets, read as in metric.KeepAliveSample. Sampled zero means the
// policy was not observed.
type ServerKeepAlive struct {
	Effective string `json:"effective"`
	// Phase is when the sample was taken: window_start, window_end, warmup or window
	Phase      string `json:"phase,omitempty"`
	Sampled    int    `json:"sampled"`
	Enabled    int    `json:"enabled"`
	Recovered  int    `json:"recovered,omitempty"`
	Unresolved int    `json:"unresolved,omitempty"`
	Error      string `json:"error,omitempty"`
	// Samples counts probe calls merged into this record
	Samples int `json:"samples,omitempty"`
	// InWindow marks a probe that ran inside the measured window
	InWindow bool `json:"in_window,omitempty"`
	// Verified is "verified" when resolved sockets matched the policy, or
	// "unobserved" when none resolved or the sampler failed. Unobserved cells are
	// flagged in asymmetry, not failed.
	Verified string `json:"verified,omitempty"`
}
