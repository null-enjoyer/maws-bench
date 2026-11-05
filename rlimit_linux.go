//go:build linux

package main

import "syscall"

// raiseFDLimit raises the open-file soft limit to the hard limit so the harness
// can hold many concurrent connections. Failures are ignored
func raiseFDLimit() {
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err != nil {
		return
	}
	rl.Cur = rl.Max
	_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rl)
}
