package workload

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gorillaws "github.com/gorilla/websocket"
)

func TestEchoReuseReaderGuards(t *testing.T) {
	for _, name := range []string{"MAWS_DIAG_ECHO_NO_WIRE_COUNT", "MAWS_DIAG_ECHO_LOCAL_COUNT", "MAWS_DIAG_ECHO_SEQUENTIAL"} {
		t.Setenv(name, "")
	}
	t.Setenv("MAWS_DIAG_ECHO_REUSE_READ", "1")
	previous := LoadClient()
	t.Cleanup(func() { UseLoadClient(previous) })
	UseLoadClient("gorilla")
	for _, p := range []Params{{Size: 0}, {Size: 1025}, {Size: 1024, Compress: true}} {
		if _, err := echoDiagnosticOptions(p); err == nil {
			t.Fatalf("accepted %+v", p)
		}
	}
	UseLoadClient("maws")
	if _, err := echoDiagnosticOptions(Params{Size: 1024}); err == nil {
		t.Fatal("accepted non-Gorilla client")
	}
	if _, err := newEchoReuseReader(newFastEchoConn(), 4); err == nil {
		t.Fatal("accepted non-Gorilla connection")
	}
}

func openEchoReusePeer(t *testing.T, size int, peer func(*gorillaws.Conn)) *echoReuseReader {
	t.Helper()
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		u := gorillaws.Upgrader{}
		c, err := u.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
		peer(c)
	}))
	c, resp, err := gorillaws.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	closeResp(resp)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	wrapped, err := newEchoReuseReader(c, size)
	if err != nil {
		_ = c.Close()
		server.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Close()
		server.Close()
		select {
		case <-done:
		case <-time.After(4 * time.Second):
			t.Error("peer did not exit")
		}
	})
	return wrapped.(*echoReuseReader)
}

func TestEchoReuseReaderReusesBuffer(t *testing.T) {
	c := openEchoReusePeer(t, 4, func(c *gorillaws.Conn) {
		_ = c.WriteMessage(binaryMessage, []byte("ping"))
		_ = c.WriteMessage(binaryMessage, []byte("pong"))
	})
	typ, first, err := c.ReadMessage()
	if err != nil || typ != binaryMessage || string(first) != "ping" {
		t.Fatalf("first typ=%d msg=%q err=%v", typ, first, err)
	}
	_, second, err := c.ReadMessage()
	if err != nil || string(second) != "pong" || &first[0] != &second[0] {
		t.Fatalf("second msg=%q err=%v, buffer not reused", second, err)
	}
}

func TestEchoReuseReaderFragmentedControl(t *testing.T) {
	c := openEchoReusePeer(t, 4, func(c *gorillaws.Conn) {
		frames := []byte{0x02, 2, 'p', 'i', 0x89, 1, 'x', 0x80, 2, 'n', 'g', 0x82, 4, 'p', 'o', 'n', 'g'}
		_, _ = c.UnderlyingConn().Write(frames)
		_, _, _ = c.ReadMessage()
	})
	pings := 0
	c.SetPingHandler(func(data string) error {
		if data != "x" {
			t.Errorf("ping=%q", data)
		}
		pings++
		return nil
	})
	for _, want := range []string{"ping", "pong"} {
		typ, msg, err := c.ReadMessage()
		if err != nil || typ != binaryMessage || string(msg) != want {
			t.Fatalf("typ=%d msg=%q want=%q err=%v", typ, msg, want, err)
		}
	}
	if pings != 1 {
		t.Fatalf("pings=%d", pings)
	}
}

func TestEchoReuseReaderLengthAndErrors(t *testing.T) {
	cases := []struct {
		name   string
		frames []byte
		want   string
		fail   bool
	}{
		{"short", []byte{0x82, 3, 'p', 'i', 'n'}, "pin", false},
		{"one-extra", []byte{0x82, 5, 'p', 'i', 'n', 'g', '!'}, "", true},
		{"long", []byte{0x82, 8, 'p', 'i', 'n', 'g', 'p', 'o', 'n', 'g'}, "", true},
		{"fragmented-extra", []byte{0x02, 4, 'p', 'i', 'n', 'g', 0x80, 1, '!'}, "", true},
		{"truncated", []byte{0x82, 4, 'p', 'i'}, "", true},
		{"close", []byte{0x88, 2, 3, 232}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := openEchoReusePeer(t, 4, func(c *gorillaws.Conn) {
				_, _ = c.UnderlyingConn().Write(tc.frames)
			})
			_, msg, err := c.ReadMessage()
			if (err != nil) != tc.fail || !tc.fail && string(msg) != tc.want {
				t.Fatalf("msg=%q err=%v", msg, err)
			}
			if tc.fail {
				_, _, nextErr := c.ReadMessage()
				if nextErr != err {
					t.Fatalf("failure not sticky: %v vs %v", err, nextErr)
				}
			}
		})
	}
}

func TestEchoReuseReaderPreservesReadLimit(t *testing.T) {
	c := openEchoReusePeer(t, 4, func(c *gorillaws.Conn) {
		_, _ = c.UnderlyingConn().Write([]byte{0x02, 2, 'p', 'i', 0x80, 2, 'n', 'g'})
	})
	c.SetReadLimit(3)
	_, _, err := c.ReadMessage()
	if !errors.Is(err, gorillaws.ErrReadLimit) {
		t.Fatalf("err=%v, want read limit", err)
	}
}

func TestEchoReuseReaderBothLoops(t *testing.T) {
	for _, sequential := range []bool{false, true} {
		d := echoDiagnostic{sequential: sequential, reuseRead: true}
		t.Run(diagnosticName(d), func(t *testing.T) {
			c := openEchoReusePeer(t, 1024, func(c *gorillaws.Conn) {
				for {
					typ, reader, err := c.NextReader()
					if err != nil {
						return
					}
					msg, err := io.ReadAll(reader)
					if err != nil || c.WriteMessage(typ, msg) != nil {
						return
					}
				}
			})
			ops, total, err := d.loop([]loadConn{c}, make([]byte, 1024), 25*time.Millisecond, nil)
			if err != nil || ops <= 0 || total < ops {
				t.Fatalf("ops=%d total=%d err=%v", ops, total, err)
			}
		})
	}
}
