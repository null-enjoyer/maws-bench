package srv

import (
	"context"
	"net"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// acceptedKeepAlive finds this process's socket whose peer is client and reads its options
func acceptedKeepAlive(t *testing.T, client *net.TCPAddr) (enabled, idle int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		entries, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			fd, err := strconv.Atoi(entry.Name())
			if err != nil {
				continue
			}
			peer, err := syscall.Getpeername(fd)
			if err != nil {
				continue
			}
			in4, ok := peer.(*syscall.SockaddrInet4)
			if !ok || in4.Port != client.Port || !net.IP(in4.Addr[:]).Equal(client.IP) {
				continue
			}
			local, err := syscall.Getsockname(fd)
			if l4, ok := local.(*syscall.SockaddrInet4); err != nil || !ok || l4.Port == client.Port {
				continue
			}
			enabled, err = syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
			if err != nil {
				t.Fatal(err)
			}
			idle, _ = syscall.GetsockoptInt(fd, syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE)
			return enabled, idle
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no accepted socket for client %s", client)
	return 0, 0
}

func TestAcceptedSocketKeepAlivePolicy(t *testing.T) {
	type variant struct {
		lib    string
		engine result.EngineMethod
	}
	var variants []variant
	for _, lib := range Keys() {
		a, _ := Get(lib)
		if a.Caps().CompressionOnly {
			continue
		}
		if result.EngineProvider(lib) {
			for _, admission := range []string{"http", "direct"} {
				for _, acceptors := range []int{0, 2} {
					variants = append(variants, variant{lib, result.EngineMethod{Admission: admission, Acceptors: acceptors, Workers: 2, Spin: "disabled"}})
				}
			}
			continue
		}
		variants = append(variants, variant{lib: lib})
	}
	policies := []string{result.KeepAliveAdapterDefault, result.KeepAliveDisabled, result.KeepAliveEnabled15s}
	for _, v := range variants {
		for _, policy := range policies {
			name := v.lib + "/" + v.engine.Admission + strconv.Itoa(v.engine.Acceptors) + "/" + policy
			t.Run(name, func(t *testing.T) {
				config, err := ListenConfig(policy)
				if err != nil {
					t.Fatal(err)
				}
				ln, err := config.Listen(context.Background(), "tcp4", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				a, _ := Get(v.lib)
				h, err := a.ServeEcho(ln, Options{Engine: v.engine, MaxMessageSize: 1 << 20, KeepAlive: policy})
				if err != nil {
					_ = ln.Close()
					t.Fatal(err)
				}
				defer func() { _ = h.Close() }()
				dialer := websocket.Dialer{NetDialContext: (&net.Dialer{KeepAlive: -1}).DialContext, HandshakeTimeout: 3 * time.Second}
				// Several connections reach every reuseport listener with high probability
				for range 4 {
					c, resp, err := dialer.Dial("ws://"+ServerAddr(h, ln).String()+"/", nil)
					if err != nil {
						t.Fatal(err)
					}
					_ = resp.Body.Close()
					_ = c.NetConn().SetDeadline(time.Now().Add(3 * time.Second))
					if err := c.WriteMessage(websocket.BinaryMessage, []byte("ping")); err != nil {
						t.Fatal(err)
					}
					if _, _, err := c.ReadMessage(); err != nil {
						t.Fatal(err)
					}
					enabled, idle := acceptedKeepAlive(t, c.LocalAddr().(*net.TCPAddr))
					_ = c.Close()
					want := 0
					if ExpectKeepAlive(v.lib, policy) {
						want = 1
					}
					if enabled != want || (want == 1 && idle != 15) {
						t.Fatalf("SO_KEEPALIVE=%d TCP_KEEPIDLE=%d, want %d (%s)", enabled, idle, want, EffectiveKeepAlive(v.lib, policy))
					}
				}
			})
		}
	}
}
