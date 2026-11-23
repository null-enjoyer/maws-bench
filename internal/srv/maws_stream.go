package srv

import (
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() {
	Register(mawsStream{})
	Register(mawsStream{klauspost: true})
}

// mawsStream is a variant of the blocking maws Conn adapter whose echo path uses
// the streaming NextReader/NextWriter + io.Copy API instead of buffered calls
type mawsStream struct {
	klauspost bool
}

func (a mawsStream) Name() string {
	if a.klauspost {
		return "maws-stream-klauspost"
	}
	return "maws-stream"
}

func (a mawsStream) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		CompressionOnly:         a.klauspost,
		Deflate:                 mawsDeflate(a.klauspost),
		CanStream:               true,
		SafeCrossGoroutineWrite: false,
		PreparedBroadcast:       mawsPrepared,
		Notes: []string{
			"permessage-deflate sends raw data when compression does not shrink the message",
			"goroutine-per-conn; broadcast uses a per-conn write mutex",
			"streaming-write variant of the maws blocking Conn",
		},
	}
}

func (a mawsStream) up(opt Options) *maws.Upgrader {
	return &maws.Upgrader{
		OriginPatterns: []string{"*"},
		MaxMessageSize: opt.MaxMessageSize,
		Compression:    opt.Compression,
		FlateFactory:   mawsFlateFactory(a.klauspost),
	}
}

func (a mawsStream) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	up := a.up(opt)
	return a.serve(ln, func(live *atomic.Int64, w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		live.Add(1)
		defer live.Add(-1)
		defer func() { _ = c.CloseNow() }()
		c.SetReadLimit(opt.MaxMessageSize)
		for {
			typ, mr, err := c.NextReader()
			if err != nil {
				return
			}
			mw, err := c.NextWriter(typ)
			if err != nil {
				return
			}
			if _, err := io.Copy(mw, mr); err != nil {
				_ = mw.Close()
				return
			}
			if err := mw.Close(); err != nil {
				return
			}
		}
	})
}

func (a mawsStream) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	up := a.up(opt)
	hub := &mawsStreamHub{conns: map[*maws.Conn]*sync.Mutex{}, prepared: opt.Broadcast == result.BroadcastPrepared}
	return a.serve(ln, func(live *atomic.Int64, w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		live.Add(1)
		defer live.Add(-1)
		defer func() { _ = c.CloseNow() }()
		c.SetReadLimit(opt.MaxMessageSize)
		hub.add(c)
		defer hub.remove(c)
		for {
			typ, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			hub.broadcast(c, typ, data)
		}
	})
}

func (a mawsStream) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	up := a.up(opt)
	return a.serve(ln, func(live *atomic.Int64, w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		live.Add(1)
		defer live.Add(-1)
		defer func() { _ = c.CloseNow() }()
		c.SetReadLimit(opt.MaxMessageSize)
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
}

func (a mawsStream) serve(ln net.Listener, conn func(live *atomic.Int64, w http.ResponseWriter, r *http.Request)) (Handle, error) {
	live := &atomic.Int64{}
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn(live, w, r)
	})}
	go func() { _ = hs.Serve(ln) }()
	return &mawsStreamHandle{hs: hs, live: live}, nil
}

type mawsStreamHandle struct {
	hs   *http.Server
	live *atomic.Int64
}

func (h *mawsStreamHandle) Live() int { return int(h.live.Load()) }

func (h *mawsStreamHandle) Close() error { return h.hs.Close() }

// mawsStreamHub tracks broadcast subscribers. Each subscriber's mutex keeps
// SetWriteDeadline and WriteMessage together.
type mawsStreamHub struct {
	mu       sync.RWMutex
	conns    map[*maws.Conn]*sync.Mutex
	prepared bool
}

func (h *mawsStreamHub) add(c *maws.Conn) {
	h.mu.Lock()
	h.conns[c] = &sync.Mutex{}
	h.mu.Unlock()
}

func (h *mawsStreamHub) remove(c *maws.Conn) {
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

// Fan-out under each conn's write mutex; the 5s write deadline stops a slow
// consumer stalling the broadcast
func (h *mawsStreamHub) broadcast(from *maws.Conn, typ maws.MessageType, data []byte) {
	if h.prepared {
		h.broadcastPrepared(from, typ, data)
		return
	}
	h.mu.RLock()
	for c, wmu := range h.conns {
		if c == from {
			continue
		}
		wmu.Lock()
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		_ = c.WriteMessage(typ, data)
		wmu.Unlock()
	}
	h.mu.RUnlock()
}

// broadcastPrepared frames the message once, then writes it under each
// subscriber's mutex and deadline like broadcast
func (h *mawsStreamHub) broadcastPrepared(from *maws.Conn, typ maws.MessageType, data []byte) {
	write, err := mawsPrepare(typ, data)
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
		_ = write(c)
		wmu.Unlock()
	}
	h.mu.RUnlock()
}
