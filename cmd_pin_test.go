package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/cpuset"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestExplicitPlacementFlags(t *testing.T) {
	if p, err := explicitPlacement("", "", 0, 0, false); p != nil || err != nil {
		t.Fatalf("empty placement: %+v %v", p, err)
	}
	for _, tc := range []struct {
		server, load   string
		sprocs, lprocs int
		pin            bool
	}{
		{"0", "", 0, 0, false},
		{"", "", 2, 0, false},
		{"0", "1", 0, 0, true},
		{"0", "1", -1, 0, false},
	} {
		if _, err := explicitPlacement(tc.server, tc.load, tc.sprocs, tc.lprocs, tc.pin); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
}

func TestChildCommandAppliesPlacement(t *testing.T) {
	t.Setenv("GOMAXPROCS", "32")
	p := &result.Placement{Policy: result.PlacementExplicit, ServerCPUs: "4-7,20-23", LoadCPUs: "8-15,24-31", ServerGOMAXPROCS: 8, LoadGOMAXPROCS: 3}
	cmd := childCommand(false, p, "load", "/bench", []string{"load", "--x"})
	if !slices.Equal(cmd.Args, []string{"taskset", "-c", "8-15,24-31", "/bench", "load", "--x"}) {
		t.Fatalf("argv %q", cmd.Args)
	}
	var procs []string
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "GOMAXPROCS=") {
			procs = append(procs, kv)
		}
	}
	if !slices.Equal(procs, []string{"GOMAXPROCS=3"}) {
		t.Fatalf("env %q", procs)
	}
	if cmd := childCommand(false, nil, "serve", "/bench", []string{"serve"}); cmd.Env != nil || cmd.Args[0] != "/bench" {
		t.Fatalf("inherited command changed: %q %q", cmd.Args, cmd.Env)
	}
}

func TestVerifyPlacement(t *testing.T) {
	p := &result.Placement{Policy: result.PlacementExplicit, ServerCPUs: "4-7,20-23", LoadCPUs: "8-15,24-31", ServerGOMAXPROCS: 8, LoadGOMAXPROCS: 16}
	server := &cpuset.RuntimeInfo{AllowedCPUs: "4-7,20-23", GOMAXPROCS: 8}
	load := &cpuset.RuntimeInfo{AllowedCPUs: "8-15,24-31", GOMAXPROCS: 16}
	if err := verifyPlacement(p, result.Result{ServerRuntime: server, LoadRuntime: load}); err != nil {
		t.Fatal(err)
	}
	if err := verifyPlacement(nil, result.Result{}); err != nil {
		t.Fatal(err)
	}
	wrong := &cpuset.RuntimeInfo{AllowedCPUs: "0-31", GOMAXPROCS: 16}
	for _, res := range []result.Result{
		{ServerRuntime: server},
		{ServerRuntime: server, LoadRuntime: wrong},
		{ServerRuntime: &cpuset.RuntimeInfo{AllowedCPUs: "4-7,20-23", GOMAXPROCS: 32}, LoadRuntime: load},
	} {
		if err := verifyPlacement(p, res); err == nil {
			t.Fatalf("accepted %+v", res)
		}
	}
}
