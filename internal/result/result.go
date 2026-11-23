// Package result defines the on-disk JSON schema for one benchmark measurement (raw.jsonl)
package result

import (
	"time"

	"github.com/null-enjoyer/maws-bench/internal/cpuset"
	"github.com/null-enjoyer/maws-bench/internal/metric"
)

// Status classifies the outcome of a single benchmark run
type Status string

// Status values for a single benchmark run
const (
	OK          Status = "ok"           // ran and produced a valid server-bound measurement
	Skip        Status = "skip"         // not applicable to this lib/config, intentionally not run
	Fail        Status = "fail"         // ran but errored or produced no usable data
	ClientBound Status = "client_bound" // load generator could not keep up, not a server result
	// ServerSaturated marks a run where the server could not keep up; its percentiles measure queue depth and are never ranked
	ServerSaturated Status = "server_saturated"
)

// MaxEchoLossFraction is the in-window echo-loss threshold above which a rep is ServerSaturated and dropped from ranking
const MaxEchoLossFraction = 0.001 // 0.1%

// IdleAccounting records the requested, established and observed idle population
type IdleAccounting struct {
	Requested       int           `json:"requested"`
	Established     int           `json:"established"`
	Live            int           `json:"live"`
	ReachedLive     bool          `json:"reached_live"`
	LiveUnavailable bool          `json:"live_unavailable,omitempty"`
	DialFailures    int64         `json:"dial_failures"`
	ErrorSamples    []ErrorSample `json:"error_samples,omitempty"`
}

// BroadcastAccounting separates publish-window deliveries from the bounded drain
type BroadcastAccounting struct {
	JournalBytes           int64         `json:"journal_bytes,omitempty"`
	JournalLimitBytes      int64         `json:"journal_limit_bytes,omitempty"`
	JournalOverflows       int64         `json:"journal_overflows,omitempty"`
	EffectiveRate          int           `json:"effective_rate"`
	ScheduledPublishes     int64         `json:"scheduled_publishes,omitempty"`
	MaxPublishLagNs        int64         `json:"max_publish_lag_ns,omitempty"`
	Published              int64         `json:"published"`
	ExpectedDeliveries     int64         `json:"expected_deliveries"`
	DeliveredInWindow      int64         `json:"delivered_in_window"`
	DeliveredDuringDrain   int64         `json:"delivered_during_drain"`
	DrainDurationNs        int64         `json:"drain_duration_ns"`
	DrainStop              string        `json:"drain_stop"`
	SubscriberReadErrors   int64         `json:"subscriber_read_errors"`
	SubscriberDialFailures int64         `json:"subscriber_dial_failures"`
	PublisherDialFailures  int64         `json:"publisher_dial_failures"`
	PublisherWriteErrors   int64         `json:"publisher_write_errors"`
	InvalidDeliveries      int64         `json:"invalid_deliveries"`
	IncompleteSubscribers  int           `json:"incomplete_subscribers"`
	ErrorSamples           []ErrorSample `json:"error_samples,omitempty"`

	// Per-subscriber accounting of in-window publishes. Duplicates and
	// reordered deliveries are also counted in InvalidDeliveries. Lost sums
	// each subscriber's shortfall from Published.
	DuplicateDeliveries   int64 `json:"duplicate_deliveries"`
	ReorderedDeliveries   int64 `json:"reordered_deliveries"`
	LostDeliveries        int64 `json:"lost_deliveries"`
	MinSubscriberReceived int64 `json:"min_subscriber_received"`
	MaxSubscriberReceived int64 `json:"max_subscriber_received"`

	// ServerFanout is the parallel fan-out workers' cumulative counters since
	// server start, warmup included, sampled after the drain; nil for serial
	// fan-out
	ServerFanout *metric.FanoutStats    `json:"server_fanout,omitempty"`
	Probe        *BroadcastProbeResults `json:"probe,omitempty"`
}

// BroadcastProbeResults times non-subscriber echoes during the fan-out. A sent
// tick scores from its send to its echo. A tick that falls while an echo is
// outstanding is skipped, not sent late, and scores from its scheduled time to
// that echo, so every in-window tick is one sample.
type BroadcastProbeResults struct {
	Conns      int   `json:"conns"`
	IntervalNs int64 `json:"interval_ns"`
	Size       int   `json:"size"`
	Sent       int64 `json:"sent"`    // probes sent inside the measured window
	Echoed     int64 `json:"echoed"`  // their echoes, including those after the window
	Skipped    int64 `json:"skipped"` // in-window ticks skipped while an echo was outstanding
	Samples    int64 `json:"samples"` // latency samples: echoed plus skipped
	Stray      int64 `json:"stray"`   // messages a probe received that were not its echo
	Errors     int64 `json:"errors"`
	P50        int64 `json:"p50_ns"`
	P99        int64 `json:"p99_ns"`
	P999       int64 `json:"p999_ns"`
	Max        int64 `json:"max_ns"`
	Mean       int64 `json:"mean_ns"`
}

// ExceedsDrainBudget permits one final fan-out and one publish period plus scheduling slack
func (a BroadcastAccounting) ExceedsDrainBudget(subscribers int) bool {
	if a.EffectiveRate <= 0 || subscribers <= 0 {
		return false
	}
	period := time.Second / time.Duration(a.EffectiveRate)
	return a.DeliveredDuringDrain > int64(subscribers) || time.Duration(a.DrainDurationNs) > period+100*time.Millisecond
}

// LatencyAccounting records the exact send schedule and unique validated echoes
type LatencyAccounting struct {
	ScheduleVersion   int   `json:"schedule_version,omitempty"`
	StartedAtNs       int64 `json:"schedule_started_at_ns,omitempty"`
	IntervalNs        int64 `json:"interval_ns,omitempty"`
	WarmupNs          int64 `json:"warmup_ns,omitempty"`
	WindowNs          int64 `json:"window_ns,omitempty"`
	SendGraceNs       int64 `json:"send_grace_ns,omitempty"`
	DrainCapNs        int64 `json:"drain_cap_ns,omitempty"`
	BurstMessages     int   `json:"burst_messages,omitempty"`
	BurstBytes        int64 `json:"burst_bytes,omitempty"`
	JournalBytes      int64 `json:"journal_bytes,omitempty"`
	JournalLimitBytes int64 `json:"journal_limit_bytes,omitempty"`
	Planned           int64 `json:"planned_writes,omitempty"`
	Started           int64 `json:"started_writes,omitempty"`
	Written           int64 `json:"written,omitempty"`
	Received          int64 `json:"received,omitempty"`
	Missed            int64 `json:"missed_writes,omitempty"`
	MissingEchoes     int64 `json:"missing_echoes,omitempty"`
	Late              int64 `json:"late_writes,omitempty"`
	MaxSendLagNs      int64 `json:"max_send_lag_ns,omitempty"`
	InvalidEchoes     int64 `json:"invalid_echoes,omitempty"`
	DuplicateEchoes   int64 `json:"duplicate_echoes,omitempty"`

	DialFailures  int64         `json:"dial_failures"`
	ReadFailures  int64         `json:"read_failures"`
	WriteFailures int64         `json:"write_failures"`
	ErrorSamples  []ErrorSample `json:"error_samples,omitempty"`
}

// ChurnAccounting attributes completed-cycle failures by phase
type ChurnAccounting struct {
	// Version 1 splits the same admission cohort into completion outcomes.
	Version               int    `json:"version,omitempty"`
	CompletedInWindow     int64  `json:"completed_in_window"`
	CompletedDuringDrain  int64  `json:"completed_during_drain"`
	Canceled              int64  `json:"canceled"`
	AdmissionStartNs      int64  `json:"admission_start_ns,omitempty"`
	AdmissionEndNs        int64  `json:"admission_end_ns,omitempty"`
	JoinedAtNs            int64  `json:"joined_at_ns,omitempty"`
	ResourceStartBeforeNs int64  `json:"resource_start_before_ns,omitempty"`
	ResourceStartAfterNs  int64  `json:"resource_start_after_ns,omitempty"`
	ResourceEndBeforeNs   int64  `json:"resource_end_before_ns,omitempty"`
	ResourceEndAfterNs    int64  `json:"resource_end_after_ns,omitempty"`
	ResourceInterval      string `json:"resource_interval,omitempty"`
	ResourceOps           int64  `json:"resource_ops"`

	Attempts      int64         `json:"attempts"`
	DialFailures  int64         `json:"dial_failures"`
	WriteFailures int64         `json:"write_failures"`
	ReadFailures  int64         `json:"read_failures"`
	EchoFailures  int64         `json:"echo_failures"`
	ErrorSamples  []ErrorSample `json:"error_samples,omitempty"`
}

// ErrorSample is a bounded example of an observed workload failure
type ErrorSample struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
}

// DeflateSettings identifies a codec and its outbound compression policy.
// Inbound names a library's own inbound decoder. Empty means Codec decodes
// inbound messages too, as in every record that predates the field.
type DeflateSettings struct {
	Codec            string `json:"codec"`
	Version          string `json:"version"`
	Level            int    `json:"level"`
	ThresholdBytes   int    `json:"threshold_bytes"`
	WindowBits       int    `json:"window_bits"`
	ContextTakeover  bool   `json:"context_takeover"`
	SkipIfNotSmaller bool   `json:"skip_if_not_smaller"`
	Inbound          string `json:"inbound,omitempty"`
}

// CompressionProfile records the configured server and load-client codecs
type CompressionProfile struct {
	Server        DeflateSettings `json:"server"`
	Client        DeflateSettings `json:"client"`
	ClientLibrary string          `json:"client_library"`
}

// ChurnErrorSample retains the churn sample name for existing readers
type ChurnErrorSample = ErrorSample

// LatencyMethod separates measurements with different timing, client or placement contracts.
// A nil method preserves the identity of historical records with unknown settings.
type LatencyMethod struct {
	Version          int    `json:"version"`
	WarmupNs         int64  `json:"warmup_ns"`
	DurationNs       int64  `json:"duration_ns"`
	Client           string `json:"client"`
	ReadBufferBytes  int    `json:"read_buffer_bytes"`
	WriteBufferBytes int    `json:"write_buffer_bytes"`
	ReadLimitBytes   int64  `json:"read_limit_bytes"`
	PinPolicy        string `json:"pin_policy"`
}

// IdleTCPKeepAliveDisabled identifies idle runs with keepalive disabled on both workload endpoints
const IdleTCPKeepAliveDisabled = "disabled-both-endpoints"

// Cell identifies one benchmark configuration - a single point in the test matrix
type Cell struct {
	ChurnMethod          *ChurnMethod        `json:"churn_method,omitempty"`
	Engine               *EngineMethod       `json:"engine,omitempty"`
	EchoClient           string              `json:"echo_client,omitempty"` // effective loop after size and compression selection
	EchoLoadLibrary      string              `json:"echo_load_library,omitempty"`
	BroadcastMethod      string              `json:"broadcast_method,omitempty"`       // broadcast fan-out method; empty when unrecorded
	BroadcastFacility    string              `json:"broadcast_facility,omitempty"`     // adapter facility behind a prepared broadcast
	BroadcastParallel    bool                `json:"broadcast_parallel,omitempty"`     // the prepared facility writes subscribers in parallel
	BroadcastFanout      string              `json:"broadcast_fanout,omitempty"`       // serial or parallel-N application workers; empty when unrecorded
	BroadcastFanoutQueue int                 `json:"broadcast_fanout_queue,omitempty"` // jobs per parallel worker queue before the publisher blocks
	BroadcastProbes      int                 `json:"broadcast_probes,omitempty"`       // non-subscriber echo probe connections; 0 runs none
	LegacyMethod         string              `json:"legacy_method,omitempty"`          // recovered from an archived prototype run
	IdleTCPKeepAlive     string              `json:"idle_tcp_keepalive,omitempty"`     // empty when the transport policy was not recorded
	ServerTCPKeepAlive   string              `json:"server_tcp_keepalive,omitempty"`   // non-idle server accept policy; empty when unrecorded
	LatencyMethod        *LatencyMethod      `json:"latency_method,omitempty"`
	Lib                  string              `json:"lib"`                   // server adapter under test (maws, gorilla, ...)
	Workload             string              `json:"workload"`              // driver kind (echo, broadcast, ...)
	Payload              string              `json:"payload"`               // payload content kind
	Size                 int                 `json:"size"`                  // payload size in bytes
	Conns                int                 `json:"conns"`                 // number of concurrent connections
	Rate                 int                 `json:"rate"`                  // offered message rate (per second), workload-dependent
	Compress             bool                `json:"compress"`              // whether permessage-deflate is enabled
	Pacing               string              `json:"pacing,omitempty"`      // open-loop arrival pattern (latency): "spread" (default) or "batch"; empty for workloads without pacing
	Pinned               bool                `json:"pinned,omitempty"`      // serve/load CPU-pinned to disjoint physical-core groups; in the cell key so pinned never merges with unpinned
	Compression          *CompressionProfile `json:"compression,omitempty"` // nil when codec provenance is unavailable
	Placement            *Placement          `json:"placement,omitempty"`   // nil when children inherited the orchestrator's CPUs
}

// Result is one measured benchmark run for a Cell
type Result struct {
	ServerRuntime     *cpuset.RuntimeInfo `json:"server_runtime,omitempty"`
	KeepAliveObserved *ServerKeepAlive    `json:"server_keepalive,omitempty"`
	LoadRuntime       *cpuset.RuntimeInfo `json:"load_runtime,omitempty"`
	Cell              `json:",inline"`    // configuration that produced this result
	Rep               int                 `json:"rep"`              // repetition index within the cell
	Status            Status              `json:"status"`           // run outcome
	Reason            string              `json:"reason,omitempty"` // human-readable explanation for non-OK status

	// StartedAtNs is the orchestrator's wall clock (UnixNano) at rep start, on every row
	StartedAtNs int64 `json:"started_at_ns"`

	Ops        int64   `json:"ops"`          // primary operation count (round-trips, deliveries, completed churn cycles)
	DurationNs int64   `json:"duration_ns"`  // measured window length in nanoseconds
	MBPerSec   float64 `json:"mb_per_sec"`   // payload throughput in decimal MB/s
	MsgsPerSec float64 `json:"msgs_per_sec"` // operations per second

	P50     int64 `json:"p50_ns"`  // 50th percentile latency (ns); latency workload: client-observed application RTT (WriteMessage start to ReadMessage return)
	P90     int64 `json:"p90_ns"`  // 90th percentile latency (ns)
	P99     int64 `json:"p99_ns"`  // 99th percentile latency (ns); latency workload: client-observed application RTT
	P999    int64 `json:"p999_ns"` // 99.9th percentile latency (ns)
	MaxLat  int64 `json:"max_ns"`  // maximum observed latency (ns)
	MeanLat int64 `json:"mean_ns"` // mean latency (ns)

	// Latency workload: intended-send-to-receive percentiles, including send-grid lag
	E2EP50  int64 `json:"e2e_p50_ns,omitempty"`  // end-to-end p50 (intended->receive)
	E2EP99  int64 `json:"e2e_p99_ns,omitempty"`  // end-to-end p99 (intended->receive)
	E2EP999 int64 `json:"e2e_p999_ns,omitempty"` // end-to-end p999 (intended->receive)

	// SendLagP99 is the latency workload's p99 send-grid lag (actual-send - intended grid), a generator-health figure
	SendLagP99 int64 `json:"send_lag_p99_ns,omitempty"`

	// EchoLossFrac (latency only): fraction of in-window sends whose echo never arrived; above the gate it marks ServerSaturated
	EchoLossFrac float64 `json:"echo_loss_frac,omitempty"`

	BytesPerOp  float64 `json:"b_per_op"`             // server bytes allocated per op
	AllocsPerOp float64 `json:"allocs_per_op"`        // server allocations per op
	Goroutines  int     `json:"goroutines"`           // server goroutine count at end of run
	GCPauseP99  float64 `json:"gc_pause_p99_ns"`      // server p99 GC pause (ns)
	RSSStart    uint64  `json:"rss_start"`            // server RSS before the run (bytes)
	RSSEnd      uint64  `json:"rss_end"`              // server RSS after the run (bytes)
	RSSSource   string  `json:"rss_source,omitempty"` // how RSS was read (smaps_rollup.Pss, status.VmRSS)

	// Server GC and heap over the measured window. Nil means not recorded
	// (results from before these fields, or a snapshot without memory stats).
	ServerGCs    *int64  `json:"server_gcs,omitempty"`     // GC cycles completed between the window's snapshots
	HeapInuseEnd *uint64 `json:"heap_inuse_end,omitempty"` // in-use heap span bytes at window end
	HeapAllocEnd *uint64 `json:"heap_alloc_end,omitempty"` // allocated heap object bytes at window end
	HeapGoalEnd  *uint64 `json:"heap_goal_end,omitempty"`  // next GC heap goal at window end

	IdleConns         int      `json:"idle_conns,omitempty"`           // connections initially established (idle workload)
	BytesPerConn      float64  `json:"bytes_per_conn,omitempty"`       // RSS delta per idle connection (bytes)
	StackInusePerConn *float64 `json:"stack_inuse_per_conn,omitempty"` // nil in reports without stack measurements
	HeapInusePerConn  float64  `json:"heap_inuse_per_conn,omitempty"`  // heap-in-use delta per idle connection (bytes)
	GoroutinesPerConn float64  `json:"goroutines_per_conn,omitempty"`  // goroutine delta per idle connection
	MaxConnsReached   int      `json:"max_conns_reached,omitempty"`    // connections actually reached when below target

	NegotiatedExt    string  `json:"negotiated_ext,omitempty"`    // Sec-WebSocket-Extensions value seen by the client
	CompressionRatio float64 `json:"compression_ratio,omitempty"` // logical bytes / on-wire bytes

	// Churn only: Fails counts failed cycles; SlowHandshakes counts scored successful cycles >= 500ms
	Fails          int64 `json:"fails,omitempty"`
	SlowHandshakes int64 `json:"slow_handshakes,omitempty"`

	// Nil accounting means observations were unavailable or not applicable
	Idle      *IdleAccounting      `json:"idle,omitempty"`
	Broadcast *BroadcastAccounting `json:"broadcast,omitempty"`
	Latency   *LatencyAccounting   `json:"latency,omitempty"`
	Churn     *ChurnAccounting     `json:"churn,omitempty"`

	Asymmetry []string `json:"asymmetry,omitempty"` // disclosed methodology caveats affecting fairness
	EnvHash   string   `json:"env_hash,omitempty"`  // hash of the environment manifest
}
