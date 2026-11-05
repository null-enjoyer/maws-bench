package payload

import (
	"bytes"
	"compress/flate"
	"io"
	"testing"
)

func TestDeterministicAndExactSize(t *testing.T) {
	for _, k := range All {
		for _, size := range []int{0, 1, 63, 1024, 65537} {
			a := Gen(k, size)
			b := Gen(k, size)
			if len(a) != size {
				t.Errorf("%s size %d: got len %d", k, size, len(a))
			}
			if !bytes.Equal(a, b) {
				t.Errorf("%s size %d: non-deterministic", k, size)
			}
			if size > 0 && Sum(a) != Sum(b) {
				t.Errorf("%s size %d: sha mismatch", k, size)
			}
		}
	}
}

func TestCompressibilityProfile(t *testing.T) {
	const n = 64 << 10
	ratio := func(k Kind) float64 {
		raw := Gen(k, n)
		var buf bytes.Buffer
		w, _ := flate.NewWriter(&buf, flate.DefaultCompression)
		_, _ = io.Copy(w, bytes.NewReader(raw))
		_ = w.Close()
		return float64(n) / float64(buf.Len())
	}
	if r := ratio(Random); r > 1.1 {
		t.Errorf("random compressed %.2fx, expected ~1x (incompressible)", r)
	}
	if r := ratio(JSON); r < 1.8 {
		t.Errorf("json compressed only %.2fx, expected realistic >1.8x", r)
	}
	if r := ratio(Ramp); r < 5 {
		t.Errorf("ramp compressed %.2fx, expected pathologically high", r)
	}
}
