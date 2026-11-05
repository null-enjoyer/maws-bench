//go:build linux

package metric

import (
	"io"
	"os"
	"strconv"
)

// OpenFDs counts open descriptors and excludes the descriptor used for inspection
func OpenFDs() (int, bool) {
	f, err := os.Open("/proc/self/fd")
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	inspectionFD := strconv.FormatUint(uint64(f.Fd()), 10)
	count := 0
	for {
		names, err := f.Readdirnames(256)
		for _, name := range names {
			if name != inspectionFD {
				count++
			}
		}
		if err == io.EOF {
			return count, true
		}
		if err != nil {
			return 0, false
		}
	}
}
