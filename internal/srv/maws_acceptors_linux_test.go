//go:build linux

package srv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"golang.org/x/sys/unix"
)

func acceptorTestListener(t *testing.T) *net.TCPListener {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln.(*net.TCPListener)
}

func acceptorTestFD(t *testing.T, ln net.Listener) (int, int) {
	t.Helper()
	raw, err := ln.(*net.TCPListener).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	fd, value := -1, -1
	var optionErr error
	if err := raw.Control(func(n uintptr) {
		fd = int(n)
		value, optionErr = unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT)
	}); err != nil {
		t.Fatal(err)
	}
	if optionErr != nil {
		t.Fatal(optionErr)
	}
	return fd, value
}

func TestEngineReusePortKeepsReservedListener(t *testing.T) {
	for _, count := range []int{1, 2, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			ln := acceptorTestListener(t)
			originalFD, originalOption := acceptorTestFD(t, ln)
			if originalOption != 0 {
				t.Fatalf("initial reuseport=%d", originalOption)
			}
			listeners, err := engineReusePortListeners(ln, count, net.ListenConfig{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				for _, listener := range listeners {
					_ = listener.Close()
				}
			})
			if len(listeners) != count || listeners[0] != ln {
				t.Fatal("reserved listener replaced")
			}
			seen := make(map[int]bool)
			for _, listener := range listeners {
				fd, option := acceptorTestFD(t, listener)
				if seen[fd] || option != 1 || listener.Addr().String() != ln.Addr().String() {
					t.Fatalf("invalid listener group: fd=%d option=%d addr=%v", fd, option, listener.Addr())
				}
				seen[fd] = true
			}
			fd, _ := acceptorTestFD(t, ln)
			if fd != originalFD {
				t.Fatal("original fd changed")
			}
		})
	}
}

func TestEngineReusePortBindFailureRollsBack(t *testing.T) {
	ln := acceptorTestListener(t)
	want := errors.New("bind failure")
	var created net.Listener
	calls := 0
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var optionErr error
		if err := raw.Control(func(fd uintptr) { optionErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1) }); err != nil {
			return err
		}
		return optionErr
	}}
	listeners, err := joinEngineReusePortGroup(ln, 4, func(network, addr string) (net.Listener, error) {
		calls++
		if calls == 2 {
			return nil, want
		}
		var err error
		created, err = config.Listen(context.Background(), network, addr)
		return created, err
	})
	if listeners != nil || !errors.Is(err, want) || calls != 2 {
		t.Fatalf("rollback result: %v %v calls=%d", listeners, err, calls)
	}
	if _, err = created.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("new listener leaked: %v", err)
	}
	_, option := acceptorTestFD(t, ln)
	if option != 0 {
		t.Fatalf("original option not restored: %d", option)
	}
	accepted := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if c != nil {
			_ = c.Close()
		}
		accepted <- err
	}()
	c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	select {
	case err := <-accepted:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("original listener no longer accepts")
	}
}

func TestEngineReusePortDistributesToEveryListener(t *testing.T) {
	ln := acceptorTestListener(t)
	listeners, err := engineReusePortListeners(ln, 4, net.ListenConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	t.Cleanup(func() {
		for _, listener := range listeners {
			_ = listener.Close()
		}
		workers.Wait()
	})
	for i, listener := range listeners {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				c, err := listener.Accept()
				if err != nil {
					return
				}
				_ = c.SetWriteDeadline(time.Now().Add(time.Second))
				_, _ = c.Write([]byte{byte(i)})
				_ = c.Close()
			}
		}()
	}
	var counts [4]int
	for i := 0; i < 256; i++ {
		c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		var id [1]byte
		_, err = io.ReadFull(c, id[:])
		_ = c.Close()
		if err != nil {
			t.Fatal(err)
		}
		if int(id[0]) >= len(counts) {
			t.Fatalf("invalid listener index %d", id[0])
		}
		counts[id[0]]++
	}
	for i, count := range counts {
		if count == 0 {
			t.Fatalf("listener %d never accepted: %v", i, counts)
		}
	}
	t.Logf("accepted connections by listener: %v", counts)
}

func TestEngineReusePortRejectsClosedListener(t *testing.T) {
	ln := acceptorTestListener(t)
	_ = ln.Close()
	if listeners, err := engineReusePortListeners(ln, 4, net.ListenConfig{}); err == nil || listeners != nil {
		t.Fatalf("closed listener accepted: %v %v", listeners, err)
	}
}

func TestEngineAcceptorLifecycle(t *testing.T) {
	for _, admission := range []string{"http", "direct"} {
		for _, acceptors := range []int{0, 1, 2, 4} {
			t.Run(fmt.Sprintf("%s/%d", admission, acceptors), func(t *testing.T) {
				ln := acceptorTestListener(t)
				handle, err := (mawsEngine{}).ServeEcho(ln, Options{Engine: result.EngineMethod{Admission: admission, Acceptors: acceptors, Workers: 2}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = handle.Close() })
				h := handle.(*engineHandle)
				count := max(1, acceptors)
				if len(h.listeners) != count || h.EngineShards() != 2 {
					t.Fatalf("listeners=%d shards=%d", len(h.listeners), h.EngineShards())
				}
				if acceptors == 0 {
					_, option := acceptorTestFD(t, ln)
					if option != 0 {
						t.Fatal("default enabled reuseport")
					}
				}
				clients := make([]*websocket.Conn, 0, 16)
				t.Cleanup(func() {
					for _, c := range clients {
						_ = c.Close()
					}
				})
				for i := 0; i < 16; i++ {
					c, resp, err := websocket.DefaultDialer.Dial("ws://"+ln.Addr().String()+"/", nil)
					if err != nil {
						t.Fatal(err)
					}
					_ = resp.Body.Close()
					clients = append(clients, c)
					_ = c.SetWriteDeadline(time.Now().Add(time.Second))
					_ = c.SetReadDeadline(time.Now().Add(time.Second))
					if err = c.WriteMessage(websocket.BinaryMessage, []byte("ping")); err != nil {
						t.Fatal(err)
					}
					typ, data, err := c.ReadMessage()
					if err != nil || typ != websocket.BinaryMessage || string(data) != "ping" {
						t.Fatalf("echo: %d %q %v", typ, data, err)
					}
				}
				if h.Live() != len(clients) {
					t.Fatalf("live=%d", h.Live())
				}
				if err = h.Close(); err != nil {
					t.Fatal(err)
				}
				if h.Live() != 0 {
					t.Fatalf("live after close=%d", h.Live())
				}
				for _, c := range clients {
					_, _, err = c.ReadMessage()
					if err == nil {
						t.Fatal("client not closed")
					}
					if e, ok := err.(net.Error); ok && e.Timeout() {
						t.Fatal("client close timed out")
					}
				}
				for _, listener := range h.listeners {
					if _, err = listener.Accept(); !errors.Is(err, net.ErrClosed) {
						t.Fatalf("listener not closed: %v", err)
					}
				}
				if err = h.Close(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestEngineAcceptorStartupErrorClosesListener(t *testing.T) {
	ln := acceptorTestListener(t)
	if h, err := (mawsEngine{}).ServeEcho(ln, Options{Engine: result.EngineMethod{Acceptors: -1}}); err == nil || h != nil {
		t.Fatalf("invalid count accepted: %v %v", h, err)
	}
	if _, err := ln.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("startup leaked listener: %v", err)
	}
}

func TestUnsupportedAdmissionClosesListenerBeforeStartup(t *testing.T) {
	tcp := acceptorTestListener(t)
	wrapped := struct{ net.Listener }{tcp}
	opt := Options{Engine: result.EngineMethod{Admission: "native", Acceptors: 2}}
	if h, err := (mawsEngine{}).ServeEcho(wrapped, opt); err == nil || h != nil {
		t.Fatalf("unsupported admission accepted: handle=%v error=%v", h, err)
	}
	if _, err := tcp.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("startup leaked listener: %v", err)
	}
}

func TestDirectListenerFailureReachesHandleClose(t *testing.T) {
	ln := acceptorTestListener(t)
	opt := Options{Engine: result.EngineMethod{Admission: "direct", Workers: 1, Acceptors: 2}}
	handle, err := (mawsEngine{}).ServeEcho(ln, opt)
	if err != nil {
		t.Fatal(err)
	}
	h := handle.(*engineHandle)
	t.Cleanup(func() { _ = h.Close() })
	// Stop the listeners while the adapter still owns a running Engine. A
	// benchmark with fewer active acceptors must fail when the child exits.
	for _, l := range h.listeners {
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
	h.servers.Wait()
	if err := h.Close(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("lost asynchronous listener failure: %v", err)
	}
}
