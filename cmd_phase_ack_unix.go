//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

// ExtraFiles descriptors arrive in blocking mode. Set nonblocking before
// NewFile so Go registers the inherited pipe with its poller and honors deadlines.
func openPhaseAck(fd int) (*os.File, error) {
	if err := syscall.SetNonblock(fd, true); err != nil {
		return nil, fmt.Errorf("phase acknowledgement descriptor: %w", err)
	}
	return os.NewFile(uintptr(fd), "lifecycle-ack"), nil
}
