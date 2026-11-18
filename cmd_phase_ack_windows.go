package main

import (
	"fmt"
	"os"
)

func openPhaseAck(fd int) (*os.File, error) {
	return nil, fmt.Errorf("phase acknowledgement descriptors are unsupported on Windows")
}
