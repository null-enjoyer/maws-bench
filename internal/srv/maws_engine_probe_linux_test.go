//go:build linux

package srv

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws"
)

// TestEngineSerialProbeSharesTheFanoutReadLock holds the Engine hub's read lock
// as a running serial fan-out does: after its first message a probe's echoes
// must not wait for it
func TestEngineSerialProbeSharesTheFanoutReadLock(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hub := &mawsEngineHub{conns: map[*maws.Conn]struct{}{}}
	h, err := mawsEngine{}.serve(ln, Options{MaxMessageSize: 1 << 20}, hub)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	d := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	c, resp, err := d.Dial("ws://"+ServerAddr(h, ln).String()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	defer func() { _ = c.Close() }()
	deadline := time.Now().Add(3 * time.Second)
	for h.Live() != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	probeEcho(t, c, "hello")
	hub.mu.RLock()
	defer hub.mu.RUnlock()
	for k := range 3 {
		start := time.Now()
		probeEcho(t, c, fmt.Sprintf("tick %d", k))
		if d := time.Since(start); d > time.Second {
			t.Fatalf("probe echo took %s behind the fan-out's read lock", d)
		}
	}
}
