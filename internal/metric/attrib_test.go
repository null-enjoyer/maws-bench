package metric

import (
	"runtime"
	"testing"
)

func TestAttributeMatchesAllocations(t *testing.T) {
	const ops = 2000
	const sz = 1024

	runtime.GC()
	s0 := Sample()
	sink := make([][]byte, 0, ops)
	for i := 0; i < ops; i++ {
		b := make([]byte, sz)
		b[0] = byte(i)
		sink = append(sink, b)
	}
	s1 := Sample()
	runtime.KeepAlive(sink)

	a := Attribute(s0, s1, ops)
	if a.BytesPerOp < sz {
		t.Errorf("BytesPerOp = %.0f, want >= %d", a.BytesPerOp, sz)
	}
	if a.BytesPerOp > sz*4 {
		t.Errorf("BytesPerOp = %.0f, implausibly high for a %d-byte op (window leak?)", a.BytesPerOp, sz)
	}
	if a.AllocsPerOp < 0.9 || a.AllocsPerOp > 3 {
		t.Errorf("AllocsPerOp = %.2f, want ~1 per op", a.AllocsPerOp)
	}
	if a.Ops != ops {
		t.Errorf("Ops = %d, want %d", a.Ops, ops)
	}
}
