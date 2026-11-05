//go:build linux

package metric

import (
	"os"
	"testing"
)

func TestOpenFDsCountsOpenedFiles(t *testing.T) {
	base, ok := OpenFDs()
	if !ok {
		t.Fatal("open descriptor count unavailable")
	}
	files := make([]*os.File, 0, 4)
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	for range cap(files) {
		f, err := os.Open("/dev/null")
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	withFiles, ok := OpenFDs()
	if !ok || withFiles != base+len(files) {
		t.Fatalf("open descriptors = %d/%v, want %d", withFiles, ok, base+len(files))
	}
	for _, f := range files {
		_ = f.Close()
	}
	files = nil
	after, ok := OpenFDs()
	if !ok || after != base {
		t.Fatalf("open descriptors after close = %d/%v, want %d", after, ok, base)
	}
}
