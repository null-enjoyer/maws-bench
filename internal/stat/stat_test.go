package stat

import "testing"

func TestMADFilter(t *testing.T) {
	raw := []float64{100, 101, 99, 102, 98, 100, 500}
	kept, dropped := MADFilter(raw, 3.0)
	if dropped != 1 {
		t.Fatalf("dropped = %d, want 1", dropped)
	}
	for _, v := range kept {
		if v > 200 {
			t.Errorf("outlier %v survived", v)
		}
	}
}

func TestSummarizeDeterministic(t *testing.T) {
	raw := []float64{100, 101, 99, 102, 98, 100, 500}
	a := Summarize(raw, 42)
	b := Summarize(raw, 42)
	if a != b {
		t.Errorf("Summarize not deterministic for fixed seed")
	}
	if a.Dropped != 1 {
		t.Errorf("dropped = %d, want 1", a.Dropped)
	}
	if a.CILo > a.Median || a.CIHi < a.Median {
		t.Errorf("CI [%.1f,%.1f] does not bracket median %.1f", a.CILo, a.CIHi, a.Median)
	}
	if a.Median < 95 || a.Median > 105 {
		t.Errorf("median %.1f skewed by outlier", a.Median)
	}
}

// Anchor series are real bimodal reps used as regression fixtures
func TestSummarize(t *testing.T) {
	cases := []struct {
		name    string
		raw     []float64
		n       int
		dropped int
		ciKind  string
		ciCov   float64
		ciLo    float64
		ciHi    float64
		bimodal bool
		modeLo  float64
		modeHi  float64
		modeLoN int
		modeHiN int
		noisy   bool
	}{
		{
			// churn maws-engine 256: 2/2/1 split. The ultra-slow 2172 rep folds
			// into the low cluster; cluster medians keep modes at ~18k/~163k
			name: "bimodal 2/2/1 churn maws-engine 256",
			raw:  []float64{2172, 163296, 17938, 162963, 18074},
			n:    3, dropped: 2,
			ciKind: CIKindOrderStat, ciCov: 0.75, ciLo: 2172, ciHi: 18074,
			bimodal: true, modeLo: 17938, modeHi: 163129.5, modeLoN: 3, modeHiN: 2,
			noisy: true,
		},
		{
			// churn maws-engine 1024: a 3/2 bimodal split; must flag bimodal and
			// noisy rather than collapse to a clean +/-1% median
			name: "bimodal 3/2 churn maws-engine 1024",
			raw:  []float64{155563, 21618, 154456, 21409, 156847},
			n:    3, dropped: 2,
			ciKind: CIKindOrderStat, ciCov: 0.75, ciLo: 154456, ciHi: 156847,
			bimodal: true, modeLo: 21513.5, modeHi: 155563, modeLoN: 2, modeHiN: 3,
			noisy: true,
		},
		{
			// gorilla-stream 4MiB step-down: a 2-level structure is
			// indistinguishable from bimodality at n=5, so it flags (both
			// levels exposed) rather than passing as one stable median
			name: "step-down gorilla-stream 4MiB flags bimodal",
			raw:  []float64{4460, 4490, 3950, 2460, 2430},
			n:    5, dropped: 0,
			ciKind: CIKindOrderStat, ciCov: 0.9375, ciLo: 2430, ciHi: 4490,
			bimodal: true, modeLo: 2445, modeHi: 4460, modeLoN: 2, modeHiN: 3,
			noisy: true,
		},
		{
			// maws-engine 16KiB/30000: genuine unimodal +/-8% scatter - noisy by
			// CV but must not flag bimodal
			name: "unimodal 8pct scatter not bimodal",
			raw:  []float64{2697, 2572, 2853, 2659, 3013},
			n:    5, dropped: 0,
			ciKind: CIKindOrderStat, ciCov: 0.9375, ciLo: 2572, ciHi: 3013,
			bimodal: false, noisy: true,
		},
		{
			name: "unimodal with one outlier not bimodal",
			raw:  []float64{100, 101, 99, 102, 98, 100, 500},
			n:    6, dropped: 1,
			ciKind: CIKindBootstrap, ciCov: 0.95,
			bimodal: false, noisy: true,
		},
		{
			name: "n=3 order-stat CI",
			raw:  []float64{100, 101, 102},
			n:    3, dropped: 0,
			ciKind: CIKindOrderStat, ciCov: 0.75, ciLo: 100, ciHi: 102,
			bimodal: false, noisy: false,
		},
		{
			name: "n=10 bootstrap CI",
			raw:  []float64{100, 101, 99, 102, 98, 100, 101, 99, 100, 102},
			n:    10, dropped: 0,
			ciKind: CIKindBootstrap, ciCov: 0.95,
			bimodal: false, noisy: false,
		},
		{
			name: "n=1 point",
			raw:  []float64{42},
			n:    1, dropped: 0,
			ciKind: CIKindPoint, ciCov: 0, ciLo: 42, ciHi: 42,
			bimodal: false, noisy: false,
		},
		{
			name: "n=2 half-coverage order-stat",
			raw:  []float64{100, 104},
			n:    2, dropped: 0,
			ciKind: CIKindOrderStat, ciCov: 0.5, ciLo: 100, ciHi: 104,
			bimodal: false, noisy: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := Summarize(tc.raw, 42)
			if s.N != tc.n || s.Dropped != tc.dropped {
				t.Errorf("n=%d dropped=%d, want n=%d dropped=%d", s.N, s.Dropped, tc.n, tc.dropped)
			}
			if s.Filtered != (tc.dropped > 0) {
				t.Errorf("filtered=%v, want %v", s.Filtered, tc.dropped > 0)
			}
			if s.CIKind != tc.ciKind || s.CICoverage != tc.ciCov {
				t.Errorf("ci_kind=%q cov=%v, want %q cov=%v", s.CIKind, s.CICoverage, tc.ciKind, tc.ciCov)
			}
			if tc.ciKind == CIKindOrderStat || tc.ciKind == CIKindPoint {
				if s.CILo != tc.ciLo || s.CIHi != tc.ciHi {
					t.Errorf("ci=[%v,%v], want [%v,%v]", s.CILo, s.CIHi, tc.ciLo, tc.ciHi)
				}
			}
			if s.Bimodal != tc.bimodal {
				t.Errorf("bimodal=%v, want %v", s.Bimodal, tc.bimodal)
			}
			if tc.bimodal {
				if s.ModeLo != tc.modeLo || s.ModeHi != tc.modeHi {
					t.Errorf("modes=(%v,%v), want (%v,%v)", s.ModeLo, s.ModeHi, tc.modeLo, tc.modeHi)
				}
				if s.ModeLoN != tc.modeLoN || s.ModeHiN != tc.modeHiN {
					t.Errorf("mode ns=(%d,%d), want (%d,%d)", s.ModeLoN, s.ModeHiN, tc.modeLoN, tc.modeHiN)
				}
			}
			if s.Noisy != tc.noisy {
				t.Errorf("noisy=%v, want %v", s.Noisy, tc.noisy)
			}
		})
	}
}

// A bimodal cell that also gets MAD-filtered must still flag noisy - the pre-filter bimodality guard forces it
func TestBimodalDropStaysNoisy(t *testing.T) {
	s := Summarize([]float64{155563, 21618, 154456, 21409, 156847}, 42)
	if s.Dropped < 2 {
		t.Fatalf("dropped = %d, want >= 2", s.Dropped)
	}
	if !s.Bimodal || !s.Noisy {
		t.Errorf("bimodal=%v noisy=%v, want both true (bimodality forces noisy)", s.Bimodal, s.Noisy)
	}
}

// A single blip pruned from a tight unimodal cluster is disclosed via Filtered/Dropped but must not flag noisy (pre-filter CV stays under the gate)
func TestBenignDropIsNotNoisy(t *testing.T) {
	s := Summarize([]float64{1013, 1056, 1013, 1026, 1020}, 42)
	if s.Dropped != 1 || !s.Filtered {
		t.Fatalf("dropped=%d filtered=%v, want 1 drop filtered", s.Dropped, s.Filtered)
	}
	if s.Bimodal {
		t.Errorf("bimodal=true, want false (lone high blip is an outlier, not a mode)")
	}
	if s.CV >= NoisyCV {
		t.Errorf("cv=%v, want < NoisyCV=%v (kept cluster is tight)", s.CV, NoisyCV)
	}
	if s.Noisy {
		t.Errorf("noisy=true after a benign single drop, want false")
	}
	// The ranking interval must widen back over the dropped blip
	if s.RawMax != 1056 {
		t.Errorf("raw_max=%v, want 1056 (pre-filter range preserved)", s.RawMax)
	}
}

// CV must come from pre-filter samples: kept-only CV is ~0.014 here, pre-filter ~0.96 from the 500 outlier
func TestCVIsPreFilter(t *testing.T) {
	s := Summarize([]float64{100, 101, 99, 102, 98, 100, 500}, 42)
	if s.CV < 0.5 {
		t.Errorf("cv=%v computed on kept-only samples, want pre-filter cv > 0.5", s.CV)
	}
	tight := Summarize([]float64{2697, 2572, 2853, 2659, 3013}, 42)
	if tight.CV < 0.05 || tight.CV > 0.10 {
		t.Errorf("cv=%v for ±8%% scatter, want within (0.05,0.10)", tight.CV)
	}
}
