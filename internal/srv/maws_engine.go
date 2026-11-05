//go:build linux

package srv

import (
	"net"
	"net/http"
	"runtime"
	"sync"

	"github.com/null-enjoyer/maws"
)

func init() {
	Register(mawsEngine{})
	Register(mawsEngine{klauspost: true})
}

// mawsEngine exercises maws's event-loop Engine API: Handler invoked on shared
// read buffers (push-based reads)
type mawsEngine struct {
	klauspost bool
}

func (a mawsEngine) Name() string {
	if a.klauspost {
		return "maws-engine-klauspost"
	}
	return "maws-engine"
}

func (a mawsEngine) Caps() Caps {
	return Caps{
		MaxMessageBytes:         1 << 40,
		Compression:             true,
		CompressionOnly:         a.klauspost,
		Deflate:                 mawsDeflate(a.klauspost),
		CanStream:               false,
		SafeCrossGoroutineWrite: true,
		PracticalMaxConns:       0,
		Notes:                   []string{"permessage-deflate sends raw data when compression does not shrink the message", "event-loop: reuses read buffers (no user-space read copy) - disclosed architectural advantage"},
	}
}

func (a mawsEngine) up(opt Options) maws.Upgrader {
	return maws.Upgrader{
		OriginPatterns: []string{"*"},
		MaxMessageSize: opt.MaxMessageSize,
		Compression:    opt.Compression,
		FlateFactory:   mawsFlateFactory(a.klauspost),
	}
}

func (a mawsEngine) ServeEcho(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, &mawsEngineEcho{})
}

func (a mawsEngine) ServeBroadcast(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, &mawsEngineHub{conns: map[*maws.Conn]struct{}{}})
}

func (a mawsEngine) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, &mawsEngineIdle{})
}

func (a mawsEngine) serve(ln net.Listener, opt Options, h maws.Handler) (Handle, error) {
	shards := runtime.NumCPU()
	eng, err := maws.NewEngine(h, maws.EngineOptions{Upgrader: a.up(opt), Workers: shards})
	if err != nil {
		return nil, err
	}
	hs := &http.Server{Handler: eng.Handler()}
	go func() { _ = hs.Serve(ln) }()
	return &engineHandle{eng: eng, hs: hs, shards: shards}, nil
}

// engineHandle: Live reads the engine's own conn count, not a separate counter
type engineHandle struct {
	shards int
	eng    *maws.Engine
	hs     *http.Server
}

func (h *engineHandle) EngineShards() int { return h.shards }

func (h *engineHandle) Live() int { return h.eng.Count() }
func (h *engineHandle) Close() error {
	_ = h.hs.Close()
	return h.eng.Close()
}

type mawsEngineEcho struct{}

func (mawsEngineEcho) Handle(c *maws.Conn, typ maws.MessageType, data []byte) error {
	return c.WriteMessage(typ, data)
}

// mawsEngineHub is the broadcast handler; Engine writes are concurrency-safe, so
// only a connection set is kept (no per-conn write mutex)
type mawsEngineHub struct {
	mu    sync.RWMutex
	conns map[*maws.Conn]struct{}
}

func (h *mawsEngineHub) HandleOpen(c *maws.Conn) {
	h.mu.Lock()
	h.conns[c] = struct{}{}
	h.mu.Unlock()
}

func (h *mawsEngineHub) HandleClose(c *maws.Conn, _ error) {
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

func (h *mawsEngineHub) Handle(from *maws.Conn, typ maws.MessageType, data []byte) error {
	h.mu.RLock()
	for c := range h.conns {
		if c != from {
			_ = c.WriteMessage(typ, data)
		}
	}
	h.mu.RUnlock()
	return nil
}

type mawsEngineIdle struct{}

func (mawsEngineIdle) Handle(_ *maws.Conn, _ maws.MessageType, _ []byte) error { return nil }
