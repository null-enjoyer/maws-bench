package srv

import (
	"bytes"
	"compress/flate"
	"io"
	"math/rand"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gobwas/ws"
	"github.com/gorilla/websocket"
	kpflate "github.com/klauspost/compress/flate"
)

// maws records its own inbound decoder except in compatibility builds for a
// core whose factory also decoded; peers decode with their configured codec
func TestDeflateInboundDecoder(t *testing.T) {
	for _, lib := range []string{"maws-conn", "maws-engine-klauspost", "maws-stream-klauspost", "gws", "gobwas"} {
		a, err := Get(lib)
		if err != nil {
			t.Fatal(err)
		}
		want := ""
		if strings.HasPrefix(lib, "maws") {
			want = mawsInbound
		}
		if got := a.Caps().Deflate.Inbound; got != want {
			t.Errorf("%s inbound = %q, want %q", lib, got, want)
		}
	}
}

func TestMAWSCompressionVariants(t *testing.T) {
	for _, a := range []mawsConn{{}, {klauspost: true}} {
		if got := a.up(Options{}).FlateFactory != nil; got != a.klauspost {
			t.Fatalf("%s custom factory = %v", a.Name(), got)
		}
	}
	for _, a := range []mawsStream{{}, {klauspost: true}} {
		if got := a.up(Options{}).FlateFactory != nil; got != a.klauspost {
			t.Fatalf("%s custom factory = %v", a.Name(), got)
		}
	}
	for _, key := range []string{"maws-conn", "maws-stream", "maws-engine"} {
		for _, suffix := range []string{"", "-klauspost"} {
			a, err := Get(key + suffix)
			if err != nil {
				t.Fatal(err)
			}
			if a.Caps().CompressionOnly != (suffix != "") {
				t.Fatalf("%s compression-only = %v", a.Name(), a.Caps().CompressionOnly)
			}
			profile, err := CompressionProfileFor(a.Name(), "gorilla")
			if err != nil {
				t.Fatal(err)
			}
			codec := "compress/flate"
			if suffix != "" {
				codec = "github.com/klauspost/compress/flate"
			}
			if profile.Server.Codec != codec || profile.Client.Codec != "compress/flate" || profile.ClientLibrary != "gorilla" {
				t.Fatalf("%s profile = %+v", a.Name(), profile)
			}
		}
	}
}

func TestAdapterDeflateWireProfile(t *testing.T) {
	random := make([]byte, 4096)
	_, _ = rand.New(rand.NewSource(1)).Read(random)
	for _, key := range Keys() {
		if runtime.GOOS != "linux" && strings.HasPrefix(key, "maws-engine") {
			continue
		}
		t.Run(key, func(t *testing.T) {
			a, err := Get(key)
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			h, err := a.ServeEcho(ln, Options{Compression: true, MaxMessageSize: 1 << 20})
			if err != nil {
				_ = ln.Close()
				t.Fatal(err)
			}
			defer func() { _ = h.Close() }()
			var wire *capturedConn
			d := websocket.Dialer{
				EnableCompression: true,
				NetDial: func(network, addr string) (net.Conn, error) {
					c, err := net.Dial(network, addr)
					if err != nil {
						return nil, err
					}
					wire = &capturedConn{Conn: c}
					return wire, nil
				},
			}
			c, resp, err := d.Dial("ws://"+ServerAddr(h, ln).String()+"/", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Close() }()
			defer func() { _ = resp.Body.Close() }()
			ext := resp.Header.Get("Sec-WebSocket-Extensions")
			for _, flag := range []string{"permessage-deflate", "server_no_context_takeover", "client_no_context_takeover"} {
				if !strings.Contains(ext, flag) {
					t.Fatalf("negotiated %q lacks %s", ext, flag)
				}
			}
			for _, sample := range []struct {
				name string
				data []byte
			}{
				{"tiny", []byte("x")},
				{"json", bytes.Repeat([]byte(`{"event":"update","value":123},`), 128)},
				{"random", random},
			} {
				wire.reset()
				_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
				if err := c.WriteMessage(websocket.BinaryMessage, sample.data); err != nil {
					t.Fatalf("%s write: %v", sample.name, err)
				}
				_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
				_, got, err := c.ReadMessage()
				if err != nil || !bytes.Equal(got, sample.data) {
					t.Fatalf("%s echo: len=%d err=%v", sample.name, len(got), err)
				}
				in, out := wire.snapshot()
				serverBody, serverRSV1 := deflateWireBody(t, in, false)
				clientBody, clientRSV1 := deflateWireBody(t, out, true)
				settings := a.Caps().Deflate
				if settings.Level != 1 || settings.WindowBits != 15 || settings.ContextTakeover {
					t.Fatalf("unexpected declared compression policy: %+v", settings)
				}
				want := compressWireBody(t, sample.data, settings.Codec)
				wantRSV1 := !settings.SkipIfNotSmaller || len(want) < len(sample.data)
				if !wantRSV1 {
					want = sample.data
				}
				if serverRSV1 != wantRSV1 || !bytes.Equal(serverBody, want) {
					t.Fatalf("%s server wire differs from %s level %d: rsv1=%v want=%v body=%d want=%d", sample.name, settings.Codec, settings.Level, serverRSV1, wantRSV1, len(serverBody), len(want))
				}
				if !clientRSV1 || !bytes.Equal(clientBody, compressWireBody(t, sample.data, "compress/flate")) {
					t.Fatalf("%s neutral client wire differs from stdlib level 1", sample.name)
				}
				t.Logf("%s codec=%s version=%s level=%d threshold=%d window=%d takeover=%v skip_if_not_smaller=%v extension=%q logical=%d server_rsv1=%v server_wire=%d client_wire=%d logical/server_wire=%.3f", sample.name, settings.Codec, settings.Version, settings.Level, settings.ThresholdBytes, settings.WindowBits, settings.ContextTakeover, settings.SkipIfNotSmaller, ext, len(sample.data), serverRSV1, len(in), len(out), float64(len(sample.data))/float64(len(in)))
			}
		})
	}
}

func compressWireBody(t *testing.T, data []byte, codec string) []byte {
	t.Helper()
	var buf bytes.Buffer
	var fw interface {
		io.Writer
		Flush() error
		Close() error
	}
	var err error
	switch codec {
	case "github.com/klauspost/compress/flate":
		fw, err = kpflate.NewWriter(&buf, compressionLevel)
	case "compress/flate":
		fw, err = flate.NewWriter(&buf, compressionLevel)
	default:
		t.Fatalf("unknown codec %q", codec)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fw.Close() }()
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := fw.Flush(); err != nil {
		t.Fatal(err)
	}
	return bytes.Clone(buf.Bytes()[:buf.Len()-4])
}

func deflateWireBody(t *testing.T, data []byte, masked bool) ([]byte, bool) {
	t.Helper()
	r := bytes.NewReader(data)
	var body []byte
	var compressed bool
	first := true
	for r.Len() > 0 {
		frame, err := ws.ReadFrame(r)
		if err != nil {
			t.Fatal(err)
		}
		if frame.Header.Masked != masked {
			t.Fatalf("masked = %v, want %v", frame.Header.Masked, masked)
		}
		if frame.Header.Masked {
			ws.Cipher(frame.Payload, frame.Header.Mask, 0)
		}
		if first {
			compressed = frame.Header.Rsv1()
			first = false
		}
		body = append(body, frame.Payload...)
	}
	return body, compressed
}

type capturedConn struct {
	net.Conn
	mu      sync.Mutex
	in, out []byte
}

func (c *capturedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	c.in = append(c.in, p[:n]...)
	c.mu.Unlock()
	return n, err
}

func (c *capturedConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.mu.Lock()
	c.out = append(c.out, p[:n]...)
	c.mu.Unlock()
	return n, err
}

func (c *capturedConn) reset() {
	c.mu.Lock()
	c.in, c.out = nil, nil
	c.mu.Unlock()
}

func (c *capturedConn) snapshot() ([]byte, []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.in), bytes.Clone(c.out)
}
