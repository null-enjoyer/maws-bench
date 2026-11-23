package srv

import (
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"

	coderws "github.com/coder/websocket"
)

func init() { Register(coderStream{}) }

// coderStream is a streaming variant of the coder adapter: its echo path relays
// each message via the Reader/Writer API and io.Copy instead of buffering it whole
type coderStream struct{}

func (coderStream) Name() string { return "coder-stream" }

// Caps mirrors the coder adapter but advertises streaming support
func (coderStream) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		Deflate:                 stdlibDeflate(1),
		CanStream:               true,
		SafeCrossGoroutineWrite: true,
		PracticalMaxConns:       0,
		Notes:                   []string{"context API; Conn.Write is concurrency-safe", "streaming-write variant of coder"},
	}
}

// acceptOpts translates the common Options into coder/websocket accept options,
// enabling no-context-takeover deflate for non-empty messages
func (coderStream) acceptOpts(opt Options) *coderws.AcceptOptions {
	o := &coderws.AcceptOptions{InsecureSkipVerify: true}
	if opt.Compression {
		o.CompressionMode = coderws.CompressionNoContextTakeover
		o.CompressionThreshold = 1
	}
	return o
}

// ServeEcho copies each inbound message into a same-type Writer via io.Copy
func (a coderStream) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, func(ctx context.Context, c *coderws.Conn) {
		for {
			typ, r, err := c.Reader(ctx)
			if err != nil {
				return
			}
			w, err := c.Writer(ctx, typ)
			if err != nil {
				return
			}
			if _, err := io.Copy(w, r); err != nil {
				_ = w.Close()
				return
			}
			if err := w.Close(); err != nil {
				return
			}
		}
	})
}

func (a coderStream) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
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

func (a coderStream) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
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
func (a coderStream) serve(ln net.Listener, opt Options, handle func(ctx context.Context, c *coderws.Conn)) (Handle, error) {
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
