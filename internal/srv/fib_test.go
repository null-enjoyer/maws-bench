package srv

import (
	"bytes"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestFibNativeListenerAndLifecycle(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h, err := (fibAdapter{}).ServeEcho(ln, Options{MaxMessageSize: 2 << 20})
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	addr := ServerAddr(h, ln)
	if addr.String() == ln.Addr().String() {
		t.Fatal("native listener reused the caller's reserved port")
	}
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("reserved listener was not released: %v", err)
	}
	c, resp, err := websocket.DefaultDialer.Dial("ws://"+addr.String()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = resp.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for h.Live() != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if h.Live() != 1 {
		t.Fatalf("live after successful upgrade = %d", h.Live())
	}
	want := bytes.Repeat([]byte("payload-"), 1<<17)
	_ = c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := c.WriteMessage(websocket.BinaryMessage, want); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	typ, got, err := c.ReadMessage()
	if err != nil || typ != websocket.BinaryMessage || !bytes.Equal(got, want) {
		t.Fatalf("large fragmented echo: type=%d size=%d err=%v", typ, len(got), err)
	}
	_ = c.Close()
	deadline = time.Now().Add(3 * time.Second)
	for h.Live() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if h.Live() != 0 {
		t.Fatalf("live after transport close = %d", h.Live())
	}
	active, resp, err := websocket.DefaultDialer.Dial("ws://"+addr.String()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = active.Close() }()
	_ = resp.Body.Close()
	_ = active.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := active.ReadMessage(); err == nil {
		t.Fatal("connection remained readable after engine close")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatalf("engine close left an active connection open: %v", err)
	}
	if h.Live() != 0 {
		t.Fatalf("live after engine close = %d", h.Live())
	}
	if err := h.Close(); err != nil {
		t.Fatalf("repeated close: %v", err)
	}
}

func TestFibRepeatedShutdown(t *testing.T) {
	for i := 0; i < 32; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		h, err := (fibAdapter{}).ServeIdle(ln, Options{})
		if err != nil {
			_ = ln.Close()
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- h.Close() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("shutdown %d: %v", i, err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("shutdown %d did not finish", i)
		}
	}
}
