//go:build !linux

package srv

import (
	"errors"
	"net"
)

func init() {
	Register(mawsEngine{})
	Register(mawsEngine{klauspost: true})
}

// mawsEngine keeps the provider key in the registry off Linux, where maws.Engine
// does not exist. The key is the vocabulary presets validate `libs:` and
// `colors:` against, so it has to be known on every platform even though only
// Linux can serve it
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
		Notes:                   []string{"event-loop: reuses read buffers (no user-space read copy) - disclosed architectural advantage"},
	}
}

// errEngineLinuxOnly is returned instead of serving: maws.Engine is an epoll
// event loop and exists only on Linux
var errEngineLinuxOnly = errors.New("srv: maws-engine requires Linux (epoll event loop)")

func (mawsEngine) ServeEcho(net.Listener, Options) (Handle, error) { return nil, errEngineLinuxOnly }

func (mawsEngine) ServeBroadcast(net.Listener, Options) (Handle, error) {
	return nil, errEngineLinuxOnly
}

func (mawsEngine) ServeIdle(net.Listener, Options) (Handle, error) { return nil, errEngineLinuxOnly }

// EngineSpinBudget is unknown off Linux, where the Engine cannot serve
func EngineSpinBudget(int) (string, error) { return "", nil }
