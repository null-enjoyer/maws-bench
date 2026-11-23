package srv

import (
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	gorillaws "github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(gorillaStream{}) }

// gorillaStream is a streaming-write variant of gorilla: echo copies through
// NextReader/NextWriter instead of buffering; broadcast and idle mirror gorilla
type gorillaStream struct{}

func (gorillaStream) Name() string { return "gorilla-stream" }

func (gorillaStream) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		Deflate:                 stdlibDeflate(0),
		CanStream:               true,
		SafeCrossGoroutineWrite: false,
		PreparedBroadcast:       "gorilla NewPreparedMessage + Conn.WritePreparedMessage",
		Notes: []string{
			"streaming-write variant of gorilla",
			"goroutine-per-conn; broadcast uses a per-conn write mutex (gorilla writes are not concurrency-safe)",
			"broadcast/idle mirror gorilla (buffered); only echo streams",
		},
	}
}

// up builds a gorilla Upgrader that accepts any origin
func (a gorillaStream) up(opt Options) gorillaws.Upgrader {
	return gorillaws.Upgrader{
		CheckOrigin:       func(*http.Request) bool { return true },
		EnableCompression: opt.Compression,
	}
}

// ServeEcho echoes via NextReader -> io.Copy -> NextWriter of the same type, so
// no full message is held in memory at once
func (a gorillaStream) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	up := a.up(opt)
	return a.serve(ln, func(live *atomic.Int64, w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		live.Add(1)
		defer live.Add(-1)
		defer func() { _ = c.Close() }()
		c.SetReadLimit(opt.MaxMessageSize)
		c.EnableWriteCompression(opt.Compression)
		_ = c.SetCompressionLevel(compressionLevel)
		for {
			mt, rd, err := c.NextReader()
			if err != nil {
				return
			}
			wr, err := c.NextWriter(mt)
			if err != nil {
				return
			}
			if _, err := io.Copy(wr, rd); err != nil {
				return
			}
			if err := wr.Close(); err != nil {
				return
			}
		}
	})
}

func (a gorillaStream) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	up := a.up(opt)
	hub := &gorillaStreamHub{conns: map[*gorillaws.Conn]*sync.Mutex{}, prepared: opt.Broadcast == result.BroadcastPrepared}
	return a.serve(ln, func(live *atomic.Int64, w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		live.Add(1)
		defer live.Add(-1)
		defer func() { _ = c.Close() }()
		c.SetReadLimit(opt.MaxMessageSize)
		c.EnableWriteCompression(opt.Compression)
		_ = c.SetCompressionLevel(compressionLevel)
		hub.add(c)
		defer hub.remove(c)
		for {
			mt, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			hub.broadcast(c, mt, data)
		}
	})
}

func (a gorillaStream) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	up := a.up(opt)
	return a.serve(ln, func(live *atomic.Int64, w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		live.Add(1)
		defer live.Add(-1)
		defer func() { _ = c.Close() }()
		c.SetReadLimit(opt.MaxMessageSize)
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
}

// serve runs an HTTP server that dispatches each request to the per-conn handler
func (a gorillaStream) serve(ln net.Listener, conn func(live *atomic.Int64, w http.ResponseWriter, r *http.Request)) (Handle, error) {
	live := &atomic.Int64{}
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn(live, w, r)
	})}
	go func() { _ = hs.Serve(ln) }()
	return &gorillaStreamHandle{hs: hs, live: live}, nil
}

type gorillaStreamHandle struct {
	hs   *http.Server
	live *atomic.Int64
}

func (h *gorillaStreamHandle) Live() int { return int(h.live.Load()) }

func (h *gorillaStreamHandle) Close() error { return h.hs.Close() }

// gorillaStreamHub tracks broadcast subscribers, each with its own write mutex
// because gorilla writes are not concurrency-safe
type gorillaStreamHub struct {
	mu       sync.RWMutex
	conns    map[*gorillaws.Conn]*sync.Mutex
	prepared bool
}

func (h *gorillaStreamHub) add(c *gorillaws.Conn) {
	h.mu.Lock()
	h.conns[c] = &sync.Mutex{}
	h.mu.Unlock()
}

func (h *gorillaStreamHub) remove(c *gorillaws.Conn) {
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

// broadcast fans out to all subscribers except the sender under each conn's write
// mutex; the 5s write deadline stops a slow consumer stalling the fan-out
func (h *gorillaStreamHub) broadcast(from *gorillaws.Conn, mt int, data []byte) {
	if h.prepared {
		h.broadcastPrepared(from, mt, data)
		return
	}
	h.mu.RLock()
	for c, wmu := range h.conns {
		if c == from {
			continue
		}
		wmu.Lock()
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = c.WriteMessage(mt, data)
		wmu.Unlock()
	}
	h.mu.RUnlock()
}

// broadcastPrepared frames the message once with gorilla's PreparedMessage, then
// writes it under each subscriber's mutex and deadline like broadcast
func (h *gorillaStreamHub) broadcastPrepared(from *gorillaws.Conn, mt int, data []byte) {
	pm, err := gorillaws.NewPreparedMessage(mt, data)
	if err != nil {
		return
	}
	h.mu.RLock()
	for c, wmu := range h.conns {
		if c == from {
			continue
		}
		wmu.Lock()
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = c.WritePreparedMessage(pm)
		wmu.Unlock()
	}
	h.mu.RUnlock()
}
