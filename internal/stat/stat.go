// Package stat computes robust summary statistics over repeated benchmark measurements
package stat

import (
	"math"
	"math/rand"
	"sort"
)

// Summary holds descriptive statistics for one metric's samples
type Summary struct {
	N       int     `json:"n"`       // number of samples kept after outlier filtering
	Dropped int     `json:"dropped"` // number of samples rejected as outliers
	Median  float64 `json:"median"`
	Mean    float64 `json:"mean"`
	Stddev  float64 `json:"stddev"`  // sample standard deviation (n-1)
	Min     float64 `json:"min"`     // smallest kept sample
	Max     float64 `json:"max"`     // largest kept sample
	RawMin  float64 `json:"raw_min"` // smallest pre-filter sample (bounds ranking uncertainty)
	RawMax  float64 `json:"raw_max"` // largest pre-filter sample
	IQR     float64 `json:"iqr"`     // interquartile range (p75-p25)
	CILo    float64 `json:"ci_lo"`   // lower bound of the median CI (method in CIKind)
	CIHi    float64 `json:"ci_hi"`   // upper bound of the median CI (method in CIKind)
	CV      float64 `json:"cv"`      // coefficient of variation over pre-filter samples
	Noisy   bool    `json:"noisy"`   // CV > NoisyCV or Bimodal (both over pre-filter samples)
	// CI labeling + noise/bimodality guards; all scalar so Summary stays comparable
	CIKind     string  `json:"ci_kind"`     // point | order_stat_minmax | bootstrap
	CICoverage float64 `json:"ci_coverage"` // exact for point/order_stat over the kept samples when Dropped==0; nominal (not true coverage) otherwise
	Filtered   bool    `json:"filtered"`    // MADFilter set aside >=1 sample (disclosed as [k/n reps filtered], not Noisy)
	Bimodal    bool    `json:"bimodal"`     // gap test on pre-filter samples
	ModeLo     float64 `json:"mode_lo"`     // low-cluster median (bimodal only)
	ModeHi     float64 `json:"mode_hi"`     // high-cluster median (bimodal only)
	ModeLoN    int     `json:"mode_lo_n"`   // low-cluster sample count
	ModeHiN    int     `json:"mode_hi_n"`   // high-cluster sample count
}

// NoisyCV is the CV threshold above which a metric is flagged as too noisy to trust
const NoisyCV = 0.05

// CI kind labels reported in a Summary
const (
	CIKindPoint     = "point"
	CIKindOrderStat = "order_stat_minmax"
	CIKindBootstrap = "bootstrap"
)

// Summarize computes a Summary over raw, dropping outliers via MADFilter; seed makes the bootstrap CI deterministic
func Summarize(raw []float64, seed int64) Summary {
	kept, dropped := MADFilter(raw, 3.0)
	// If the filter rejected everything, fall back to the raw set
	if len(kept) == 0 {
		kept = raw
		dropped = 0
	}
	s := Summary{N: len(kept), Dropped: dropped, Filtered: dropped > 0}

	// CV/noisy and the bimodality guard run on pre-filter samples so MAD filtering can't make an unstable cell look stable
	pre := append([]float64(nil), raw...)
	sort.Float64s(pre)
	if len(pre) > 0 {
		s.RawMin, s.RawMax = pre[0], pre[len(pre)-1]
	}
	if pm := mean(pre); pm != 0 {
		s.CV = stddev(pre, pm) / math.Abs(pm)
	}
	s.Bimodal, s.ModeLo, s.ModeHi, s.ModeLoN, s.ModeHiN = gapBimodal(pre)
	// A single pruned blip stays out of Noisy; only pre-filter CV/Bimodal flag it
	s.Noisy = s.CV > NoisyCV || s.Bimodal

	xs := append([]float64(nil), kept...)
	sort.Float64s(xs)
	s.Min, s.Max = xs[0], xs[len(xs)-1]
	s.Median = median(xs)
	s.Mean = mean(xs)
	s.Stddev = stddev(xs, s.Mean)
	s.IQR = percentile(xs, 75) - percentile(xs, 25)
	s.CILo, s.CIHi, s.CIKind, s.CICoverage = medianCI(xs, seed)
	return s
}

// Largest-gap bimodality test: split needs >=2 samples per side (a lone point is an outlier, not a mode)
const (
	bimodalMinN           = 4
	bimodalGapRangeRatio  = 0.5
	bimodalGapMedianRatio = 0.25
)

func gapBimodal(sorted []float64) (bimodal bool, modeLo, modeHi float64, nLo, nHi int) {
	n := len(sorted)
	if n < bimodalMinN {
		return false, 0, 0, 0, 0
	}
	// Bimodal iff widest valid gap >= 0.5*range and >= 0.25*|median|; a 2/2/1 split folds the singleton into the nearer cluster
	rng := sorted[n-1] - sorted[0]
	split, gap := -1, 0.0
	for i := 2; i <= n-2; i++ {
		if g := sorted[i] - sorted[i-1]; g > gap {
			gap, split = g, i
		}
	}
	med := median(sorted)
	if split < 0 || rng == 0 || med == 0 ||
		gap < bimodalGapRangeRatio*rng || gap < bimodalGapMedianRatio*math.Abs(med) {
		return false, 0, 0, 0, 0
	}
	lo, hi := sorted[:split], sorted[split:]
	return true, median(lo), median(hi), len(lo), len(hi)
}

// medianCI: the median bootstrap degenerates to [min,max] at n<=5, so there report the order-statistic CI with exact coverage 1-2^(1-n)
func medianCI(sorted []float64, seed int64) (lo, hi float64, kind string, coverage float64) {
	n := len(sorted)
	switch {
	case n == 0:
		return 0, 0, "", 0
	case n == 1:
		return sorted[0], sorted[0], CIKindPoint, 0
	case n <= 5:
		return sorted[0], sorted[n-1], CIKindOrderStat, 1 - math.Pow(2, float64(1-n))
	default:
		lo, hi = bootstrapMedianCI(sorted, 2000, seed)
		return lo, hi, CIKindBootstrap, 0.95
	}
}

// MADFilter drops samples more than k scaled MADs from the median; <=2 samples or a zero MAD return raw unfiltered
func MADFilter(raw []float64, k float64) (kept []float64, dropped int) {
	if len(raw) <= 2 {
		return append([]float64(nil), raw...), 0
	}
	xs := append([]float64(nil), raw...)
	sort.Float64s(xs)
	med := median(xs)
	dev := make([]float64, len(xs))
	for i, v := range xs {
		dev[i] = math.Abs(v - med)
	}
	sort.Float64s(dev)
	mad := median(dev)
	if mad == 0 {
		return append([]float64(nil), raw...), 0
	}
	// 1.4826 scales MAD to a normal-consistent sigma estimate, so k is in sigma units
	const scale = 1.4826
	lim := k * scale * mad
	for _, v := range raw {
		if math.Abs(v-med) <= lim {
			kept = append(kept, v)
		} else {
			dropped++
		}
	}
	return kept, dropped
}

// bootstrapMedianCI estimates a 95% CI for the median by resampling iters times and taking the 2.5/97.5 percentiles
func bootstrapMedianCI(sorted []float64, iters int, seed int64) (lo, hi float64) {
	n := len(sorted)
	if n == 0 {
		return 0, 0
	}
	if n == 1 {
		return sorted[0], sorted[0]
	}
	r := rand.New(rand.NewSource(seed))
	meds := make([]float64, iters)
	sample := make([]float64, n)
	for i := 0; i < iters; i++ {
		for j := 0; j < n; j++ {
			sample[j] = sorted[r.Intn(n)]
		}
		sort.Float64s(sample)
		meds[i] = median(sample)
	}
	sort.Float64s(meds)
	return percentile(meds, 2.5), percentile(meds, 97.5)
}

// median returns the 50th percentile of a sorted slice
func median(sorted []float64) float64 { return percentile(sorted, 50) }

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var s float64
	for _, v := range xs {
		s += v
	}
	return s / float64(len(xs))
}

// stddev returns the sample standard deviation (Bessel-corrected, n-1) about mean m
func stddev(xs []float64, m float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	var s float64
	for _, v := range xs {
		d := v - m
		s += d * d
	}
	return math.Sqrt(s / float64(len(xs)-1))
}

// percentile returns the p-th percentile (0..100) of a sorted slice via linear interpolation
func percentile(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return sorted[0]
	}
	rank := p / 100 * float64(n-1)
	lo := int(math.Floor(rank))
	hi := int(math.Ceil(rank))
	if lo == hi {
		return sorted[lo]
	}
	frac := rank - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}
