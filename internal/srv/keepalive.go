package srv

import (
	"fmt"
	"net"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

// keepAlive15s matches Go's listener default so the explicit policy costs the same syscalls
var keepAlive15s = net.KeepAliveConfig{Enable: true, Idle: 15 * time.Second, Interval: 15 * time.Second, Count: 9}

// ListenConfig returns the workload listener settings for a server keepalive
// policy. Go applies them to every accepted connection.
func ListenConfig(policy string) (net.ListenConfig, error) {
	switch policy {
	case "", result.KeepAliveAdapterDefault:
		return net.ListenConfig{}, nil
	case result.KeepAliveDisabled:
		return net.ListenConfig{KeepAlive: -1}, nil
	case result.KeepAliveEnabled15s:
		return net.ListenConfig{KeepAliveConfig: keepAlive15s}, nil
	}
	return net.ListenConfig{}, fmt.Errorf("server keepalive %q invalid", policy)
}

// nativeAccept lists adapters that close the workload listener and accept on their own sockets
var nativeAccept = map[string]bool{"fib": true}

// EffectiveKeepAlive describes what accepted sockets get under a policy
func EffectiveKeepAlive(lib, policy string) string {
	switch policy {
	case result.KeepAliveDisabled:
		return "off"
	case result.KeepAliveEnabled15s:
		return "on idle=15s interval=15s count=9"
	}
	if nativeAccept[lib] {
		return "off (native accept)"
	}
	return "on idle=15s interval=15s count=9 (Go listener default)"
}

// ExpectKeepAlive reports whether accepted sockets should have SO_KEEPALIVE set
func ExpectKeepAlive(lib, policy string) bool {
	switch policy {
	case result.KeepAliveDisabled:
		return false
	case result.KeepAliveEnabled15s:
		return true
	}
	return !nativeAccept[lib]
}
