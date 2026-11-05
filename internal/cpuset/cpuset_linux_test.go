//go:build linux

package cpuset

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestDiscoverKeepsPhysicalCoresTogether(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "online"), []byte("0-31"), 0600); err != nil {
		t.Fatal(err)
	}
	for cpu := range 32 {
		dir := filepath.Join(root, "cpu"+strconv.Itoa(cpu), "topology")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		core := cpu % 16
		if err := os.WriteFile(filepath.Join(dir, "thread_siblings_list"), []byte(strconv.Itoa(core)+","+strconv.Itoa(core+16)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ allowed, serve, load string }{
		{"0-31", "0-7,16-23", "8-15,24-31"},
		{"2-5,18-21", "2-3,18-19", "4-5,20-21"},
		{"0,2,16", "0,16", "2"},
	} {
		p := discover(root, tc.allowed)
		if p.Unavailable != "" || p.Serve != tc.serve || p.Load != tc.load {
			t.Fatalf("%s: %+v", tc.allowed, p)
		}
	}
	if p := discover(root, "0,16"); p.Unavailable == "" || p.Serve != "" {
		t.Fatalf("single core split: %+v", p)
	}
	if err := os.Remove(filepath.Join(root, "cpu0/topology/thread_siblings_list")); err != nil {
		t.Fatal(err)
	}
	if p := discover(root, "0-31"); p.Unavailable == "" || p.Serve != "" {
		t.Fatalf("unknown topology claimed isolation: %+v", p)
	}
}
