//go:build linux

package srv

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func engineReusePortListeners(ln net.Listener, count int, keepAlive time.Duration) ([]net.Listener, error) {
	config := net.ListenConfig{KeepAlive: keepAlive, Control: func(_, _ string, raw syscall.RawConn) error {
		var optionErr error
		err := raw.Control(func(fd uintptr) {
			optionErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
		})
		if err != nil {
			return err
		}
		return optionErr
	}}
	return joinEngineReusePortGroup(ln, count, func(network, address string) (net.Listener, error) {
		return config.Listen(context.Background(), network, address)
	})
}

// joinEngineReusePortGroup keeps ln bound throughout. On error it closes only
// newly created listeners and restores ln's socket option.
func joinEngineReusePortGroup(ln net.Listener, count int, listen func(string, string) (net.Listener, error)) ([]net.Listener, error) {
	if count < 1 {
		return nil, fmt.Errorf("acceptor count must be positive")
	}
	tcp, ok := ln.(*net.TCPListener)
	if !ok {
		return nil, fmt.Errorf("acceptors require a TCP listener")
	}
	addr := tcp.Addr().(*net.TCPAddr)
	if !addr.IP.IsLoopback() {
		return nil, fmt.Errorf("acceptors require a loopback address")
	}
	network := "tcp6"
	if addr.IP.To4() != nil {
		network = "tcp4"
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return nil, err
	}
	oldValue := 0
	var optionErr error
	if err = raw.Control(func(fd uintptr) {
		oldValue, optionErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT)
		if optionErr == nil {
			optionErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
		}
	}); err != nil {
		return nil, err
	}
	if optionErr != nil {
		return nil, optionErr
	}
	listeners := []net.Listener{ln}
	for len(listeners) < count {
		next, err := listen(network, addr.String())
		if err != nil {
			for _, created := range listeners[1:] {
				_ = created.Close()
			}
			_ = raw.Control(func(fd uintptr) {
				_ = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, oldValue)
			})
			return nil, fmt.Errorf("bind acceptor %d: %w", len(listeners)+1, err)
		}
		listeners = append(listeners, next)
	}
	return listeners, nil
}
