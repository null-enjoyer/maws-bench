package workload

import (
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// recordServerHeap stores the server's GC cycles over the window s0..s1 and its
// heap at s1. A snapshot without memory stats leaves the fields unrecorded.
func recordServerHeap(res *result.Result, s0, s1 control.Snap) {
	if s0.Mem.HeapInuse == 0 || s1.Mem.HeapInuse == 0 || s1.Mem.NumGC < s0.Mem.NumGC {
		return
	}
	gcs := int64(s1.Mem.NumGC - s0.Mem.NumGC)
	inuse, alloc, goal := s1.Mem.HeapInuse, s1.Mem.HeapAlloc, s1.Mem.NextGC
	res.ServerGCs = &gcs
	res.HeapInuseEnd = &inuse
	if alloc > 0 {
		res.HeapAllocEnd = &alloc
	}
	if goal > 0 {
		res.HeapGoalEnd = &goal
	}
}
