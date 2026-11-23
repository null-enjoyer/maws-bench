package srv

import (
	"bytes"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lesismal/nbio/nbhttp"
	"github.com/lesismal/nbio/nbhttp/websocket"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(nbioAdapter{}) }

// nbioAdapter is the server adapter for github.com/lesismal/nbio: an epoll event
// loop dispatching frames to OnMessage, with no goroutine-per-conn read loop
type nbioAdapter struct{}

func (nbioAdapter) Name() string { return "nbio" }

func (nbioAdapter) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		Deflate:                 stdlibDeflate(0),
		CanStream:               false,
		SafeCrossGoroutineWrite: true,
		ParallelFanout:          []string{result.BroadcastWriteMessage},
		NoParallelFanout:        "nbio has no prepared broadcast facility",
		BroadcastProbe:          true,
		Notes: []string{
			"epoll event loop (nbhttp.Engine pollers + Upgrader OnMessage); no goroutine-per-conn",
			"serves on the caller's listener via the engine Listen hook (no rebind)",
			"default 120s keepalive read-deadline disabled for parity; idle conns are held open",
			"MaxLoad raised above nbio's 1M default so conns are bounded only by OS fds",
			"permessage-deflate negotiated without context takeover",
		},
	}
}

// nbioMaxInt is the largest value of the platform int, used to clamp the int64
// message-size option into nbio's int-typed MessageLengthLimit
const nbioMaxInt = int(^uint(0) >> 1)

// nbioMsgLimit clamps an int64 message-size option into nbio's int-sized read
// limit, treating non-positive values as "unlimited" (0)
func nbioMsgLimit(n int64) int {
	if n <= 0 {
		return 0
	}
	if n > int64(nbioMaxInt) {
		return nbioMaxInt
	}
	return int(n)
}

// upgrader applies the read-size limit and optional permessage-deflate; the
// default 120s keepalive read-deadline is cleared so idle conns stay open
func (nbioAdapter) upgrader(opt Options) *websocket.Upgrader {
	u := websocket.NewUpgrader()
	u.CheckOrigin = func(*http.Request) bool { return true }
	u.KeepaliveTime = 0
	u.MessageLengthLimit = nbioMsgLimit(opt.MaxMessageSize)
	u.EnableCompression(opt.Compression)
	_ = u.SetCompressionLevel(compressionLevel)
	return u
}

func (a nbioAdapter) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	live := &atomic.Int64{}
	u := a.upgrader(opt)
	u.OnOpen(func(*websocket.Conn) { live.Add(1) })
	u.OnClose(func(*websocket.Conn, error) { live.Add(-1) })
	u.OnMessage(func(c *websocket.Conn, mt websocket.MessageType, data []byte) {
		_ = c.WriteMessage(mt, data)
	})
	return a.serve(ln, u, live)
}

func (a nbioAdapter) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	live := &atomic.Int64{}
	hub := &nbioHub{conns: map[*websocket.Conn]struct{}{}}
	if opt.Fanout != nil {
		hub.fan = newFanoutHub[*websocket.Conn, struct{}](opt.Fanout)
	}
	u := a.upgrader(opt)
	u.OnOpen(func(c *websocket.Conn) { hub.add(c); live.Add(1) })
	u.OnClose(func(c *websocket.Conn, _ error) { hub.remove(c); live.Add(-1) })
	u.OnMessage(func(c *websocket.Conn, mt websocket.MessageType, data []byte) {
		hub.broadcast(c, mt, data)
	})
	return a.serve(ln, u, live)
}

func (a nbioAdapter) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	live := &atomic.Int64{}
	u := a.upgrader(opt)
	u.OnOpen(func(*websocket.Conn) { live.Add(1) })
	u.OnClose(func(*websocket.Conn, error) { live.Add(-1) })
	u.OnMessage(func(*websocket.Conn, websocket.MessageType, []byte) {})
	return a.serve(ln, u, live)
}

// serve hands the caller's listener to the engine via its Listen hook keyed on
// ln.Addr() (nbio normally binds its own); the pollers then own the accepted fds
func (nbioAdapter) serve(ln net.Listener, u *websocket.Upgrader, live *atomic.Int64) (Handle, error) {
	mux := &http.ServeMux{}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = u.Upgrade(w, r, nil)
	})
	engine := nbhttp.NewEngine(nbhttp.Config{
		Network:                 "tcp",
		Addrs:                   []string{ln.Addr().String()},
		Listen:                  func(string, string) (net.Listener, error) { return ln, nil },
		Handler:                 mux,
		ReleaseWebsocketPayload: true,
		SupportServerOnly:       true,
		MaxLoad:                 nbioMaxInt,
	})
	u.Engine = engine
	if err := engine.Start(); err != nil {
		return nil, err
	}
	return &nbioHandle{engine: engine, live: live}, nil
}

// Stopping the engine also closes the listener it was handed
type nbioHandle struct {
	engine *nbhttp.Engine
	live   *atomic.Int64
}

func (h *nbioHandle) Live() int { return int(h.live.Load()) }

func (h *nbioHandle) Close() error { h.engine.Stop(); return nil }

// nbioHub tracks broadcast subscribers; nbio's Conn.WriteMessage is
// concurrency-safe, so no per-conn write mutex is needed
type nbioHub struct {
	mu    sync.RWMutex
	conns map[*websocket.Conn]struct{}
	fan   *fanoutHub[*websocket.Conn, struct{}] // parallel fan-out membership; nil writes serially
}

func (h *nbioHub) add(c *websocket.Conn) {
	if h.fan != nil {
		h.fan.join(c, struct{}{})
		return
	}
	h.mu.Lock()
	h.conns[c] = struct{}{}
	h.mu.Unlock()
}

func (h *nbioHub) remove(c *websocket.Conn) {
	if h.fan != nil {
		h.fan.leave(c)
		return
	}
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

// broadcast fans out to all but the sender with a 5s write deadline; nbio closes
// a connection whose deadline elapses before its buffer drains
func (h *nbioHub) broadcast(from *websocket.Conn, mt websocket.MessageType, data []byte) {
	if mt == websocket.TextMessage {
		// A probe leaves the membership before its echo
		if h.fan != nil {
			h.fan.leave(from)
		} else {
			probeLeave(&h.mu, h.conns, from)
		}
		_ = from.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = from.WriteMessage(mt, data)
		return
	}
	if h.fan != nil {
		owned := bytes.Clone(data)
		h.fan.publish(from, func(c *websocket.Conn, _ struct{}) error {
			_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
			return c.WriteMessage(mt, owned)
		})
		return
	}
	h.mu.RLock()
	for c := range h.conns {
		if c == from {
			continue
		}
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = c.WriteMessage(mt, data)
	}
	h.mu.RUnlock()
}
