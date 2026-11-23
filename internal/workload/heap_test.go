package workload

import (
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestRecordServerHeap(t *testing.T) {
	s0 := control.Snap{Mem: metric.MemSample{HeapInuse: 4 << 20, HeapAlloc: 3 << 20, NextGC: 8 << 20, NumGC: 7}}
	s1 := control.Snap{Mem: metric.MemSample{HeapInuse: 6 << 20, HeapAlloc: 5 << 20, NextGC: 10 << 20, NumGC: 7}}
	var res result.Result
	recordServerHeap(&res, s0, s1)
	if res.ServerGCs == nil || *res.ServerGCs != 0 {
		t.Fatalf("server_gcs = %v, want a recorded 0", res.ServerGCs)
	}
	if *res.HeapInuseEnd != 6<<20 || *res.HeapAllocEnd != 5<<20 || *res.HeapGoalEnd != 10<<20 {
		t.Fatalf("heap at window end: inuse=%d alloc=%d goal=%d", *res.HeapInuseEnd, *res.HeapAllocEnd, *res.HeapGoalEnd)
	}
	s1.Mem.NumGC = 12
	recordServerHeap(&res, s0, s1)
	if *res.ServerGCs != 5 {
		t.Fatalf("server_gcs = %d, want 5", *res.ServerGCs)
	}

	// A snapshot without memory stats, or a counter that went backwards, records nothing
	for _, pair := range [][2]control.Snap{{{}, s1}, {s0, {}}, {s1, s0}} {
		var r result.Result
		s1b := pair[1]
		if pair[0].Mem.NumGC == 12 {
			s1b.Mem.NumGC = 3
		}
		recordServerHeap(&r, pair[0], s1b)
		if r.ServerGCs != nil || r.HeapInuseEnd != nil || r.HeapAllocEnd != nil || r.HeapGoalEnd != nil {
			t.Fatalf("recorded fields from an incomplete pair %+v", pair)
		}
	}
}
