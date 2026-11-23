//go:build linux

package srv

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/cpuset"
	"github.com/null-enjoyer/maws-bench/internal/result"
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
		PreparedBroadcast:       mawsPrepared,
		ParallelFanout:          mawsParallelFanout(),
		BroadcastProbe:          true,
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
	if err := refuseFanout(a.Caps(), ln, opt); err != nil {
		return nil, err
	}
	hub := &mawsEngineHub{conns: map[*maws.Conn]struct{}{}, prepared: opt.Broadcast == result.BroadcastPrepared}
	if opt.Fanout != nil {
		hub.fan = newFanoutHub[*maws.Conn, struct{}](opt.Fanout)
	}
	return a.serve(ln, opt, hub)
}

func (a mawsEngine) ServeIdle(ln net.Listener, opt Options) (Handle, error) {
	return a.serve(ln, opt, &mawsEngineIdle{})
}

func (a mawsEngine) serve(ln net.Listener, opt Options, h maws.Handler) (Handle, error) {
	method := opt.Engine
	spin, spinErr := method.SpinOption()
	if method.Acceptors < 0 || method.Workers < 0 || !method.ValidAdmission() || spinErr != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("invalid Engine method: %+v", method)
	}

	shards := method.Workers
	if shards == 0 {
		shards = runtime.NumCPU()
	}
	eng, err := maws.NewEngine(h, maws.EngineOptions{Upgrader: a.up(opt), Workers: shards, SpinBudget: spin})
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	listeners := []net.Listener{ln}
	if method.Acceptors > 0 {
		policy := opt.KeepAlive
		if _, idle := h.(*mawsEngineIdle); idle {
			policy = result.KeepAliveDisabled
		}
		config, configErr := ListenConfig(policy)
		if configErr != nil {
			_ = eng.Close()
			_ = ln.Close()
			return nil, configErr
		}
		listeners, err = engineReusePortListeners(ln, method.Acceptors, config)
		if err != nil {
			_ = eng.Close()
			_ = ln.Close()
			return nil, err
		}
	}
	budget, err := spinBudget(eng)
	if err != nil {
		_ = eng.Close()
		for _, listener := range listeners {
			_ = listener.Close()
		}
		return nil, err
	}
	handle := &engineHandle{eng: eng, shards: shards, listeners: listeners, serveErrors: make([]error, len(listeners))}
	handle.resolved = cpuset.EngineRuntime{Admission: "direct", Listeners: len(listeners), ReusePort: method.Acceptors > 0,
		Workers: shards, SpinOption: spin, SpinBudget: budget}
	serve := eng.Serve
	switch method.Admission {
	case "", "http":
		handle.hs = &http.Server{Handler: eng.Handler()}
		serve = handle.hs.Serve
		handle.resolved.Admission = "http"
	}
	for i, listener := range listeners {
		handle.servers.Go(func() {
			err := serve(listener)
			if handle.closing.Load() && (errors.Is(err, net.ErrClosed) || errors.Is(err, http.ErrServerClosed)) {
				return
			}
			if err != nil {
				handle.serveErrors[i] = fmt.Errorf("Engine listener %d: %w", i+1, err)
			}
		})
	}
	return handle, nil
}

// EngineSpinBudget reports the budget the linked maws resolves a SpinBudget
// option to, from a throwaway one-worker Engine
func EngineSpinBudget(option int) (string, error) {
	eng, err := maws.NewEngine(mawsEngineEcho{}, maws.EngineOptions{Workers: 1, SpinBudget: option})
	if err != nil {
		return "", fmt.Errorf("resolve Engine spin budget: %w", err)
	}
	defer func() { _ = eng.Close() }()
	return spinBudget(eng)
}

// spinBudget reads the Engine's resolved budget. maws does not export it, so this
// reads the unexported field, and fails rather than record an unknown budget that
// would merge "default" across core revisions.
func spinBudget(eng *maws.Engine) (string, error) {
	f := reflect.ValueOf(eng).Elem().FieldByName("spinBudget")
	if !f.IsValid() || !f.CanInt() {
		return "", errors.New("maws.Engine has no integer spinBudget field; update the bench to read the resolved spin budget")
	}
	return strconv.FormatInt(f.Int(), 10), nil
}

// engineHandle: Live reads the engine's own conn count, not a separate counter
type engineHandle struct {
	shards      int
	eng         *maws.Engine
	hs          *http.Server
	listeners   []net.Listener
	servers     sync.WaitGroup
	closing     atomic.Bool
	serveErrors []error // one writer per listener, read only after servers.Wait
	resolved    cpuset.EngineRuntime
}

func (h *engineHandle) EngineShards() int { return h.shards }

func (h *engineHandle) EngineRuntime() cpuset.EngineRuntime { return h.resolved }

func (h *engineHandle) Live() int { return h.eng.Count() }
func (h *engineHandle) Close() error {
	h.closing.Store(true)
	for _, listener := range h.listeners {
		_ = listener.Close()
	}
	if h.hs != nil {
		_ = h.hs.Close()
	}
	err := h.eng.Close()
	h.servers.Wait()
	return errors.Join(err, errors.Join(h.serveErrors...))
}

type mawsEngineEcho struct{}

func (mawsEngineEcho) Handle(c *maws.Conn, typ maws.MessageType, data []byte) error {
	return c.WriteMessage(typ, data)
}

// mawsEngineHub is the broadcast handler; Engine writes are concurrency-safe, so
// only a connection set is kept (no per-conn write mutex)
type mawsEngineHub struct {
	mu       sync.RWMutex
	conns    map[*maws.Conn]struct{}
	prepared bool
	fan      *fanoutHub[*maws.Conn, struct{}] // parallel fan-out membership; nil writes serially
}

func (h *mawsEngineHub) HandleOpen(c *maws.Conn) {
	if h.fan != nil {
		h.fan.join(c, struct{}{})
		return
	}
	h.mu.Lock()
	h.conns[c] = struct{}{}
	h.mu.Unlock()
}

func (h *mawsEngineHub) HandleClose(c *maws.Conn, _ error) {
	if h.fan != nil {
		h.fan.leave(c)
		return
	}
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

func (h *mawsEngineHub) Handle(from *maws.Conn, typ maws.MessageType, data []byte) error {
	if typ == maws.Text {
		// A probe leaves the membership before its echo, so it never receives a broadcast published after the echo
		if h.fan != nil {
			h.fan.leave(from)
		} else {
			probeLeave(&h.mu, h.conns, from)
		}
		return from.WriteMessage(typ, data)
	}
	if h.fan != nil {
		return h.handleParallel(from, typ, data)
	}
	if h.prepared {
		return h.handlePrepared(from, typ, data)
	}
	h.mu.RLock()
	for c := range h.conns {
		if c != from {
			_ = c.WriteMessage(typ, data)
		}
	}
	h.mu.RUnlock()
	return nil
}

// handlePrepared frames the message once and writes it to every subscriber
func (h *mawsEngineHub) handlePrepared(from *maws.Conn, typ maws.MessageType, data []byte) error {
	write, err := mawsPrepare(typ, data)
	if err != nil {
		return err
	}
	h.mu.RLock()
	for c := range h.conns {
		if c != from {
			_ = write(c)
		}
	}
	h.mu.RUnlock()
	return nil
}

// handleParallel hands the message to the fan-out workers. Data is valid only
// for this call, so the workers get a copy or a prepared message.
func (h *mawsEngineHub) handleParallel(from *maws.Conn, typ maws.MessageType, data []byte) error {
	var send func(*maws.Conn, struct{}) error
	if h.prepared {
		write, err := mawsPrepare(typ, data)
		if err != nil {
			return err
		}
		send = func(c *maws.Conn, _ struct{}) error { return write(c) }
	} else {
		owned := bytes.Clone(data)
		send = func(c *maws.Conn, _ struct{}) error { return c.WriteMessage(typ, owned) }
	}
	h.fan.publish(from, send)
	return nil
}

type mawsEngineIdle struct{}

func (mawsEngineIdle) Handle(_ *maws.Conn, _ maws.MessageType, _ []byte) error { return nil }
