package srv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// TestParallelFanoutSupport pins which adapters run each broadcast method on
// fan-out workers, so none silently gains or loses the method
func TestParallelFanoutSupport(t *testing.T) {
	both := []string{result.BroadcastWriteMessage, result.BroadcastPrepared}
	maws := both
	if mawsPrepared == "" {
		maws = []string{result.BroadcastWriteMessage}
	}
	want := map[string][]string{
		"maws-engine": maws, "maws-engine-klauspost": maws, "maws-conn": maws, "maws-conn-klauspost": maws,
		"gorilla": both, "fib": both,
		"gws":  {result.BroadcastWriteMessage},
		"nbio": {result.BroadcastWriteMessage},
	}
	for _, name := range Keys() {
		a, _ := Get(name)
		caps := a.Caps()
		if !slices.Equal(caps.ParallelFanout, want[name]) {
			t.Fatalf("%s parallel fan-out %v, want %v", name, caps.ParallelFanout, want[name])
		}
		if caps.BroadcastProbe != (want[name] != nil) {
			t.Fatalf("%s broadcast probe %v", name, caps.BroadcastProbe)
		}
		for _, method := range both {
			ok, why := caps.ParallelFanoutFor(method)
			if ok != slices.Contains(want[name], method) || !ok && why == "" {
				t.Fatalf("%s %s: supported %v, reason %q", name, method, ok, why)
			}
		}
	}
}

// TestParallelFanoutRefusedWithoutSupport checks that an adapter handed fan-out
// workers it cannot use fails instead of writing serially
func TestParallelFanoutRefusedWithoutSupport(t *testing.T) {
	f := newTestFanout(t, 2)
	for _, name := range Keys() {
		a, _ := Get(name)
		for _, method := range []string{result.BroadcastWriteMessage, result.BroadcastPrepared} {
			if ok, _ := a.Caps().ParallelFanoutFor(method); ok {
				continue
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			h, err := a.ServeBroadcast(ln, Options{MaxMessageSize: 1 << 20, Broadcast: method, Fanout: f, Compression: a.Caps().CompressionOnly})
			if h != nil {
				_ = h.Close()
			}
			if !errors.Is(err, errNoParallelFanout) {
				t.Fatalf("%s %s with fan-out workers: %v", name, method, err)
			}
			if _, err := net.Dial("tcp", ln.Addr().String()); err == nil {
				t.Fatalf("%s left its listener open after refusing", name)
			}
		}
	}
}

// TestParallelFanoutDelivers runs every supported adapter and method with two
// concurrent publishers, a probe and a leaving subscriber, and checks each
// subscriber receives every message once, in each publisher's order
func TestParallelFanoutDelivers(t *testing.T) {
	for _, name := range Keys() {
		a, _ := Get(name)
		if runtime.GOOS != "linux" && (name == "maws-engine" || name == "maws-engine-klauspost") || raceEnabled && name == "nbio" {
			continue
		}
		for _, method := range a.Caps().ParallelFanout {
			for _, compress := range []bool{false, true} {
				if a.Caps().CompressionOnly && !compress {
					continue
				}
				t.Run(fmt.Sprintf("%s/%s/compress=%v", name, method, compress), func(t *testing.T) {
					parallelFanoutRoundTrip(t, a, method, compress)
				})
			}
		}
	}
}

func parallelFanoutRoundTrip(t *testing.T, a Adapter, method string, compress bool) {
	f, err := NewFanout(3)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.ServeBroadcast(ln, Options{Compression: compress, MaxMessageSize: 1 << 20, Broadcast: method, Fanout: f})
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	defer func() {
		f.Close()
		_ = h.Close()
	}()
	d := websocket.Dialer{EnableCompression: compress, HandshakeTimeout: 3 * time.Second}
	url := "ws://" + ServerAddr(h, ln).String() + "/"
	const n, msgs = 8, 25
	conns := make([]*websocket.Conn, n)
	for i := range conns {
		c, resp, err := d.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		defer func() { _ = c.Close() }()
		conns[i] = c
	}
	deadline := time.Now().Add(3 * time.Second)
	for h.Live() != n && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if h.Live() != n {
		t.Fatalf("live = %d", h.Live())
	}
	// conns[2] becomes a probe: its echo returns only after it left the membership
	probe := conns[2]
	_ = probe.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := probe.WriteMessage(websocket.TextMessage, []byte("probe")); err != nil {
		t.Fatal(err)
	}
	_ = probe.SetReadDeadline(time.Now().Add(3 * time.Second))
	if typ, echo, err := probe.ReadMessage(); err != nil || typ != websocket.TextMessage || string(echo) != "probe" {
		t.Fatalf("probe echo: %d %q %v", typ, echo, err)
	}
	// conns[3] leaves before publishing starts. Some adapters count it gone
	// before their close callback leaves the membership.
	_ = conns[3].Close()
	deadline = time.Now().Add(3 * time.Second)
	for h.Live() != n-1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	pubs := conns[:2]
	var wg sync.WaitGroup
	for p, pub := range pubs {
		wg.Go(func() {
			for seq := range msgs {
				msg := bytes.Repeat([]byte(fmt.Sprintf(`{"pub":%d,"seq":%d}`, p, seq)), 120)
				binary.BigEndian.PutUint32(msg, uint32(p<<16|seq))
				_ = pub.SetWriteDeadline(time.Now().Add(3 * time.Second))
				if err := pub.WriteMessage(websocket.BinaryMessage, msg); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	readers := []int{0, 1, 4, 5, 6, 7}
	for _, i := range readers {
		wg.Go(func() {
			c := conns[i]
			next := map[int]int{}
			want := map[int]int{0: msgs, 1: msgs}
			if i < 2 {
				want[i] = 0
			}
			for total := want[0] + want[1]; total > 0; total-- {
				_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
				typ, got, err := c.ReadMessage()
				if err != nil || typ != websocket.BinaryMessage || len(got) < 4 {
					t.Errorf("subscriber %d: type %d len %d err %v", i, typ, len(got), err)
					return
				}
				v := binary.BigEndian.Uint32(got)
				p, seq := int(v>>16), int(v&0xffff)
				if seq != next[p] {
					t.Errorf("subscriber %d: publisher %d seq %d, want %d", i, p, seq, next[p])
					return
				}
				next[p]++
			}
			for p := range want {
				if next[p] != want[p] {
					t.Errorf("subscriber %d: %d of publisher %d's %d", i, next[p], p, want[p])
				}
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	// The probe never receives a broadcast
	_ = probe.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, got, err := probe.ReadMessage(); err == nil {
		t.Fatalf("probe received a broadcast of %d bytes", len(got))
	}
	s := f.Stats()
	if s.InFlightRecipients != 0 || s.Publishes != 2*msgs || s.WriteErrors != 0 || s.Canceled != 0 || s.Written != s.Targeted || s.Targeted != 2*msgs*int64(len(readers)-1) {
		t.Fatalf("fan-out stats %+v", s)
	}
}

// TestParallelFanoutCloseRace closes subscribers while two publishers fan out:
// the others still receive every message in order, failed writes are counted
// apart from written ones, and the workers and server shut down
func TestParallelFanoutCloseRace(t *testing.T) {
	for _, name := range Keys() {
		a, _ := Get(name)
		if runtime.GOOS != "linux" && (name == "maws-engine" || name == "maws-engine-klauspost") {
			continue
		}
		if len(a.Caps().ParallelFanout) == 0 || a.Caps().CompressionOnly || raceEnabled && name == "nbio" {
			continue
		}
		t.Run(name, func(t *testing.T) { parallelFanoutCloseRace(t, a) })
	}
}

func parallelFanoutCloseRace(t *testing.T, a Adapter) {
	f, err := NewFanout(4)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.ServeBroadcast(ln, Options{MaxMessageSize: 1 << 20, Broadcast: result.BroadcastWriteMessage, Fanout: f})
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	d := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	url := "ws://" + ServerAddr(h, ln).String() + "/"
	const n, leaving, msgs = 12, 5, 200
	conns := make([]*websocket.Conn, n)
	for i := range conns {
		c, resp, err := d.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		defer func() { _ = c.Close() }()
		conns[i] = c
	}
	deadline := time.Now().Add(3 * time.Second)
	for h.Live() != n && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	var wg sync.WaitGroup
	for p, pub := range conns[:2] {
		wg.Go(func() {
			msg := make([]byte, 2048)
			for seq := range msgs {
				binary.BigEndian.PutUint32(msg, uint32(p<<16|seq))
				_ = pub.SetWriteDeadline(time.Now().Add(3 * time.Second))
				if err := pub.WriteMessage(websocket.BinaryMessage, msg); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	for i := 2; i < n; i++ {
		wg.Go(func() {
			c := conns[i]
			next := map[int]int{}
			for {
				if i < 2+leaving && next[0]+next[1] >= 20*(i-1) {
					_ = c.Close()
					return
				}
				if next[0] == msgs && next[1] == msgs {
					return
				}
				_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
				_, got, err := c.ReadMessage()
				if err != nil {
					t.Errorf("subscriber %d: %v", i, err)
					return
				}
				v := binary.BigEndian.Uint32(got)
				p, seq := int(v>>16), int(v&0xffff)
				if seq != next[p] {
					t.Errorf("subscriber %d: publisher %d seq %d, want %d", i, p, seq, next[p])
					return
				}
				next[p]++
			}
		})
	}
	wg.Wait()
	deadline = time.Now().Add(5 * time.Second)
	for f.Stats().InFlightRecipients != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	f.Close()
	if err := h.Close(); err != nil {
		t.Logf("server close: %v", err)
	}
	s := f.Stats()
	if s.Targeted != s.Written+s.WriteErrors+s.Canceled || s.Canceled != 0 || s.Publishes != 2*msgs {
		t.Fatalf("fan-out stats %+v", s)
	}
}

// TestParallelFanoutSlowSubscriber keeps one subscriber from reading while
// 64 KiB messages fan out: on adapters whose writes queue instead of blocking,
// every other subscriber still receives every message
func TestParallelFanoutSlowSubscriber(t *testing.T) {
	names := []string{"fib"}
	if runtime.GOOS == "linux" {
		names = append(names, "maws-engine")
	}
	for _, name := range names {
		a, _ := Get(name)
		t.Run(name, func(t *testing.T) {
			f, err := NewFanout(2)
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			h, err := a.ServeBroadcast(ln, Options{MaxMessageSize: 1 << 20, Broadcast: result.BroadcastWriteMessage, Fanout: f})
			if err != nil {
				_ = ln.Close()
				t.Fatal(err)
			}
			defer func() {
				f.Close()
				_ = h.Close()
			}()
			d := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
			url := "ws://" + ServerAddr(h, ln).String() + "/"
			const n, msgs = 6, 40
			conns := make([]*websocket.Conn, n)
			for i := range conns {
				c, resp, err := d.Dial(url, nil)
				if err != nil {
					t.Fatal(err)
				}
				_ = resp.Body.Close()
				defer func() { _ = c.Close() }()
				conns[i] = c
			}
			deadline := time.Now().Add(3 * time.Second)
			for h.Live() != n && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			// conns[1] never reads
			var wg sync.WaitGroup
			wg.Go(func() {
				msg := make([]byte, 64<<10)
				for seq := range msgs {
					binary.BigEndian.PutUint32(msg, uint32(seq))
					_ = conns[0].SetWriteDeadline(time.Now().Add(3 * time.Second))
					if err := conns[0].WriteMessage(websocket.BinaryMessage, msg); err != nil {
						t.Error(err)
						return
					}
				}
			})
			for i := 2; i < n; i++ {
				wg.Go(func() {
					for seq := range msgs {
						_ = conns[i].SetReadDeadline(time.Now().Add(5 * time.Second))
						_, got, err := conns[i].ReadMessage()
						if err != nil || binary.BigEndian.Uint32(got) != uint32(seq) {
							t.Errorf("subscriber %d message %d: %v", i, seq, err)
							return
						}
					}
				})
			}
			wg.Wait()
		})
	}
}
