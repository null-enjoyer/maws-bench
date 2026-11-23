// Package srv provides interchangeable WebSocket server adapters behind a common Adapter interface
package srv

import (
	"fmt"
	"net"
	"sort"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

// Options configures an adapter's per-connection behaviour for a workload run
type Options struct {
	Engine         result.EngineMethod // maws Engine only
	Compression    bool                // enable permessage-deflate
	MaxMessageSize int64               // per-message read limit in bytes
	AutoPong       bool                // automatically reply to pings
	KeepAlive      string              // server TCP keepalive policy for accepted sockets
	Broadcast      string              // broadcast fan-out method; empty selects WriteMessage
}

// Caps declares an adapter's capabilities and any disclosed behavioural
// asymmetries that affect cross-library comparison fairness
type Caps struct {
	MaxMessageBytes         int64                  // largest message the library accepts
	Compression             bool                   // supports permessage-deflate
	CompressionOnly         bool                   // variant is meaningful only with compression enabled
	Deflate                 result.DeflateSettings // configured outbound codec and policy
	CanStream               bool                   // supports streaming reads/writes
	SafeCrossGoroutineWrite bool                   // writes are safe from multiple goroutines without external locking
	PracticalMaxConns       int                    // soft connection ceiling (0 = unbounded/unknown)
	PreparedBroadcast       string                 // facility behind the prepared broadcast method; empty when unsupported
	NoPreparedBroadcast     string                 // why an adapter without the facility skips the prepared method
	PreparedParallel        bool                   // the prepared facility writes subscribers in parallel, unlike a serial loop
	Notes                   []string               // free-form disclosures shown in the report footnotes
}

// Handle controls a running server instance
type Handle interface {
	Live() int    // current live connection count
	Close() error // stop the server and release resources
}

// ServerAddr returns a native adapter's bound address or the supplied listener's address
func ServerAddr(h Handle, ln net.Listener) net.Addr {
	if native, ok := h.(interface{ Addr() net.Addr }); ok {
		return native.Addr()
	}
	return ln.Addr()
}

// Adapter wraps one WebSocket library as a benchmark server, able to serve each
// workload archetype. Native listeners report their address through ServerAddr
type Adapter interface {
	Name() string // registry key / report label
	Caps() Caps   // declared capabilities and asymmetries
	ServeEcho(ln net.Listener, opt Options) (Handle, error)
	ServeBroadcast(ln net.Listener, opt Options) (Handle, error)
	ServeIdle(ln net.Listener, opt Options) (Handle, error)
}

// registry holds adapters by name, populated from each adapter file's init
var registry = map[string]Adapter{}

// Register adds an adapter to the registry, panicking on a duplicate name
func Register(a Adapter) {
	k := a.Name()
	if _, dup := registry[k]; dup {
		panic("srv: duplicate adapter " + k)
	}
	registry[k] = a
}

// Get returns the registered adapter for key, or an error listing valid keys
func Get(key string) (Adapter, error) {
	a, ok := registry[key]
	if !ok {
		return nil, fmt.Errorf("unknown --lib %q; valid: %v", key, Keys())
	}
	return a, nil
}

// Keys returns the registered adapter names in sorted order
func Keys() []string {
	ks := make([]string, 0, len(registry))
	for k := range registry {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
