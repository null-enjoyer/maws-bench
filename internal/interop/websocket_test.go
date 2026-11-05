package interop

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coder "github.com/coder/websocket"
	"github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws"
)

const messageLimit = 1 << 20

type serverCase struct {
	name    string
	tls     bool
	handler func(*testing.T) http.Handler
}

var servers = []serverCase{
	{name: "conn", handler: blockingEcho},
	{name: "conn-tls", tls: true, handler: blockingEcho},
}

func blockingEcho(*testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := maws.Upgrader{Compression: true, MaxMessageSize: messageLimit}
		c, err := u.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			typ, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err := c.WriteMessage(typ, data); err != nil {
				return
			}
		}
	})
}

func TestIndependentClients(t *testing.T) {
	for _, tc := range servers {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewUnstartedServer(tc.handler(t))
			if tc.tls {
				s.StartTLS()
			} else {
				s.Start()
			}
			t.Cleanup(s.Close)
			url := "ws" + strings.TrimPrefix(s.URL, "http")
			t.Run("gorilla", func(t *testing.T) { gorillaClient(t, url, s.Client()) })
			t.Run("coder", func(t *testing.T) { coderClient(t, url, s.Client()) })
		})
	}
}

func gorillaClient(t *testing.T, url string, client *http.Client) {
	t.Helper()
	d := websocket.Dialer{EnableCompression: true, WriteBufferSize: 256,
		TLSClientConfig: client.Transport.(*http.Transport).TLSClientConfig}
	c, resp, err := d.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	defer resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Sec-WebSocket-Extensions"), "permessage-deflate") {
		t.Fatal("compression was not negotiated")
	}
	c.SetReadLimit(2 * messageLimit)
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	pong := false
	c.SetPongHandler(func(data string) error { pong = data == "probe"; return nil })
	if err := c.WriteControl(websocket.PingMessage, []byte("probe"), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, compressed := range []bool{false, true} {
		c.EnableWriteCompression(compressed)
		data := bytes.Repeat([]byte("fragmented message "), 16384)
		w, err := c.NextWriter(websocket.BinaryMessage)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		typ, got, err := c.ReadMessage()
		if err != nil || typ != websocket.BinaryMessage || !bytes.Equal(got, data) {
			t.Fatalf("compressed=%t echo: type=%d bytes=%d err=%v", compressed, typ, len(got), err)
		}
	}
	if !pong {
		t.Fatal("ping was not answered")
	}
	if err := c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1000, "done"), time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("close reply: %v", err)
	}
}

func coderClient(t *testing.T, url string, client *http.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, resp, err := coder.Dial(ctx, url, &coder.DialOptions{
		HTTPClient: client, CompressionMode: coder.CompressionNoContextTakeover, CompressionThreshold: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if !strings.Contains(resp.Header.Get("Sec-WebSocket-Extensions"), "permessage-deflate") {
		t.Fatal("compression was not negotiated")
	}
	c.SetReadLimit(2 * messageLimit)
	data := bytes.Repeat([]byte("UTF-8: \xe2\x98\x83 "), 16384)
	if err := c.Write(ctx, coder.MessageText, data); err != nil {
		t.Fatal(err)
	}
	typ, got, err := c.Read(ctx)
	if err != nil || typ != coder.MessageText || !bytes.Equal(got, data) {
		t.Fatalf("text echo: type=%d bytes=%d err=%v", typ, len(got), err)
	}
	if err := c.Write(ctx, coder.MessageBinary, bytes.Repeat([]byte("x"), messageLimit+1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); coder.CloseStatus(err) != coder.StatusMessageTooBig {
		t.Fatalf("decompressed-size rejection: %v", err)
	}
}
