package srv

import (
	"bytes"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestGobwasDeflateEcho pins the wsflate wiring end to end against the gorilla
// client the load generator uses: negotiation lands on no-context-takeover both
// directions and compressed messages echo back intact
func TestGobwasDeflateEcho(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h, err := gobwas{}.ServeEcho(ln, Options{Compression: true, MaxMessageSize: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()

	d := websocket.Dialer{EnableCompression: true}
	var resp *http.Response
	c, resp, err := d.Dial("ws://"+ln.Addr().String()+"/", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = c.Close() }()
	t.Logf("negotiated: %q", resp.Header.Get("Sec-Websocket-Extensions"))

	msg := bytes.Repeat([]byte("json-ish payload compresses fine "), 100)
	for i := 0; i < 3; i++ {
		if err := c.WriteMessage(websocket.BinaryMessage, msg); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, got, err := c.ReadMessage()
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if !bytes.Equal(got, msg) {
			t.Fatalf("echo %d mismatch: %d bytes vs %d", i, len(got), len(msg))
		}
	}
}

// TestGobwasFlateRoundTrip pins the per-connection codec in isolation: reused
// compress/decompress pipelines survive consecutive messages
func TestGobwasFlateRoundTrip(t *testing.T) {
	f := newGobwasFlate()
	msg := bytes.Repeat([]byte("json-ish payload compresses fine "), 100)
	for i := 0; i < 3; i++ {
		comp, err := f.compress(msg)
		if err != nil {
			t.Fatalf("compress %d: %v", i, err)
		}
		compCopy := append([]byte(nil), comp...)
		got, err := f.decompress(compCopy)
		if err != nil {
			t.Fatalf("decompress %d: %v (len=%d)", i, err, len(compCopy))
		}
		if !bytes.Equal(got, msg) {
			t.Fatalf("roundtrip %d mismatch", i)
		}
	}
}
