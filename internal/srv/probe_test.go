package srv

import (
	"encoding/binary"
	"fmt"
	"net"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// TestProbeLeaveSharesTheFanoutReadLock checks that a probe that already left
// never waits for a serial fan-out holding the hub's read lock
func TestProbeLeaveSharesTheFanoutReadLock(t *testing.T) {
	var mu sync.RWMutex
	conns := map[int]string{1: "member"}
	mu.RLock() // a running serial fan-out
	done := make(chan bool)
	go func() {
		_, member := probeLeave(&mu, conns, 2)
		done <- member
	}()
	select {
	case member := <-done:
		if member {
			t.Fatal("non-member reported as member")
		}
	case <-time.After(time.Second):
		t.Fatal("non-member probe waited for the fan-out's read lock")
	}
	go func() {
		_, member := probeLeave(&mu, conns, 1)
		done <- member
	}()
	select {
	case <-done:
		t.Fatal("member left while the fan-out held the read lock")
	case <-time.After(20 * time.Millisecond):
	}
	mu.RUnlock()
	if v, member := <-done, len(conns); !v || member != 0 {
		t.Fatalf("member leave = %v, %d members left", v, member)
	}
}

// TestSerialProbeEchoes runs the probe role on every supporting adapter with
// serial fan-out: the probe gets only its echoes while broadcasts flow, and the
// subscribers get every broadcast
func TestSerialProbeEchoes(t *testing.T) {
	for _, name := range Keys() {
		a, _ := Get(name)
		if !a.Caps().BroadcastProbe || a.Caps().CompressionOnly || runtime.GOOS != "linux" && name == "maws-engine" || raceEnabled && name == "nbio" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			h, conns := serveProbeTest(t, a, 5)
			probe, pub, subs := conns[0], conns[1], conns[2:]
			probeEcho(t, probe, "hello")
			const msgs = 30
			var wg sync.WaitGroup
			wg.Go(func() {
				msg := make([]byte, 1024)
				for seq := range msgs {
					binary.BigEndian.PutUint32(msg, uint32(seq))
					_ = pub.SetWriteDeadline(time.Now().Add(3 * time.Second))
					if err := pub.WriteMessage(websocket.BinaryMessage, msg); err != nil {
						t.Error(err)
						return
					}
				}
			})
			for i, c := range subs {
				wg.Go(func() {
					for seq := range msgs {
						_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
						_, got, err := c.ReadMessage()
						if err != nil || binary.BigEndian.Uint32(got) != uint32(seq) {
							t.Errorf("subscriber %d message %d: %v", i, seq, err)
							return
						}
					}
				})
			}
			for k := range 20 {
				probeEcho(t, probe, fmt.Sprintf("tick %d", k))
			}
			wg.Wait()
			_ = h
		})
	}
}

// TestSerialProbeDoesNotWaitForStalledFanout stalls a serial fan-out on a
// subscriber that never reads, on adapters whose writes block until their 5 s
// deadline: the probe's echoes still return promptly
func TestSerialProbeDoesNotWaitForStalledFanout(t *testing.T) {
	for _, name := range []string{"gorilla", "maws-conn", "gws"} {
		a, _ := Get(name)
		t.Run(name, func(t *testing.T) {
			_, conns := serveProbeTest(t, a, 3)
			probe, pub := conns[0], conns[1]
			probeEcho(t, probe, "hello")
			// conns[2] never reads; 64 MiB fills its socket buffers and stalls the fan-out
			stalled := make(chan struct{})
			go func() {
				msg := make([]byte, 1<<20)
				for range 64 {
					_ = pub.SetWriteDeadline(time.Now().Add(10 * time.Second))
					if pub.WriteMessage(websocket.BinaryMessage, msg) != nil {
						break
					}
				}
				close(stalled)
			}()
			time.Sleep(500 * time.Millisecond)
			select {
			case <-stalled:
				t.Skip("fan-out did not stall")
			default:
			}
			for k := range 5 {
				start := time.Now()
				probeEcho(t, probe, fmt.Sprintf("tick %d", k))
				if d := time.Since(start); d > time.Second {
					t.Fatalf("probe echo took %s behind the stalled fan-out", d)
				}
			}
		})
	}
}

func serveProbeTest(t *testing.T, a Adapter, n int) (Handle, []*websocket.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.ServeBroadcast(ln, Options{MaxMessageSize: 64 << 20, Broadcast: result.BroadcastWriteMessage})
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	d := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	url := "ws://" + ServerAddr(h, ln).String() + "/"
	conns := make([]*websocket.Conn, n)
	for i := range conns {
		c, resp, err := d.Dial(url, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		t.Cleanup(func() { _ = c.Close() })
		conns[i] = c
	}
	deadline := time.Now().Add(3 * time.Second)
	for h.Live() != n && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if h.Live() != n {
		t.Fatalf("live = %d", h.Live())
	}
	return h, conns
}

// probeEcho sends one text message and requires its echo as the next message
func probeEcho(t *testing.T, c *websocket.Conn, text string) {
	t.Helper()
	_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := c.WriteMessage(websocket.TextMessage, []byte(text)); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	typ, got, err := c.ReadMessage()
	if err != nil || typ != websocket.TextMessage || string(got) != text {
		t.Fatalf("probe %q: type %d %q %v", text, typ, got, err)
	}
}
