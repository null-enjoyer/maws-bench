package srv

import (
	"bytes"
	"fmt"
	"net"
	"runtime"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// TestPreparedBroadcastFacilities pins which adapters offer the prepared method,
// so none silently gains or loses an equivalent facility
func TestPreparedBroadcastFacilities(t *testing.T) {
	for _, name := range []string{"nbio", "coder", "coder-stream", "gobwas"} {
		a, err := Get(name)
		if err != nil {
			t.Fatal(err)
		}
		if f := a.Caps().PreparedBroadcast; f != "" {
			t.Fatalf("%s declares prepared broadcast %q", name, f)
		}
	}
	for _, name := range []string{"fib", "gws", "gorilla", "gorilla-stream"} {
		a, err := Get(name)
		if err != nil {
			t.Fatal(err)
		}
		if a.Caps().PreparedBroadcast == "" {
			t.Fatalf("%s lost its prepared broadcast facility", name)
		}
	}
	for _, name := range []string{"maws-conn", "maws-stream", "maws-engine", "maws-conn-klauspost", "maws-stream-klauspost", "maws-engine-klauspost"} {
		a, err := Get(name)
		if err != nil {
			t.Fatal(err)
		}
		if a.Caps().PreparedBroadcast != mawsPrepared {
			t.Fatalf("%s prepared facility %q, want %q", name, a.Caps().PreparedBroadcast, mawsPrepared)
		}
	}
}

// TestPreparedBroadcastDelivers runs each prepared facility end to end with
// raw and compressed subscribers
func TestPreparedBroadcastDelivers(t *testing.T) {
	for _, name := range Keys() {
		a, _ := Get(name)
		if a.Caps().PreparedBroadcast == "" {
			continue
		}
		if runtime.GOOS != "linux" && (name == "maws-engine" || name == "maws-engine-klauspost") {
			continue
		}
		for _, compress := range []bool{false, true} {
			if a.Caps().CompressionOnly && !compress {
				continue
			}
			t.Run(fmt.Sprintf("%s/compress=%v", name, compress), func(t *testing.T) {
				preparedBroadcastRoundTrip(t, a, compress)
			})
		}
	}
}

func preparedBroadcastRoundTrip(t *testing.T, a Adapter, compress bool) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.ServeBroadcast(ln, Options{Compression: compress, MaxMessageSize: 1 << 20, Broadcast: result.BroadcastPrepared})
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	d := websocket.Dialer{EnableCompression: compress, HandshakeTimeout: 3 * time.Second}
	url := "ws://" + ServerAddr(h, ln).String() + "/"
	conns := make([]*websocket.Conn, 4)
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
	for h.Live() != len(conns) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if h.Live() != len(conns) {
		t.Fatalf("live = %d", h.Live())
	}
	pub := conns[0]
	msgs := make([][]byte, 3)
	for i := range msgs {
		msgs[i] = bytes.Repeat([]byte(fmt.Sprintf(`{"seq":%d,"v":"prepared"}`, i)), 700)
		_ = pub.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if err := pub.WriteMessage(websocket.BinaryMessage, msgs[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range conns[1:] {
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		for j, want := range msgs {
			typ, got, err := c.ReadMessage()
			if err != nil || typ != websocket.BinaryMessage || !bytes.Equal(got, want) {
				t.Fatalf("subscriber %d message %d: type %d len %d err %v", i, j, typ, len(got), err)
			}
		}
	}
}
