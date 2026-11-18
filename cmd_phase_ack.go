package main

import (
	"fmt"
	"io"
	"os"
	"time"
)

func waitPhaseAck(f *os.File, timeout time.Duration) error {
	if err := f.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	var b [1]byte
	if _, err := io.ReadFull(f, b[:]); err != nil {
		return err
	}
	if b[0] != 1 {
		return fmt.Errorf("invalid phase acknowledgement %d", b[0])
	}
	return nil
}
