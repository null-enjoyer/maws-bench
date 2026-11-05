package workload

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	gorillaws "github.com/gorilla/websocket"
)

func TestIdleDialDisablesKeepAlive(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := gorillaws.Upgrader{}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, _, _ = c.ReadMessage()
	}))
	defer server.Close()
	original := LoadClient()
	defer UseLoadClient(original)
	for _, kind := range []string{"gorilla", "maws"} {
		UseLoadClient(kind)
		c, err := dialFrom("ws"+strings.TrimPrefix(server.URL, "http"), "127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		var conn net.Conn
		switch typed := c.(type) {
		case *gorillaws.Conn:
			conn = typed.UnderlyingConn()
		case mawsConn:
			conn = typed.c.NetConn()
		default:
			t.Fatalf("unexpected load client %T", c)
		}
		got := keepAliveOption(t, conn)
		_ = c.Close()
		if got != 0 {
			t.Fatalf("%s idle SO_KEEPALIVE=%d", kind, got)
		}
	}
	dialer, err := baseDialer("")
	if err != nil {
		t.Fatal(err)
	}
	c, err := dialer.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := keepAliveOption(t, c); got != 1 {
		t.Fatalf("non-idle SO_KEEPALIVE=%d, want default enabled", got)
	}
}

func keepAliveOption(t *testing.T, conn net.Conn) int {
	t.Helper()
	raw, err := conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	value := -1
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		value, optionErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
	}); err != nil {
		t.Fatal(err)
	}
	if optionErr != nil {
		t.Fatal(optionErr)
	}
	return value
}
