//go:build linux

package metric

import (
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const (
	keepAliveSampleLimit = 64
	keepAliveScanLimit   = 4096
)

// SampleKeepAlive reads SO_KEEPALIVE from up to 64 connected TCP sockets of this
// process, skipping listeners and sockets bound to excludePort
func SampleKeepAlive(excludePort int) KeepAliveSample {
	var out KeepAliveSample
	dir, err := os.Open("/proc/self/fd")
	if err != nil {
		out.Error = err.Error()
		return out
	}
	defer func() { _ = dir.Close() }()
	scanned := 0
	for out.Sampled < keepAliveSampleLimit && scanned < keepAliveScanLimit {
		names, err := dir.Readdirnames(256)
		for _, name := range names {
			scanned++
			if out.Sampled >= keepAliveSampleLimit {
				break
			}
			fd, convErr := strconv.Atoi(name)
			if convErr != nil || fd == int(dir.Fd()) {
				continue
			}
			if link, err := os.Readlink("/proc/self/fd/" + name); err != nil || !strings.HasPrefix(link, "socket:") {
				continue
			}
			enabled, ok := connectedTCPKeepAlive(fd, excludePort)
			if !ok {
				continue
			}
			out.Sampled++
			if enabled {
				out.Enabled++
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			out.Error = err.Error()
			break
		}
	}
	return out
}

func connectedTCPKeepAlive(fd, excludePort int) (bool, bool) {
	if kind, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_TYPE); err != nil || kind != syscall.SOCK_STREAM {
		return false, false
	}
	local, err := syscall.Getsockname(fd)
	if err != nil {
		return false, false
	}
	switch addr := local.(type) {
	case *syscall.SockaddrInet4:
		if addr.Port == excludePort {
			return false, false
		}
	case *syscall.SockaddrInet6:
		if addr.Port == excludePort {
			return false, false
		}
	default:
		return false, false
	}
	if _, err := syscall.Getpeername(fd); err != nil {
		return false, false
	}
	value, err := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
	if err != nil {
		return false, false
	}
	return value != 0, true
}
