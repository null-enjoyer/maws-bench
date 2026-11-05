package metric

import (
	"math"
	"testing"
)

func TestHistPercentilesGolden(t *testing.T) {
	h := NewHist(1, 60e9, 3)
	for v := int64(1000); v <= 100000; v += 1000 {
		for i := 0; i < 1000; i++ {
			h.Record(v)
		}
	}
	if h.Total() != 100*1000 {
		t.Fatalf("total = %d, want %d", h.Total(), 100000)
	}
	cases := []struct {
		p    float64
		want int64
	}{
		{50, 50000},
		{90, 90000},
		{99, 99000},
		{99.9, 100000},
		{100, 100000},
	}
	for _, c := range cases {
		got := h.Percentile(c.p)
		rel := math.Abs(float64(got-c.want)) / float64(c.want)
		if rel > 0.01 {
			t.Errorf("p%.1f = %d ns, want ~%d (rel err %.3f)", c.p, got, c.want, rel)
		}
	}
}

func TestHistWideRange(t *testing.T) {
	h := NewHist(1, 60e9, 3)
	for i := 0; i < 999000; i++ {
		h.Record(10_000)
	}
	for i := 0; i < 1000; i++ {
		h.Record(5_000_000_000)
	}
	p999 := h.Percentile(99.9)
	if p999 < 4_900_000_000 || p999 > 5_100_000_000 {
		t.Errorf("p99.9 = %d ns, want ~5e9 (tail must not be smeared)", p999)
	}
	if med := h.Percentile(50); med < 9_900 || med > 10_100 {
		t.Errorf("p50 = %d ns, want ~10000", med)
	}
}
