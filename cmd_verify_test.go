package main

import (
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/cpuset"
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
		if err := verifyKeepAlive(result.Cell{Lib: tc.lib, Workload: tc.workload, ServerTCPKeepAlive: tc.policy}, &res); (err == nil) != tc.ok {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
	for _, tc := range []struct {
		policy                                  string
		sampled, enabled, recovered, unresolved int
		ok                                      bool
	}{
		{result.KeepAliveEnabled15s, 64, 60, 3, 1, true},
		{result.KeepAliveEnabled15s, 64, 60, 3, 0, false},
		{result.KeepAliveDisabled, 64, 0, 1, 0, false},
		{result.KeepAliveDisabled, 64, 0, 0, 50, true},
	} {
		res := result.Result{KeepAliveObserved: &result.ServerKeepAlive{Sampled: tc.sampled, Enabled: tc.enabled, Recovered: tc.recovered, Unresolved: tc.unresolved}}
		c := result.Cell{Lib: "gws", Workload: "churn", ServerTCPKeepAlive: tc.policy}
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

func TestVerifyEngine(t *testing.T) {
	built := &cpuset.RuntimeInfo{NumCPU: 8, Engine: &cpuset.EngineRuntime{Admission: "http", Listeners: 2, ReusePort: true, Workers: 8, SpinOption: -1, SpinBudget: "0"}}
	if err := verifyEngine(&result.EngineMethod{Admission: "http", Acceptors: 2, Spin: "disabled", SpinBudget: "0"}, built); err != nil {
		t.Fatal(err)
	}
	for _, m := range []result.EngineMethod{
		{Admission: "direct", Acceptors: 2, Spin: "disabled", SpinBudget: "0"},
		{Admission: "http", Acceptors: 1, Spin: "disabled", SpinBudget: "0"},
		{Admission: "http", Acceptors: 2, Workers: 16, Spin: "disabled", SpinBudget: "0"},
		{Admission: "http", Acceptors: 2, Spin: "default", SpinBudget: "0"},
	} {
		if err := verifyEngine(&m, built); err == nil {
			t.Fatalf("accepted %+v", m)
		}
	}
	single := &cpuset.RuntimeInfo{NumCPU: 4, Engine: &cpuset.EngineRuntime{Admission: "http", Listeners: 1, Workers: 4, SpinBudget: "128"}}
	if err := verifyEngine(&result.EngineMethod{Spin: "default", SpinBudget: "128"}, single); err != nil {
		t.Fatal(err)
	}
	if err := verifyEngine(&result.EngineMethod{Spin: "default"}, &cpuset.RuntimeInfo{}); err == nil {
		t.Fatal("unreported Engine settings accepted")
	}
}

func TestVerifyEngineSpinBudget(t *testing.T) {
	built := &cpuset.RuntimeInfo{NumCPU: 4, Engine: &cpuset.EngineRuntime{Admission: "http", Listeners: 1, Workers: 4, SpinBudget: "0"}}
	if err := verifyEngine(&result.EngineMethod{Spin: "default", SpinBudget: "0"}, built); err != nil {
		t.Fatal(err)
	}
	// The planned default must resolve in the server as it did in the orchestrator
	if err := verifyEngine(&result.EngineMethod{Spin: "default", SpinBudget: "128"}, built); err == nil {
		t.Fatal("accepted a different resolved budget")
	}
	explicit := &cpuset.RuntimeInfo{NumCPU: 4, Engine: &cpuset.EngineRuntime{Admission: "http", Listeners: 1, Workers: 4, SpinOption: 128, SpinBudget: "128"}}
	if err := verifyEngine(&result.EngineMethod{Spin: "128", SpinBudget: "128"}, explicit); err != nil {
		t.Fatal(err)
	}
	if err := verifyEngine(&result.EngineMethod{Spin: "default", SpinBudget: "128"}, explicit); err == nil {
		t.Fatal("accepted an explicit option for default")
	}
	// An unknown budget must never verify, or default would merge across cores
	unknown := &cpuset.RuntimeInfo{NumCPU: 4, Engine: &cpuset.EngineRuntime{Admission: "http", Listeners: 1, Workers: 4}}
	if err := verifyEngine(&result.EngineMethod{Spin: "default"}, unknown); err == nil {
		t.Fatal("accepted an unreported spin budget")
	}
}

func TestVerifyKeepAliveFlagsUnobserved(t *testing.T) {
	for _, tc := range []struct {
		policy                       string
		sampled, unresolved, enabled int
		err                          string
		verified                     string
	}{
		{result.KeepAliveEnabled15s, 64, 64, 0, "", "unobserved"},
		{result.KeepAliveEnabled15s, 0, 0, 0, "", "unobserved"},
		{result.KeepAliveDisabled, 5, 0, 0, "connection refused", "unobserved"},
		{result.KeepAliveDisabled, 5, 5, 0, "", "verified"},
		{result.KeepAliveEnabled15s, 10, 4, 6, "", "verified"},
	} {
		res := result.Result{KeepAliveObserved: &result.ServerKeepAlive{Sampled: tc.sampled, Unresolved: tc.unresolved, Enabled: tc.enabled, Error: tc.err}}
		c := result.Cell{Lib: "gws", Workload: "churn", ServerTCPKeepAlive: tc.policy}
		if err := verifyKeepAlive(c, &res); err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		flagged := len(res.Asymmetry) == 1 && strings.Contains(res.Asymmetry[0], "unobserved")
		if res.KeepAliveObserved.Verified != tc.verified || flagged != (tc.verified == "unobserved") {
			t.Fatalf("%+v: verified=%q asymmetry=%v", tc, res.KeepAliveObserved.Verified, res.Asymmetry)
		}
	}
}
