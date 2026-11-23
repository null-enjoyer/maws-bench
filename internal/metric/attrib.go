// Package metric samples runtime memory/GC stats and RSS, attributes per-op allocations, and provides an HDR latency histogram
package metric

import (
	"math"
	"runtime"
	"runtime/debug"
	rmetrics "runtime/metrics"
)

// MemSample is a point-in-time snapshot of runtime memory and GC counters
type MemSample struct {
	StackInuse  uint64  `json:"stack_inuse"`     // bytes in goroutine stack spans
	TotalAlloc  uint64  `json:"total_alloc"`     // cumulative bytes allocated (never decreases)
	Mallocs     uint64  `json:"mallocs"`         // cumulative number of heap objects allocated
	HeapInuse   uint64  `json:"heap_inuse"`      // bytes in in-use heap spans
	HeapAlloc   uint64  `json:"heap_alloc"`      // bytes of allocated heap objects, live plus unswept
	NextGC      uint64  `json:"next_gc"`         // heap size goal of the next GC cycle
	HeapObjects uint64  `json:"heap_objects"`    // number of live heap objects
	NumGC       uint32  `json:"num_gc"`          // completed GC cycles
	GCPauseP99  float64 `json:"gc_pause_p99_ns"` // p99 stop-the-world pause (ns)
	Goroutines  int     `json:"goroutines"`      // current goroutine count
}

// Sample captures a MemSample snapshot of current runtime memory and GC counters
func Sample() MemSample {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return MemSample{
		StackInuse:  ms.StackInuse,
		TotalAlloc:  ms.TotalAlloc,
		Mallocs:     ms.Mallocs,
		HeapInuse:   ms.HeapInuse,
		HeapAlloc:   ms.HeapAlloc,
		NextGC:      ms.NextGC,
		HeapObjects: ms.HeapObjects,
		NumGC:       ms.NumGC,
		GCPauseP99:  gcPauseP99(),
		Goroutines:  runtime.NumGoroutine(),
	}
}

// Attribution holds allocation and GC activity attributed to a measured span
type Attribution struct {
	BytesPerOp       float64 `json:"b_per_op"`           // allocated bytes per op
	AllocsPerOp      float64 `json:"allocs_per_op"`      // allocations per op
	Ops              int64   `json:"ops"`                // operations in the span
	HeapInuseDelta   int64   `json:"heap_inuse_delta"`   // change in in-use heap bytes
	HeapObjectsDelta int64   `json:"heap_objects_delta"` // change in live heap objects
	GCs              int64   `json:"gcs"`                // GC cycles during the span
}

// Attribute computes per-op rates from cumulative TotalAlloc/Mallocs (total work); heap deltas use in-use figures (net live change)
func Attribute(start, end MemSample, ops int64) Attribution {
	a := Attribution{
		Ops:              ops,
		HeapInuseDelta:   int64(end.HeapInuse) - int64(start.HeapInuse),
		HeapObjectsDelta: int64(end.HeapObjects) - int64(start.HeapObjects),
		GCs:              int64(end.NumGC) - int64(start.NumGC),
	}
	if ops > 0 {
		a.BytesPerOp = float64(end.TotalAlloc-start.TotalAlloc) / float64(ops)
		a.AllocsPerOp = float64(end.Mallocs-start.Mallocs) / float64(ops)
	}
	return a
}

// SettleHeap runs two GCs, then asks FreeOSMemory to return unused memory to the OS.
// It does not wait for finalizers or isolate retained memory in RSS.
func SettleHeap() {
	runtime.GC()
	runtime.GC()
	debug.FreeOSMemory()
}

// gcPauseP99 returns the p99 GC stop-the-world pause in ns from the runtime /gc/pauses histogram
func gcPauseP99() float64 {
	const name = "/gc/pauses:seconds"
	s := []rmetrics.Sample{{Name: name}}
	rmetrics.Read(s)
	if s[0].Value.Kind() != rmetrics.KindFloat64Histogram {
		return 0
	}
	h := s[0].Value.Float64Histogram()
	var total uint64
	for _, c := range h.Counts {
		total += c
	}
	if total == 0 {
		return 0
	}
	// Rank with ceil and clamp to >=1, matching Hist.Percentile (a floored rank is 0 when total==1, wrongly returning Buckets[1])
	want := uint64(math.Ceil(float64(total) * 0.99))
	if want < 1 {
		want = 1
	}
	var seen uint64
	for i, c := range h.Counts {
		seen += c
		// Upper edge of the bucket holding the p99 sample, seconds to ns
		if seen >= want {
			return h.Buckets[i+1] * 1e9
		}
	}
	return h.Buckets[len(h.Buckets)-1] * 1e9
}
