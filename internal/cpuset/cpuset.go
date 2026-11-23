// Package cpuset records CPU placement without changing process affinity
package cpuset

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// Placement keeps all available SMT siblings of a physical core in the same role
type Placement struct {
	Policy        string `json:"policy"`
	Allowed       string `json:"allowed_cpus,omitempty"`
	Serve         string `json:"serve_cpus,omitempty"`
	Load          string `json:"load_cpus,omitempty"`
	PhysicalCores int    `json:"physical_cores,omitempty"`
	Unavailable   string `json:"unavailable,omitempty"`
}

// RuntimeInfo describes a child process after affinity has taken effect
type RuntimeInfo struct {
	NumCPU        int    `json:"num_cpu"`
	GOMAXPROCS    int    `json:"gomaxprocs"`
	AllowedCPUs   string `json:"allowed_cpus,omitempty"`
	AffinityError string `json:"affinity_error,omitempty"`
	EngineShards  int    `json:"engine_shards,omitempty"`
	// Engine holds the settings the maws Engine adapter passed to NewEngine
	Engine *EngineRuntime `json:"engine,omitempty"`
}

// EngineRuntime records the Engine settings the server adapter passed to maws
type EngineRuntime struct {
	Admission  string `json:"admission"`
	Listeners  int    `json:"listeners"`
	ReusePort  bool   `json:"reuseport"`
	Workers    int    `json:"workers"`
	SpinOption int    `json:"spin_option"` // EngineOptions.SpinBudget as passed; 0 selects the library default
	// SpinBudget is the budget the Engine resolved SpinOption to; empty when unreadable
	SpinBudget string `json:"spin_budget,omitempty"`
}

// Current reads runtime and leader-thread affinity in the calling process
func Current() RuntimeInfo {
	info := RuntimeInfo{NumCPU: runtime.NumCPU(), GOMAXPROCS: runtime.GOMAXPROCS(0)}
	allowed, err := Allowed()
	if err != nil {
		info.AffinityError = err.Error()
	} else {
		info.AllowedCPUs = allowed
	}
	return info
}

// Parse expands a Linux CPU list into sorted unique IDs with a bounded allocation
func Parse(list string) ([]int, error) {
	var cpus []int
	for _, part := range strings.Split(strings.TrimSpace(list), ",") {
		loText, hiText, rangeFound := strings.Cut(part, "-")
		lo, err := strconv.Atoi(loText)
		if err != nil || lo < 0 || lo >= 1<<20 {
			return nil, fmt.Errorf("invalid CPU list %q", list)
		}
		hi := lo
		if rangeFound {
			hi, err = strconv.Atoi(hiText)
		}
		if err != nil || hi < lo || hi >= 1<<20 || len(cpus)+hi-lo+1 > 1<<20 {
			return nil, fmt.Errorf("invalid CPU list %q", list)
		}
		for cpu := lo; cpu <= hi; cpu++ {
			cpus = append(cpus, cpu)
		}
	}
	slices.Sort(cpus)
	return slices.Compact(cpus), nil
}

// Format returns a canonical compact CPU list
func Format(cpus []int) string {
	var ranges []string
	for i := 0; i < len(cpus); i++ {
		lo := cpus[i]
		for i+1 < len(cpus) && cpus[i+1] == cpus[i]+1 {
			i++
		}
		part := strconv.Itoa(lo)
		if cpus[i] != lo {
			part += "-" + strconv.Itoa(cpus[i])
		}
		ranges = append(ranges, part)
	}
	return strings.Join(ranges, ",")
}

// FromStatus reads the affinity list recorded for the observed Linux thread
func FromStatus(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		if value, found := strings.CutPrefix(line, "Cpus_allowed_list:"); found {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
