package srv

import (
	"bytes"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() {
	Register(mawsConn{})
	Register(mawsConn{klauspost: true})
}

// mawsConn exercises maws's blocking goroutine-per-conn Conn API (pull-based reads)
type mawsConn struct {
	klauspost bool
}

func (a mawsConn) Name() string {
	if a.klauspost {
		return "maws-conn-klauspost"
	}
	return "maws-conn"
}

func (a mawsConn) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		CompressionOnly:         a.klauspost,
		Deflate:                 mawsDeflate(a.klauspost),
		CanStream:               true,
		SafeCrossGoroutineWrite: false,
		PreparedBroadcast:       mawsPrepared,
		ParallelFanout:          mawsParallelFanout(),
		BroadcastProbe:          true,
		Notes: []string{
			"permessage-deflate sends raw data when compression does not shrink the message",
			"goroutine-per-conn; broadcast uses a per-conn write mutex",
			"all serve modes reuse a caller buffer via ReadMessageInto",
		},
	}
}

func (a mawsConn) up(opt Options) *maws.Upgrader {
	return &maws.Upgrader{
		OriginPatterns: []string{"*"},
		MaxMessageSize: opt.MaxMessageSize,
		Compression:    opt.Compression,
		FlateFactory:   mawsFlateFactory(a.klauspost),
	}
}

func (a mawsConn) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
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
		var buf []byte
		for {
			typ, data, err := c.ReadMessageInto(buf)
			if err != nil {
				return
			}
			if err := c.WriteMessage(typ, data); err != nil {
				return
			}
			// WriteMessage fully consumes data before returning, so the
			// buffer is free for the next read
			buf = data
		}
	})
}

func (a mawsConn) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	up := a.up(opt)
	hub := &mawsConnHub{conns: map[*maws.Conn]*sync.Mutex{}, prepared: opt.Broadcast == result.BroadcastPrepared}
	if opt.Fanout != nil {
		hub.fan = newFanoutHub[*maws.Conn, *sync.Mutex](opt.Fanout)
	}
	return a.serve(ln, func(live *atomic.Int64, w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		live.Add(1)
		defer live.Add(-1)
		defer func() { _ = c.CloseNow() }()
		c.SetReadLimit(opt.MaxMessageSize)
		wmu := hub.add(c)
		defer hub.remove(c)
		var buf []byte
		for {
			typ, data, err := c.ReadMessageInto(buf)
			if err != nil {
				return
			}
			// broadcast is done with data when it returns: it writes
			// synchronously or hands the fan-out workers a copy
			if typ == maws.Text {
				hub.probe(c, wmu, typ, data)
			} else {
				hub.broadcast(c, typ, data)
			}
			buf = data
		}
	})
}

func (a mawsConn) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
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
		var buf []byte
		for {
			_, data, err := c.ReadMessageInto(buf)
			if err != nil {
				return
			}
			buf = data
		}
	})
}

func (a mawsConn) serve(ln net.Listener, conn func(live *atomic.Int64, w http.ResponseWriter, r *http.Request)) (Handle, error) {
	live := &atomic.Int64{}
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn(live, w, r)
	})}
	go func() { _ = hs.Serve(ln) }()
	return &mawsConnHandle{hs: hs, live: live}, nil
}

type mawsConnHandle struct {
	hs   *http.Server
	live *atomic.Int64
}

func (h *mawsConnHandle) Live() int { return int(h.live.Load()) }

func (h *mawsConnHandle) Close() error { return h.hs.Close() }

// mawsConnHub tracks broadcast subscribers. Each subscriber's mutex keeps
// SetWriteDeadline and WriteMessage together.
type mawsConnHub struct {
	mu       sync.RWMutex
	conns    map[*maws.Conn]*sync.Mutex
	prepared bool
	fan      *fanoutHub[*maws.Conn, *sync.Mutex] // parallel fan-out membership; nil writes serially
}

// add registers c and returns its write mutex, which its read loop keeps for probe echoes
func (h *mawsConnHub) add(c *maws.Conn) *sync.Mutex {
	wmu := &sync.Mutex{}
	if h.fan != nil {
		h.fan.join(c, wmu)
		return wmu
	}
	h.mu.Lock()
	h.conns[c] = wmu
	h.mu.Unlock()
	return wmu
}

func (h *mawsConnHub) remove(c *maws.Conn) {
	if h.fan != nil {
		h.fan.leave(c)
		return
	}
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

// probe drops a text sender from the membership and echoes its message
func (h *mawsConnHub) probe(c *maws.Conn, wmu *sync.Mutex, typ maws.MessageType, data []byte) {
	if h.fan != nil {
		h.fan.leave(c)
	} else {
		probeLeave(&h.mu, h.conns, c)
	}
	wmu.Lock()
	defer wmu.Unlock()
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = c.WriteMessage(typ, data)
}

// Fan-out under each conn's write mutex; the 5s write deadline stops a slow
// consumer stalling the broadcast
func (h *mawsConnHub) broadcast(from *maws.Conn, typ maws.MessageType, data []byte) {
	if h.fan != nil {
		h.broadcastParallel(from, typ, data)
		return
	}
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
func (h *mawsConnHub) broadcastPrepared(from *maws.Conn, typ maws.MessageType, data []byte) {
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

// broadcastParallel hands a copy or a prepared message to the fan-out workers,
// which write each subscriber under its mutex and deadline like broadcast
func (h *mawsConnHub) broadcastParallel(from *maws.Conn, typ maws.MessageType, data []byte) {
	var write func(*maws.Conn) error
	if h.prepared {
		var err error
		if write, err = mawsPrepare(typ, data); err != nil {
			return
		}
	} else {
		owned := bytes.Clone(data)
		write = func(c *maws.Conn) error { return c.WriteMessage(typ, owned) }
	}
	h.fan.publish(from, func(c *maws.Conn, wmu *sync.Mutex) error {
		wmu.Lock()
		defer wmu.Unlock()
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return write(c)
	})
}
