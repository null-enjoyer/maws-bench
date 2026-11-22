//go:build !linux

package diagnostics

import "time"

// ClockTicksPerSecond marks Linux CPU tick conversion unavailable elsewhere
func ClockTicksPerSecond() (uint64, bool) {
	return 0, false
}

// Sample marks proc observations unsupported on other operating systems
func (s *Sampler) Sample(processes []Process, _ bool) Sample {
	started := time.Now()
	out := Sample{
		Timestamp: started.UTC(), ElapsedNS: started.Sub(s.started).Nanoseconds(),
		Host:        HostSample{Counters: make(map[string]uint64), Gauges: make(map[string]uint64)},
		Unsupported: true,
		Errors:      []ReadError{{Source: "/proc", Status: "unsupported", Error: "external proc diagnostics require linux"}},
		Processes:   make([]ProcessSample, 0, len(processes)),
	}
	for _, process := range processes {
		out.Processes = append(out.Processes, ProcessSample{Role: process.Role, PID: process.PID, Status: "unsupported"})
	}
	out.CollectionNS = time.Since(started).Nanoseconds()
	return out
}

// KernelCPUAccounting is unavailable outside Linux
func KernelCPUAccounting() map[string]string {
	return map[string]string{"error": "kernel CPU accounting requires linux"}
}
