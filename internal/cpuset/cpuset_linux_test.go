//go:build linux

package cpuset

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeTopology writes 32 CPUs with siblings N and N+16
func fakeTopology(t *testing.T) string {
	t.Helper()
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
	return root
}

func TestDiscoverKeepsPhysicalCoresTogether(t *testing.T) {
	root := fakeTopology(t)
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

func TestExplicitPlacement(t *testing.T) {
	root := fakeTopology(t)
	server, load, err := explicit(root, "", "20-23,4-7", "8-15,24-31")
	if err != nil || server != "4-7,20-23" || load != "8-15,24-31" {
		t.Fatalf("valid placement: %q %q %v", server, load, err)
	}
	for _, tc := range []struct{ server, load string }{
		{"4-7", "8-15,24-31"},             // split SMT siblings
		{"4-7,20-23", "7,23,8-15,24-31"},  // overlap
		{"", "8-15,24-31"},                // empty
		{"4-7,20-23", "8-15,24-31,40,56"}, // offline
	} {
		if _, _, err := explicit(root, "", tc.server, tc.load); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	if _, _, err := explicit(root, "0-7,16-23", "4-7,20-23", "8-15,24-31"); err == nil || !strings.Contains(err.Error(), "cgroup") {
		t.Fatalf("CPU outside the cgroup cpuset: %v", err)
	}
	if _, _, err := explicit(root, "0-31", "4-7,20-23", "8-15,24-31"); err != nil {
		t.Fatal(err)
	}
}
