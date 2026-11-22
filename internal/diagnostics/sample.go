package diagnostics

import "time"

// Process identifies one benchmark child
type Process struct {
	Role string `json:"role"`
	PID  int    `json:"pid"`
}

// ReadError distinguishes unavailable observations from measured zeros
type ReadError struct {
	Source string `json:"source"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

// HostSample contains host-wide monotonic counters and current gauges
type HostSample struct {
	Counters map[string]uint64 `json:"counters"`
	Gauges   map[string]uint64 `json:"gauges"`
	// CPUTicks holds /proc/stat "cpu" and "cpuN" ticks in CPUTickFields order.
	// They are host-wide, include softirq and every process, and belong to no child.
	CPUTicks map[string][]uint64 `json:"cpu_ticks,omitempty"`
}

// CPUTickFields names the CPUTicks columns
var CPUTickFields = []string{"user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal"}

// ProcessSample anchors metrics to the child's first observed start time
type ProcessSample struct {
	AllowedCPUs        string  `json:"allowed_cpus,omitempty"`
	Role               string  `json:"role"`
	PID                int     `json:"pid"`
	Status             string  `json:"status"`
	KernelState        string  `json:"kernel_state,omitempty"`
	KernelFlags        *uint64 `json:"kernel_flags,omitempty"`
	Exiting            bool    `json:"exiting,omitempty"`
	PIDStartTicks      uint64  `json:"pid_start_ticks"`
	ObservedStartTicks *uint64 `json:"observed_start_ticks,omitempty"`
	UserTicks          *uint64 `json:"user_ticks,omitempty"`
	SystemTicks        *uint64 `json:"system_ticks,omitempty"`
	RSSBytes           *uint64 `json:"rss_bytes,omitempty"`
	MinorFaults        *uint64 `json:"minor_faults,omitempty"`
	MajorFaults        *uint64 `json:"major_faults,omitempty"`
	Threads            *uint64 `json:"threads,omitempty"`
	SwapBytes          *uint64 `json:"swap_bytes,omitempty"`
	FDCount            *uint64 `json:"fd_count,omitempty"`
}

// Sample is a single external observation with its collection cost
type Sample struct {
	Timestamp    time.Time       `json:"timestamp"`
	ElapsedNS    int64           `json:"elapsed_ns"`
	CollectionNS int64           `json:"collection_ns"`
	Host         HostSample      `json:"host"`
	Processes    []ProcessSample `json:"processes,omitempty"`
	Errors       []ReadError     `json:"errors,omitempty"`
	Unsupported  bool            `json:"unsupported,omitempty"`
}

// CounterDelta represents a measured increase, a reset, or an unavailable value
type CounterDelta struct {
	Value  *uint64 `json:"value,omitempty"`
	Status string  `json:"status"`
}

// HostDelta compares available counters without interpreting resets as increases
func HostDelta(before, after HostSample) map[string]CounterDelta {
	out := make(map[string]CounterDelta, len(before.Counters)+len(after.Counters))
	for name, end := range after.Counters {
		start, ok := before.Counters[name]
		switch {
		case !ok:
			out[name] = CounterDelta{Status: "missing"}
		case end < start:
			out[name] = CounterDelta{Status: "reset"}
		default:
			delta := end - start
			out[name] = CounterDelta{Value: &delta, Status: "ok"}
		}
	}
	for name := range before.Counters {
		if _, ok := after.Counters[name]; !ok {
			out[name] = CounterDelta{Status: "missing"}
		}
	}
	return out
}

type processIdentity struct {
	pid   int
	start uint64
	known bool
}

// Sampler owns process identities for the currently observed children
type Sampler struct {
	started    time.Time
	procRoot   string
	identities map[string]processIdentity
}

// NewSampler begins a monotonic observation timeline
func NewSampler() *Sampler {
	return &Sampler{started: time.Now(), procRoot: "/proc", identities: make(map[string]processIdentity)}
}
