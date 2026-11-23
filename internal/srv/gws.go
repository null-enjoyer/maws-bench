package srv

import (
	"bytes"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lxzan/gws"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(gwsAdapter{}) }

// gwsAdapter drives github.com/lxzan/gws through ReadLoop and OnMessage
type gwsAdapter struct{}

func (gwsAdapter) Name() string { return "gws" }

func (gwsAdapter) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		Deflate:                 klauspostDeflate(1),
		CanStream:               false,
		SafeCrossGoroutineWrite: true,
		PreparedParallel:        true,
		ParallelFanout:          []string{result.BroadcastWriteMessage},
		NoParallelFanout:        "gws Broadcaster already writes each subscriber on its own queue goroutine",
		BroadcastProbe:          true,
		PreparedBroadcast:       "gws NewBroadcaster + Broadcaster.Broadcast; per-connection write queues run in parallel and the publisher waits for every completion",
		Notes:                   []string{"goroutine-per-connection ReadLoop with OnMessage callbacks"},
	}
}

// maxReadPayload is the largest payload size gws accepts (its limit is an int)
const maxReadPayload = 1<<31 - 1

// payloadSize clamps an int64 message-size option into gws's int-sized payload
// limit, treating negative values as zero
func payloadSize(n int64) int {
	if n > maxReadPayload {
		return maxReadPayload
	}
	if n < 0 {
		return 0
	}
	return int(n)
}

// upgrader builds a gws Upgrader bound to the event handler, with payload limit and optional deflate
func (gwsAdapter) upgrader(handler gws.Event, opt Options) *gws.Upgrader {
	limit := payloadSize(opt.MaxMessageSize)
	so := &gws.ServerOption{ReadMaxPayloadSize: limit, WriteMaxPayloadSize: limit}
	if opt.Compression {
		so.PermessageDeflate = gws.PermessageDeflate{
			Enabled: true, Level: compressionLevel, Threshold: 1,
			ServerMaxWindowBits: 15, ClientMaxWindowBits: 15,
		}
	}
	return gws.NewUpgrader(handler, so)
}

func (a gwsAdapter) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	live := &atomic.Int64{}
	return serveGWS(ln, a.upgrader(&gwsEcho{live: live}, opt), live)
}

func (a gwsAdapter) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	live := &atomic.Int64{}
	hub := &gwsHub{live: live, conns: map[*gws.Conn]struct{}{}, prepared: opt.Broadcast == result.BroadcastPrepared}
	if opt.Fanout != nil {
		hub.fan = newFanoutHub[*gws.Conn, struct{}](opt.Fanout)
	}
	return serveGWS(ln, a.upgrader(hub, opt), live)
}

func (a gwsAdapter) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	live := &atomic.Int64{}
	return serveGWS(ln, a.upgrader(&gwsIdle{live: live}, opt), live)
}

// serveGWS upgrades each request and blocks in gws's ReadLoop for the
// connection's lifetime, dispatching to the handler's event callbacks
func serveGWS(ln net.Listener, up *gws.Upgrader, live *atomic.Int64) (Handle, error) {
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		socket.ReadLoop()
	})}
	go func() { _ = hs.Serve(ln) }()
	return &gwsHandle{hs: hs, live: live}, nil
}

type gwsHandle struct {
	hs   *http.Server
	live *atomic.Int64
}

func (h *gwsHandle) Live() int { return int(h.live.Load()) }

func (h *gwsHandle) Close() error { return h.hs.Close() }

// gwsEcho is the event handler for the echo workload: it writes each received
// message straight back and releases the message buffer to the pool
type gwsEcho struct {
	gws.BuiltinEventHandler
	live *atomic.Int64
}

func (h *gwsEcho) OnOpen(socket *gws.Conn) { h.live.Add(1) }

func (h *gwsEcho) OnClose(socket *gws.Conn, err error) { h.live.Add(-1) }

func (h *gwsEcho) OnMessage(socket *gws.Conn, msg *gws.Message) {
	_ = socket.WriteMessage(msg.Opcode, msg.Bytes())
	_ = msg.Close()
}

// gwsHub fans each message out to all other open sockets; gws writes are
// concurrency-safe, so no per-conn write mutex is needed
type gwsHub struct {
	gws.BuiltinEventHandler
	live     *atomic.Int64
	mu       sync.RWMutex
	conns    map[*gws.Conn]struct{}
	prepared bool
	fan      *fanoutHub[*gws.Conn, struct{}] // parallel fan-out membership; nil writes serially
}

func (h *gwsHub) OnOpen(socket *gws.Conn) {
	h.add(socket)
	h.live.Add(1)
}

func (h *gwsHub) OnClose(socket *gws.Conn, err error) {
	h.remove(socket)
	h.live.Add(-1)
}

func (h *gwsHub) add(socket *gws.Conn) {
	if h.fan != nil {
		h.fan.join(socket, struct{}{})
		return
	}
	h.mu.Lock()
	h.conns[socket] = struct{}{}
	h.mu.Unlock()
}

func (h *gwsHub) remove(socket *gws.Conn) {
	if h.fan != nil {
		h.fan.leave(socket)
		return
	}
	h.mu.Lock()
	delete(h.conns, socket)
	h.mu.Unlock()
}

func (h *gwsHub) OnMessage(socket *gws.Conn, msg *gws.Message) {
	if msg.Opcode == gws.OpcodeText {
		// A probe leaves the membership before its echo
		if h.fan != nil {
			h.fan.leave(socket)
		} else {
			probeLeave(&h.mu, h.conns, socket)
		}
		_ = socket.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = socket.WriteMessage(msg.Opcode, msg.Bytes())
		_ = msg.Close()
		return
	}
	if h.fan != nil {
		h.broadcastParallel(socket, msg)
		return
	}
	if h.prepared {
		h.broadcastPrepared(socket, msg)
		return
	}
	data := msg.Bytes()
	h.mu.RLock()
	for c := range h.conns {
		if c == socket {
			continue
		}
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = c.WriteMessage(msg.Opcode, data)
	}
	h.mu.RUnlock()
	_ = msg.Close()
}

// gwsIdle is the idle-workload handler: tracks the live count, never reads or writes data
type gwsIdle struct {
	gws.BuiltinEventHandler
	live *atomic.Int64
}

func (h *gwsIdle) OnOpen(socket *gws.Conn) { h.live.Add(1) }

func (h *gwsIdle) OnClose(socket *gws.Conn, err error) { h.live.Add(-1) }

// broadcastPrepared compresses once through gws's Broadcaster. Its writes run
// on each connection's write queue, so the payload is copied out of the pooled
// message, and the publisher waits for every completion callback, keeping the
// fan-out synchronous like broadcast. The deadline set here covers the queued
// write.
func (h *gwsHub) broadcastPrepared(socket *gws.Conn, msg *gws.Message) {
	b := gws.NewBroadcaster(msg.Opcode, append([]byte(nil), msg.Bytes()...))
	_ = msg.Close()
	var done sync.WaitGroup
	h.mu.RLock()
	for c := range h.conns {
		if c == socket {
			continue
		}
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		done.Add(1)
		if err := b.Broadcast(c, func(error) { done.Done() }); err != nil {
			done.Done()
		}
	}
	h.mu.RUnlock()
	done.Wait()
	_ = b.Close()
}

// broadcastParallel copies the payload out of the pooled message for the
// fan-out workers, which write each subscriber with a deadline like OnMessage
func (h *gwsHub) broadcastParallel(socket *gws.Conn, msg *gws.Message) {
	op, owned := msg.Opcode, bytes.Clone(msg.Bytes())
	_ = msg.Close()
	h.fan.publish(socket, func(c *gws.Conn, _ struct{}) error {
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return c.WriteMessage(op, owned)
	})
}
