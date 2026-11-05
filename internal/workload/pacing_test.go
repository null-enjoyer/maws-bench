package workload

import "testing"

func TestNormalizePacing(t *testing.T) {
	cases := map[string]string{
		"":        PacingSpread, // default
		"spread":  PacingSpread,
		"batch":   PacingBatch,
		"unknown": PacingSpread, // unrecognised falls back to the default
		"Batch":   PacingSpread, // case-sensitive; not the canonical value
	}
	for in, want := range cases {
		if got := NormalizePacing(in); got != want {
			t.Errorf("NormalizePacing(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidPacing(t *testing.T) {
	for _, ok := range []string{"", "spread", "batch"} {
		if !ValidPacing(ok) {
			t.Errorf("ValidPacing(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{"spread ", "burst", "Batch", "0"} {
		if ValidPacing(bad) {
			t.Errorf("ValidPacing(%q) = true, want false", bad)
		}
	}
}
