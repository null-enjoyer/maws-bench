package srv

import (
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	coderws "github.com/coder/websocket"
)

func init() { Register(coder{}) }

// coder is the server adapter for github.com/coder/websocket (context-based API,
// goroutine-per-connection, concurrency-safe Conn.Write)
type coder struct{}

func (coder) Name() string { return "coder" }

func (coder) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		Deflate:                 stdlibDeflate(1),
		CanStream:               false,
		SafeCrossGoroutineWrite: true,
		PracticalMaxConns:       0,
		Notes:                   []string{"context API; Conn.Write is concurrency-safe"},
	}
}

// acceptOpts translates the common Options into coder/websocket accept options,
// enabling no-context-takeover deflate for non-empty messages
func (coder) acceptOpts(opt Options) *coderws.AcceptOptions {
	o := &coderws.AcceptOptions{InsecureSkipVerify: true}
	if opt.Compression {
		o.CompressionMode = coderws.CompressionNoContextTakeover
		o.CompressionThreshold = 1
	}
	return o
}

func (a coder) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, func(ctx context.Context, c *coderws.Conn) {
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if err := c.Write(ctx, typ, data); err != nil {
				return
			}
		}
	})
}

func (a coder) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	hub := &coderHub{conns: map[*coderws.Conn]*sync.Mutex{}}
	return a.serve(ln, opt, func(ctx context.Context, c *coderws.Conn) {
		hub.add(c)
		defer hub.remove(c)
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			hub.broadcast(c, typ, data)
		}
	})
}

func (a coder) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, func(ctx context.Context, c *coderws.Conn) {
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	})
}

// serve runs an HTTP server that upgrades each request and dispatches it to the
// supplied per-connection handler, tracking the live connection count
func (a coder) serve(ln net.Listener, opt Options, handle func(ctx context.Context, c *coderws.Conn)) (Handle, error) {
	live := new(atomic.Int64)
	opts := a.acceptOpts(opt)
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := coderws.Accept(w, r, opts)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		live.Add(1)
		defer live.Add(-1)
		c.SetReadLimit(opt.MaxMessageSize)
		handle(context.Background(), c)
	})}
	go func() { _ = hs.Serve(ln) }()
	return &coderHandle{hs: hs, live: live}, nil
}

type coderHandle struct {
	hs   *http.Server
	live *atomic.Int64
}

func (h *coderHandle) Live() int    { return int(h.live.Load()) }
func (h *coderHandle) Close() error { return h.hs.Close() }

// coderHub tracks broadcast subscribers, each paired with a write mutex
type coderHub struct {
	mu    sync.RWMutex
	conns map[*coderws.Conn]*sync.Mutex
}

func (h *coderHub) add(c *coderws.Conn) {
	h.mu.Lock()
	h.conns[c] = &sync.Mutex{}
	h.mu.Unlock()
}

func (h *coderHub) remove(c *coderws.Conn) {
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

// broadcast fans a message out to every connection except the sender. Per-conn
// mutexes serialise writes; the 5s timeout stops one slow consumer stalling all
func (h *coderHub) broadcast(from *coderws.Conn, typ coderws.MessageType, data []byte) {
	h.mu.RLock()
	for c, mu := range h.conns {
		if c == from {
			continue
		}
		mu.Lock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = c.Write(ctx, typ, data)
		cancel()
		mu.Unlock()
	}
	h.mu.RUnlock()
}
