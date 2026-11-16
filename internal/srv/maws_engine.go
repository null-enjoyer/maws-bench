//go:build linux

package srv

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"sync"
	"time"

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
	admission := os.Getenv("MAWS_DIAG_ADMISSION")
	if admission != "" && admission != "http" && admission != "direct" {
		return nil, fmt.Errorf("MAWS_DIAG_ADMISSION must be http or direct")
	}
	shards := runtime.NumCPU()
	if v := os.Getenv("MAWS_DIAG_WORKERS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("MAWS_DIAG_WORKERS must be positive")
		}
		shards = n
	}
	spin := 0
	if v := os.Getenv("MAWS_DIAG_SPIN"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("invalid MAWS_DIAG_SPIN: %w", err)
		}
		spin = n
	}
	eng, err := maws.NewEngine(h, maws.EngineOptions{Upgrader: a.up(opt), Workers: shards, SpinBudget: spin})
	if err != nil {
		return nil, err
	}
	listeners := []net.Listener{ln}
	if v := os.Getenv("MAWS_DIAG_ACCEPTORS"); v != "" {
		count, parseErr := strconv.Atoi(v)
		if parseErr != nil || (count != 1 && count != 4) {
			_ = eng.Close()
			_ = ln.Close()
			return nil, fmt.Errorf("invalid diagnostic acceptor count %q: want 1 or 4", v)
		}
		keepAlive := time.Duration(0)
		if _, idle := h.(*mawsEngineIdle); idle {
			keepAlive = -1
		}
		listeners, err = engineReusePortListeners(ln, count, keepAlive)
		if err != nil {
			_ = eng.Close()
			_ = ln.Close()
			return nil, err
		}
	}
	handle := &engineHandle{eng: eng, shards: shards, listeners: listeners}
	if admission != "direct" {
		handle.hs = &http.Server{Handler: eng.Handler()}
	}
	for _, listener := range listeners {
		handle.servers.Add(1)
		go func() {
			defer handle.servers.Done()
			if handle.hs != nil {
				_ = handle.hs.Serve(listener)
			} else {
				_ = eng.Serve(listener)
			}
		}()
	}
	return handle, nil
}

// engineHandle: Live reads the engine's own conn count, not a separate counter
type engineHandle struct {
	shards    int
	eng       *maws.Engine
	hs        *http.Server
	listeners []net.Listener
	servers   sync.WaitGroup
}

func (h *engineHandle) EngineShards() int { return h.shards }

func (h *engineHandle) Live() int { return h.eng.Count() }
func (h *engineHandle) Close() error {
	for _, listener := range h.listeners {
		_ = listener.Close()
	}
	if h.hs != nil {
		_ = h.hs.Close()
	}
	err := h.eng.Close()
	h.servers.Wait()
	return err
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
