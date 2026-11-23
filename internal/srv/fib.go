package srv

import (
	"bytes"
	"errors"
	"math"
	"net"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/lesismal/fib"
	fibws "github.com/lesismal/fib/websocket"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(fibAdapter{}) }

type fibAdapter struct{}

type fibMode uint8

const (
	fibEcho fibMode = iota
	fibBroadcast
	fibIdle
)

func (fibAdapter) Name() string { return "fib" }

func (fibAdapter) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		Deflate:                 stdlibDeflate(0),
		SafeCrossGoroutineWrite: true,
		PreparedBroadcast:       "fib websocket.NewPreparedMessage + Connection.WritePreparedMessage (shared frame queue)",
		ParallelFanout:          []string{result.BroadcastWriteMessage, result.BroadcastPrepared},
		BroadcastProbe:          true,
		Notes: []string{
			"native event loops and shared adaptive worker pool; no goroutine per idle connection",
			"whole-message callbacks; native engine, buffer and backpressure defaults",
			"native ephemeral listener; the handle reports the actual bound address",
			"stdlib flate BestSpeed, no-context-takeover; compresses even when output expands",
			"WebSocket API exposes no write deadline; broadcast uses native asynchronous backpressure",
		},
	}
}

func (a fibAdapter) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, fibEcho)
}

func (a fibAdapter) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	return a.serve(ln, opt, fibBroadcast)
}

func (a fibAdapter) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, fibIdle)
}

func (fibAdapter) serve(ln net.Listener, opt Options, mode fibMode) (Handle, error) {
	live := &atomic.Int64{}
	var hub *fibHub
	if mode == fibBroadcast {
		hub = &fibHub{conns: make(map[*fibws.Connection]struct{}), prepared: opt.Broadcast == result.BroadcastPrepared}
		if opt.Fanout != nil {
			hub.fan = newFanoutHub[*fibws.Connection, struct{}](opt.Fanout)
		}
	}
	handler := fibws.HandlerFuncs{
		Open: func(c *fibws.Connection, _ *http.Request) {
			if hub != nil {
				hub.add(c)
			}
			live.Add(1)
		},
		Close: func(c *fibws.Connection, _ uint16, _ string, _ error) {
			if hub != nil {
				hub.remove(c)
			}
			live.Add(-1)
		},
		Message: func(c *fibws.Connection, opcode fibws.Opcode, data []byte) {
			if mode == fibIdle {
				return
			}
			if hub != nil {
				hub.broadcast(c, opcode, data)
				return
			}
			_ = c.WriteMessage(opcode, data)
		},
	}
	config := fibws.DefaultConfig()
	config.MaxMessageBytes = opt.MaxMessageSize
	if config.MaxMessageBytes <= 0 {
		config.MaxMessageBytes = math.MaxInt64
	}
	config.EnableCompression = opt.Compression
	config.CheckOrigin = func(*http.Request) bool { return true }
	wsHandler := fibws.NewHandlerWithConfig(config, handler)
	var nativeHandler fib.Handler = wsHandler
	if mode == fibIdle {
		nativeHandler = fibIdleHandler{wsHandler}
	} else if opt.KeepAlive == result.KeepAliveEnabled15s {
		nativeHandler = fibKeepAliveHandler{wsHandler}
	}
	// fib binds its own sockets. Keep the reserved listener open until the
	// native ephemeral bind succeeds, then publish that socket's address.
	engine, err := fib.New(fib.DefaultConfig(), fib.Binding{
		Network: "tcp4", Addr: "127.0.0.1:0", Handler: nativeHandler,
	})
	if err != nil {
		return nil, err
	}
	addrs, err := engine.ListenAddrs()
	if err != nil || len(addrs) == 0 {
		_ = engine.Close()
		return nil, errors.Join(errors.New("fib: native listener address unavailable"), err)
	}
	if err := ln.Close(); err != nil {
		_ = engine.Close()
		return nil, err
	}
	h := &fibHandle{engine: engine, live: live, addr: addrs[0], done: make(chan error, 1)}
	go func() { h.done <- engine.Run() }()
	return h, nil
}

type fibIdleHandler struct{ *fibws.ServerHandler }

func (h fibIdleHandler) OnOpen(c *fib.Connection) {
	if err := c.SetKeepAlive(false); err != nil {
		_ = c.Close()
		return
	}
	h.ServerHandler.OnOpen(c)
}

// fibKeepAliveHandler applies the same settings Go's listener applies on accept.
// fib's native accept otherwise leaves SO_KEEPALIVE off.
type fibKeepAliveHandler struct{ *fibws.ServerHandler }

func (h fibKeepAliveHandler) OnOpen(c *fib.Connection) {
	if err := c.SetKeepAliveConfig(keepAlive15s); err != nil {
		_ = c.Close()
		return
	}
	h.ServerHandler.OnOpen(c)
}

type fibHandle struct {
	engine *fib.Engine
	live   *atomic.Int64
	addr   net.Addr
	done   chan error
	once   sync.Once
	err    error
}

func (h *fibHandle) Addr() net.Addr { return h.addr }
func (h *fibHandle) Live() int      { return int(h.live.Load()) }

func (h *fibHandle) Close() error {
	h.once.Do(func() {
		h.engine.Stop()
		runErr := <-h.done
		h.err = errors.Join(runErr, h.engine.Close())
	})
	return h.err
}

type fibHub struct {
	mu       sync.RWMutex
	conns    map[*fibws.Connection]struct{}
	prepared bool
	fan      *fanoutHub[*fibws.Connection, struct{}] // parallel fan-out membership; nil writes serially
}

func (h *fibHub) add(c *fibws.Connection) {
	if h.fan != nil {
		h.fan.join(c, struct{}{})
		return
	}
	h.mu.Lock()
	h.conns[c] = struct{}{}
	h.mu.Unlock()
}

func (h *fibHub) remove(c *fibws.Connection) {
	if h.fan != nil {
		h.fan.leave(c)
		return
	}
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

func (h *fibHub) broadcast(from *fibws.Connection, opcode fibws.Opcode, data []byte) {
	if opcode == fibws.Text {
		// A probe leaves the membership before its echo
		if h.fan != nil {
			h.fan.leave(from)
		} else {
			probeLeave(&h.mu, h.conns, from)
		}
		_ = from.WriteMessage(opcode, data)
		return
	}
	if h.fan != nil {
		h.broadcastParallel(from, opcode, data)
		return
	}
	if h.prepared {
		h.broadcastPrepared(from, opcode, data)
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.conns {
		if c != from {
			_ = c.WriteMessage(opcode, data)
		}
	}
}

// broadcastPrepared frames the message once with fib's PreparedMessage, whose
// server connections queue the shared frame
func (h *fibHub) broadcastPrepared(from *fibws.Connection, opcode fibws.Opcode, data []byte) {
	pm, err := fibws.NewPreparedMessage(opcode, data)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.conns {
		if c != from {
			_ = c.WritePreparedMessage(pm)
		}
	}
}

// broadcastParallel hands a copy or a prepared message to the fan-out workers.
// The callback's data is not retained past the call.
func (h *fibHub) broadcastParallel(from *fibws.Connection, opcode fibws.Opcode, data []byte) {
	var send func(*fibws.Connection, struct{}) error
	if h.prepared {
		pm, err := fibws.NewPreparedMessage(opcode, data)
		if err != nil {
			return
		}
		send = func(c *fibws.Connection, _ struct{}) error { return c.WritePreparedMessage(pm) }
	} else {
		owned := bytes.Clone(data)
		send = func(c *fibws.Connection, _ struct{}) error { return c.WriteMessage(opcode, owned) }
	}
	h.fan.publish(from, send)
}
