// Package payload generates deterministic synthetic payloads used as benchmark message bodies
package payload

import (
	"crypto/sha256"
	"encoding/hex"
	"hash/fnv"
	"math/rand"
)

// Kind identifies a synthetic payload content type
type Kind string

// Random and the other Kind values enumerate the synthetic payload content types
const (
	Random        Kind = "random"        // uniformly random bytes (incompressible)
	JSON          Kind = "json"          // newline-delimited JSON event records
	Prose         Kind = "prose"         // space-separated English-like words
	HTML          Kind = "html"          // small repeated HTML message fragments
	Precompressed Kind = "precompressed" // random bytes standing in for already-compressed data
	Ramp          Kind = "ramp"          // 0..255 byte ramp; synthetic and highly compressible
)

// All lists every Kind in canonical order
var All = []Kind{Random, JSON, Prose, HTML, Precompressed, Ramp}

// Realistic reports whether the kind models real-world traffic (Ramp only exercises the deflate path)
func (k Kind) Realistic() bool { return k != Ramp }

// seed derives a fixed RNG seed from the kind so a given kind/size always produces identical bytes
func seed(k Kind) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("wsbench-payload:"))
	_, _ = h.Write([]byte(k))
	return int64(h.Sum64())
}

// Seed returns the deterministic generator seed recorded in benchmark archives
func Seed(k Kind) int64 { return seed(k) }

// Gen returns a deterministic payload of the given kind and size in bytes
func Gen(k Kind, size int) []byte {
	if size <= 0 {
		return []byte{}
	}
	switch k {
	case Random, Precompressed:
		return randomBytes(seed(k), size)
	case Ramp:
		b := make([]byte, size)
		for i := range b {
			b[i] = byte(i)
		}
		return b
	case JSON:
		return fill(jsonRecords(seed(k)), size)
	case Prose:
		return fill(proseWords(seed(k)), size)
	case HTML:
		return fill(htmlBlocks(seed(k)), size)
	default:
		return randomBytes(seed(Random), size)
	}
}

// Sum returns the hex-encoded SHA-256 digest of b, used to verify payload integrity
func Sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// randomBytes returns size bytes drawn from a deterministic RNG seeded with s
func randomBytes(s int64, size int) []byte {
	r := rand.New(rand.NewSource(s))
	b := make([]byte, size)
	_, _ = r.Read(b)
	return b
}

// fill invokes gen and concatenates output until exactly size bytes, truncating the final chunk
func fill(gen func() []byte, size int) []byte {
	out := make([]byte, 0, size)
	for len(out) < size {
		c := gen()
		need := size - len(out)
		if len(c) > need {
			c = c[:need]
		}
		out = append(out, c...)
	}
	return out
}

// jsonRecords returns a generator emitting one newline-terminated JSON record per call
func jsonRecords(s int64) func() []byte {
	r := rand.New(rand.NewSource(s))
	names := []string{"alice", "bob", "carol", "dave", "erin", "frank", "grace", "heidi"}
	events := []string{"join", "leave", "message", "typing", "presence", "ack", "ping"}
	return func() []byte {
		return []byte(`{"id":` + itoa(r.Intn(1_000_000)) +
			`,"ts":` + itoa(1_700_000_000+r.Intn(10_000_000)) +
			`,"user":"` + names[r.Intn(len(names))] +
			`","event":"` + events[r.Intn(len(events))] +
			`","room":"room-` + itoa(r.Intn(500)) +
			`","seq":` + itoa(r.Intn(100000)) +
			`,"ok":` + boolStr(r.Intn(2) == 0) +
			`,"payload":"` + token(r, 8+r.Intn(40)) + `"}` + "\n")
	}
}

// proseWords returns a generator emitting a line of random space-separated words
func proseWords(s int64) func() []byte {
	r := rand.New(rand.NewSource(s))
	words := []string{"the", "quick", "brown", "fox", "jumps", "over", "lazy", "dog",
		"lorem", "ipsum", "dolor", "sit", "amet", "consectetur", "adipiscing", "elit",
		"connection", "message", "server", "latency", "throughput", "buffer", "frame"}
	return func() []byte {
		out := make([]byte, 0, 80)
		for i := 0; i < 12; i++ {
			out = append(out, words[r.Intn(len(words))]...)
			out = append(out, ' ')
		}
		out = append(out, '\n')
		return out
	}
}

// htmlBlocks returns a generator emitting one small random HTML message fragment per call
func htmlBlocks(s int64) func() []byte {
	r := rand.New(rand.NewSource(s))
	return func() []byte {
		return []byte(`<div class="msg" data-id="` + itoa(r.Intn(100000)) +
			`"><span class="u">user` + itoa(r.Intn(1000)) +
			`</span><p>` + token(r, 20+r.Intn(60)) + `</p></div>` + "\n")
	}
}

func token(r *rand.Rand, n int) string {
	const alpha = "abcdefghijklmnopqrstuvwxyz0123456789 "
	b := make([]byte, n)
	for i := range b {
		b[i] = alpha[r.Intn(len(alpha))]
	}
	return string(b)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
