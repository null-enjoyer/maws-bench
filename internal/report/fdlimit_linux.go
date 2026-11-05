//go:build linux

package report

import "syscall"

// fdLimit returns the soft RLIMIT_NOFILE, or 0 if it cannot be read
func fdLimit() uint64 {
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err != nil {
		return 0
	}
	return rl.Cur
}
