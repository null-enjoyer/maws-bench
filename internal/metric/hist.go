package metric

import "math"

// Hist is a compact HdrHistogram: power-of-two buckets with linear sub-buckets bound relative error across a wide int64 range
type Hist struct {
	lowest           int64   // smallest distinguishable value
	unitMag          uint    // log2(lowest); the unit magnitude (low-order bits ignored)
	subBucketHalfMag uint    // log2(subBucketHalfCnt)
	subBucketCount   int     // sub-buckets per power-of-two bucket
	subBucketHalfCnt int     // half of subBucketCount; the per-bucket stride after the first
	subBucketMask    int64   // mask selecting the sub-bucket bits
	bucketCount      int     // number of power-of-two buckets
	countsLen        int     // length of counts
	counts           []int64 // per-slot occurrence counts
	total            int64   // total recorded samples
	min, max         int64   // smallest and largest recorded values
}

// NewHist creates a histogram over [lowest, highest] with sig significant digits; lowest is clamped to at least 1
func NewHist(lowest, highest int64, sig int) *Hist {
	if lowest < 1 {
		lowest = 1
	}
	h := &Hist{lowest: lowest, min: math.MaxInt64}
	largest := int64(2 * pow10(sig))
	subMag := uint(math.Ceil(math.Log2(float64(largest))))
	if subMag < 1 {
		subMag = 1
	}
	h.unitMag = uint(math.Floor(math.Log2(float64(lowest))))
	h.subBucketHalfMag = subMag - 1
	h.subBucketCount = 1 << subMag
	h.subBucketHalfCnt = h.subBucketCount / 2
	h.subBucketMask = int64(h.subBucketCount-1) << h.unitMag

	smallestUntrackable := int64(h.subBucketCount) << h.unitMag
	bucketsNeeded := 1
	for smallestUntrackable < highest {
		if smallestUntrackable > math.MaxInt64/2 {
			bucketsNeeded++
			break
		}
		smallestUntrackable <<= 1
		bucketsNeeded++
	}
	h.bucketCount = bucketsNeeded
	h.countsLen = (h.bucketCount + 1) * h.subBucketHalfCnt
	h.counts = make([]int64, h.countsLen)
	return h
}

// bucketIndex returns the power-of-two bucket for v from its highest set bit (via leading-zero count)
func (h *Hist) bucketIndex(v int64) int {
	return 64 - clz(uint64(v|h.subBucketMask)) - int(h.subBucketHalfMag+1+h.unitMag)
}

// subBucketIndex returns v's sub-bucket within the given power-of-two bucket
func (h *Hist) subBucketIndex(v int64, bucket int) int {
	return int(v >> uint(bucket+int(h.unitMag)))
}

// countsIndex maps v to its flat slot in counts
func (h *Hist) countsIndex(v int64) int {
	bucket := h.bucketIndex(v)
	sub := h.subBucketIndex(v, bucket)
	bucketBase := (bucket + 1) << h.subBucketHalfMag
	offset := sub - h.subBucketHalfCnt
	return bucketBase + offset
}

// Record adds one observation of v, clamping into the trackable range so out-of-range values still count
func (h *Hist) Record(v int64) {
	if v < h.lowest {
		v = h.lowest
	}
	idx := h.countsIndex(v)
	if idx < 0 {
		idx = 0
	}
	if idx >= h.countsLen {
		idx = h.countsLen - 1
	}
	h.counts[idx]++
	h.total++
	if v < h.min {
		h.min = v
	}
	if v > h.max {
		h.max = v
	}
}

// valueAt returns the lower-bound value represented by a counts slot
func (h *Hist) valueAt(index int) int64 {
	bucket := index>>h.subBucketHalfMag - 1
	sub := index&(h.subBucketHalfCnt-1) + h.subBucketHalfCnt
	if bucket < 0 {
		sub -= h.subBucketHalfCnt
		bucket = 0
	}
	return int64(sub) << uint(bucket+int(h.unitMag))
}

// Percentile returns the value at the p-th percentile (0..100) by walking cumulative counts to the rank
func (h *Hist) Percentile(p float64) int64 {
	if h.total == 0 {
		return 0
	}
	if p > 100 {
		p = 100
	}
	want := int64(math.Ceil(p / 100 * float64(h.total)))
	if want < 1 {
		want = 1
	}
	var seen int64
	for i := 0; i < h.countsLen; i++ {
		seen += h.counts[i]
		if seen >= want {
			return h.highestEquivalent(h.valueAt(i))
		}
	}
	return h.max
}

// highestEquivalent returns the largest value the histogram cannot distinguish from v
func (h *Hist) highestEquivalent(v int64) int64 {
	return h.nextNonEquivalent(v) - 1
}

// nextNonEquivalent returns the smallest value distinguishable as greater than v
func (h *Hist) nextNonEquivalent(v int64) int64 {
	return h.lowestEquivalent(v) + h.sizeOfEquivalentRange(v)
}

// lowestEquivalent returns the smallest value that maps to the same slot as v
func (h *Hist) lowestEquivalent(v int64) int64 {
	bucket := h.bucketIndex(v)
	sub := h.subBucketIndex(v, bucket)
	return int64(sub) << uint(bucket+int(h.unitMag))
}

// sizeOfEquivalentRange returns the width of the value range that maps to v's slot
func (h *Hist) sizeOfEquivalentRange(v int64) int64 {
	bucket := h.bucketIndex(v)
	adj := bucket
	if h.subBucketIndex(v, bucket) >= h.subBucketCount {
		adj++
	}
	return int64(1) << uint(adj+int(h.unitMag))
}

// Merge adds another histogram's counts into h; a no-op unless o has an identical slot layout
func (h *Hist) Merge(o *Hist) {
	if o == nil || len(o.counts) != len(h.counts) {
		return
	}
	for i, c := range o.counts {
		h.counts[i] += c
	}
	h.total += o.total
	if o.total > 0 {
		if o.min < h.min {
			h.min = o.min
		}
		if o.max > h.max {
			h.max = o.max
		}
	}
}

// Total returns the number of recorded values
func (h *Hist) Total() int64 { return h.total }

// Min returns the smallest recorded value, or 0 if empty
func (h *Hist) Min() int64 {
	if h.total == 0 {
		return 0
	}
	return h.min
}

// Max returns the largest recorded value, or 0 if empty
func (h *Hist) Max() int64 { return h.max }

// Mean returns the arithmetic mean, estimating each slot from its median-equivalent value
func (h *Hist) Mean() float64 {
	if h.total == 0 {
		return 0
	}
	var sum float64
	for i := 0; i < h.countsLen; i++ {
		if h.counts[i] > 0 {
			sum += float64(h.counts[i]) * float64(h.medianEquivalent(h.valueAt(i)))
		}
	}
	return sum / float64(h.total)
}

// medianEquivalent returns the midpoint value of the slot containing v
func (h *Hist) medianEquivalent(v int64) int64 {
	return h.lowestEquivalent(v) + h.sizeOfEquivalentRange(v)>>1
}

// clz counts the leading zero bits of x (returning 64 for x == 0)
func clz(x uint64) int {
	if x == 0 {
		return 64
	}
	n := 0
	for x&(1<<63) == 0 {
		n++
		x <<= 1
	}
	return n
}

// pow10 returns 10 raised to the n-th power as a float64
func pow10(n int) float64 {
	r := 1.0
	for i := 0; i < n; i++ {
		r *= 10
	}
	return r
}
