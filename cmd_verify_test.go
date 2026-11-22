package main

import (
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestVerifyKeepAlive(t *testing.T) {
	for _, tc := range []struct {
		lib, workload, policy string
		sampled, enabled      int
		ok                    bool
	}{
		{"fib", "churn", result.KeepAliveAdapterDefault, 5, 0, true},
		{"fib", "churn", result.KeepAliveAdapterDefault, 5, 5, false},
		{"maws-engine", "churn", result.KeepAliveAdapterDefault, 5, 5, true},
		{"maws-engine", "echo", result.KeepAliveDisabled, 64, 1, false},
		{"fib", "echo", result.KeepAliveEnabled15s, 64, 64, true},
		{"fib", "echo", result.KeepAliveEnabled15s, 64, 63, false},
		{"gws", "idle", "", 64, 0, true},
		{"gws", "idle", "", 64, 2, false},
		{"gws", "churn", result.KeepAliveDisabled, 0, 0, true},
	} {
		res := result.Result{KeepAliveObserved: &result.ServerKeepAlive{Sampled: tc.sampled, Enabled: tc.enabled}}
		c := result.Cell{Lib: tc.lib, Workload: tc.workload, ServerTCPKeepAlive: tc.policy}
		if err := verifyKeepAlive(c, &res); (err == nil) != tc.ok || res.KeepAliveObserved.Effective == "" {
			t.Fatalf("%+v: err=%v effective=%q", tc, err, res.KeepAliveObserved.Effective)
		}
	}
	if err := verifyKeepAlive(result.Cell{Lib: "fib"}, &result.Result{}); err != nil {
		t.Fatal(err)
	}
}

func TestKeepAliveMethodRejectsIdleOverride(t *testing.T) {
	m, err := resolveMethod(methodSpec{KeepAlive: result.KeepAliveEnabled15s}, methodSpec{})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.apply(&result.Cell{Lib: "fib", Workload: "idle"}, "gorilla"); err == nil {
		t.Fatal("idle accepted an enabled server keepalive")
	}
	c := result.Cell{Lib: "fib", Workload: "churn"}
	if err := m.apply(&c, "gorilla"); err != nil || c.ServerTCPKeepAlive != result.KeepAliveEnabled15s {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := resolveMethod(methodSpec{KeepAlive: "on"}, methodSpec{}); err == nil {
		t.Fatal("accepted unknown policy")
	}
}
