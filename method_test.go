package main

import (
	"flag"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/srv"
	"go.yaml.in/yaml/v3"
)

func TestMethodPresetAndEngineChildFlags(t *testing.T) {
	var preset Preset
	err := yaml.Unmarshal([]byte("engine-admission: direct\nengine-acceptors: 2\nengine-workers: auto\nengine-spin: disabled\necho-client: small-buffered"), &preset)
	if err != nil {
		t.Fatal(err)
	}
	m, err := resolveMethod(methodSpec{Admission: "http", Acceptors: "1", Workers: "3"}, preset.Method)
	if err != nil {
		t.Fatal(err)
	}
	want := result.EngineMethod{Admission: "http", Acceptors: 1, Workers: 3, Spin: "disabled"}
	if m.engine != want || m.echo != result.EchoSmallBuffered {
		t.Fatalf("resolved %+v", m)
	}
	var child methodSpec
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	child.engineFlags(fs)
	if err := fs.Parse(engineArgs(&m.engine)); err != nil {
		t.Fatal(err)
	}
	got, err := resolveMethod(child, methodSpec{})
	if err != nil || got.engine != want {
		t.Fatalf("serve resolved %+v, %v", got, err)
	}
}

func TestMethodDefaultsAndInvalidSelectors(t *testing.T) {
	m, err := resolveMethod(methodSpec{}, methodSpec{})
	if err != nil || m.echo != result.EchoBaseline || m.engine != (result.EngineMethod{Admission: "http", Spin: "default"}) {
		t.Fatalf("defaults %+v, %v", m, err)
	}
	for _, invalid := range []methodSpec{{Acceptors: "0"}, {Acceptors: "-1"}, {Workers: "0"}, {Workers: "cpu"}, {Admission: "tcp"}, {Admission: "native"}, {Spin: "0"}, {Echo: "reuse"}} {
		if _, err := resolveMethod(invalid, methodSpec{}); err == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
}

func TestMethodExplicitSpinCount(t *testing.T) {
	m, err := resolveMethod(methodSpec{Spin: "128"}, methodSpec{Spin: "disabled"})
	if err != nil || m.engine.Spin != "128" {
		t.Fatalf("resolved %+v, %v", m.engine, err)
	}
	if n, err := m.engine.SpinOption(); n != 128 || err != nil {
		t.Fatalf("option %d, %v", n, err)
	}
	var child methodSpec
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	child.engineFlags(fs)
	if err := fs.Parse(engineArgs(&m.engine)); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveMethod(child, methodSpec{}); err != nil || got.engine != m.engine {
		t.Fatalf("serve resolved %+v, %v", got.engine, err)
	}
	m.engine.SpinBudget = "128"
	if _, leaked := m.settings()["engine-spin-budget"]; leaked {
		t.Fatal("resolved budget leaked into preset settings")
	}
	for _, invalid := range []string{"-1", "+5", "05", "1.5", "enabled"} {
		if _, err := resolveMethod(methodSpec{Spin: invalid}, methodSpec{}); err == nil {
			t.Errorf("accepted --engine-spin %s", invalid)
		}
	}
}

func TestSmallBufferedSelectionAcrossProviders(t *testing.T) {
	m, err := resolveMethod(methodSpec{Echo: "small-buffered"}, methodSpec{})
	if err != nil {
		t.Fatal(err)
	}
	for _, lib := range srv.Keys() {
		for _, tc := range []struct {
			size             int
			compressed, fast bool
		}{{0, false, false}, {1, false, true}, {1024, false, true}, {1025, false, false}, {1024, true, false}} {
			c := result.Cell{Lib: lib, Workload: "echo", Size: tc.size, Compress: tc.compressed}
			if err := m.apply(&c, "gorilla"); err != nil {
				t.Fatal(err)
			}
			if (c.Engine != nil) != result.EngineProvider(lib) || (c.EchoClient == result.EchoSmallBuffered) != tc.fast || c.EchoLoadLibrary != "gorilla" {
				t.Fatalf("wrong effective method: %+v", c)
			}
			if err := m.apply(&c, "maws"); (err != nil) != tc.fast {
				t.Fatalf("maws load library: %+v %v", c, err)
			}
		}
	}
}

func TestChurnTimingPresetCLIAndChild(t *testing.T) {
	var preset Preset
	if err := yaml.Unmarshal([]byte("churn-timing: ready-workers"), &preset); err != nil {
		t.Fatal(err)
	}
	m, err := resolveMethod(methodSpec{}, preset.Method)
	if err != nil || m.churn != result.ChurnReadyWorkers || m.settings()["churn-timing"] != result.ChurnReadyWorkers {
		t.Fatalf("preset %+v %v", m, err)
	}
	var child methodSpec
	fs := flag.NewFlagSet("load", flag.ContinueOnError)
	child.churnFlag(fs)
	if err := fs.Parse([]string{"--churn-timing", m.churn}); err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveMethod(child, methodSpec{})
	if err != nil || resolved.churn != m.churn {
		t.Fatalf("child %+v %v", resolved, err)
	}
	override, err := resolveMethod(methodSpec{Churn: result.ChurnAdmissionWindow}, preset.Method)
	if err != nil || override.churn != result.ChurnAdmissionWindow {
		t.Fatalf("override %+v %v", override, err)
	}
	if _, err := resolveMethod(methodSpec{Churn: "steady"}, methodSpec{}); err == nil {
		t.Fatal("invalid churn timing accepted")
	}
}

func TestBroadcastMethodRecorded(t *testing.T) {
	m, err := resolveMethod(methodSpec{}, methodSpec{})
	if err != nil {
		t.Fatal(err)
	}
	if m.settings()["broadcast-method"] != result.BroadcastWriteMessage {
		t.Fatalf("default broadcast method %q", m.settings()["broadcast-method"])
	}
	m, err = resolveMethod(methodSpec{}, methodSpec{Broadcast: result.BroadcastPrepared})
	if err != nil {
		t.Fatal(err)
	}
	for _, wl := range []string{"broadcast", "echo"} {
		c := result.Cell{Lib: "fib", Workload: wl}
		if err := m.apply(&c, "gorilla"); err != nil {
			t.Fatal(err)
		}
		want := ""
		if wl == "broadcast" {
			want = result.BroadcastPrepared
		}
		if c.BroadcastMethod != want {
			t.Fatalf("%s cell broadcast method %q, want %q", wl, c.BroadcastMethod, want)
		}
		if (c.BroadcastFacility != "") != (wl == "broadcast") {
			t.Fatalf("%s cell broadcast facility %q", wl, c.BroadcastFacility)
		}
	}
	if _, err := resolveMethod(methodSpec{Broadcast: "parallel"}, methodSpec{}); err == nil {
		t.Fatal("unknown broadcast method accepted")
	}
}

func TestPreparedBroadcastSkipsWithoutFacility(t *testing.T) {
	for _, tc := range []struct {
		lib    string
		method string
		ok     bool
	}{
		{"nbio", result.BroadcastPrepared, false},
		{"gobwas", result.BroadcastPrepared, false},
		{"nbio", result.BroadcastWriteMessage, true},
		{"fib", result.BroadcastPrepared, true},
		{"gws", result.BroadcastPrepared, true},
	} {
		if tc.lib == "gobwas" {
			a, _ := srv.Get(tc.lib)
			if _, reason := applicable(a, result.Cell{Lib: tc.lib, Workload: "broadcast", BroadcastMethod: tc.method}); !strings.Contains(reason, "ws.CompileFrame") {
				t.Fatalf("gobwas skip reason %q", reason)
			}
		}
		a, err := srv.Get(tc.lib)
		if err != nil {
			t.Fatal(err)
		}
		ok, reason := applicable(a, result.Cell{Lib: tc.lib, Workload: "broadcast", BroadcastMethod: tc.method})
		if ok != tc.ok || (!ok && reason == "") {
			t.Fatalf("%s %s: applicable %v %q", tc.lib, tc.method, ok, reason)
		}
	}
}

func TestParallelPreparedFacilityRecorded(t *testing.T) {
	m, err := resolveMethod(methodSpec{Broadcast: result.BroadcastPrepared}, methodSpec{})
	if err != nil {
		t.Fatal(err)
	}
	for lib, parallel := range map[string]bool{"gws": true, "fib": false, "gorilla": false} {
		c := result.Cell{Lib: lib, Workload: "broadcast"}
		if err := m.apply(&c, "gorilla"); err != nil {
			t.Fatal(err)
		}
		if c.BroadcastParallel != parallel {
			t.Fatalf("%s parallel = %v", lib, c.BroadcastParallel)
		}
	}
}

func TestBroadcastFanoutRecorded(t *testing.T) {
	m, err := resolveMethod(methodSpec{}, methodSpec{})
	if err != nil {
		t.Fatal(err)
	}
	if s := m.settings(); s["broadcast-fanout"] != result.BroadcastFanoutSerial || s["broadcast-probes"] != "0" {
		t.Fatalf("default settings %v", s)
	}
	m, err = resolveMethod(methodSpec{Probes: "16"}, methodSpec{Fanout: "parallel-8"})
	if err != nil {
		t.Fatal(err)
	}
	for _, wl := range []string{"broadcast", "echo"} {
		c := result.Cell{Lib: "maws-engine", Workload: wl}
		if err := m.apply(&c, "gorilla"); err != nil {
			t.Fatal(err)
		}
		broadcast := wl == "broadcast"
		if (c.BroadcastFanout == "parallel-8") != broadcast || (c.BroadcastFanoutQueue == result.BroadcastFanoutQueueDepth) != broadcast || (c.BroadcastProbes == 16) != broadcast {
			t.Fatalf("%s cell fan-out %q queue %d probes %d", wl, c.BroadcastFanout, c.BroadcastFanoutQueue, c.BroadcastProbes)
		}
	}
	m, _ = resolveMethod(methodSpec{}, methodSpec{})
	c := result.Cell{Lib: "maws-engine", Workload: "broadcast"}
	if err := m.apply(&c, "gorilla"); err != nil || c.BroadcastFanout != result.BroadcastFanoutSerial || c.BroadcastFanoutQueue != 0 {
		t.Fatalf("serial cell %+v %v", c, err)
	}
	for _, bad := range []methodSpec{{Fanout: "parallel"}, {Fanout: "parallel-1"}, {Fanout: "parallel-08"}, {Fanout: "parallel-x"}, {Fanout: "auto"}, {Probes: "-1"}, {Probes: "x"}, {Probes: "100000"}} {
		if _, err := resolveMethod(bad, methodSpec{}); err == nil {
			t.Fatalf("invalid %+v accepted", bad)
		}
	}
}

func TestBroadcastFanoutSkipsWithoutSupport(t *testing.T) {
	for _, tc := range []struct {
		lib, method, fanout string
		probes              int
		ok                  bool
	}{
		{"maws-engine", result.BroadcastWriteMessage, "parallel-8", 16, true},
		{"maws-engine", result.BroadcastPrepared, "parallel-8", 0, true},
		{"gws", result.BroadcastWriteMessage, "parallel-8", 16, true},
		{"gws", result.BroadcastPrepared, "parallel-8", 0, false},
		{"gws", result.BroadcastPrepared, result.BroadcastFanoutSerial, 0, true},
		{"nbio", result.BroadcastWriteMessage, "parallel-4", 0, true},
		{"coder", result.BroadcastWriteMessage, "parallel-4", 0, false},
		{"coder", result.BroadcastWriteMessage, result.BroadcastFanoutSerial, 0, true},
		{"coder", result.BroadcastWriteMessage, result.BroadcastFanoutSerial, 4, false},
		{"maws-stream", result.BroadcastWriteMessage, "parallel-4", 0, false},
	} {
		a, err := srv.Get(tc.lib)
		if err != nil {
			t.Fatal(err)
		}
		c := result.Cell{Lib: tc.lib, Workload: "broadcast", BroadcastMethod: tc.method, BroadcastFanout: tc.fanout, BroadcastProbes: tc.probes}
		if tc.method == result.BroadcastPrepared && a.Caps().PreparedBroadcast == "" {
			tc.ok = false // a core without PreparedMessage
		}
		ok, reason := applicable(a, c)
		if ok != tc.ok || (!ok && reason == "") {
			t.Fatalf("%+v: applicable %v %q", tc, ok, reason)
		}
	}
}

func TestVerifyBroadcastMethod(t *testing.T) {
	parallel := result.Cell{Workload: "broadcast", BroadcastFanout: "parallel-8", BroadcastProbes: 4}
	serial := result.Cell{Workload: "broadcast", BroadcastFanout: result.BroadcastFanoutSerial}
	workers := func(n int) *metric.FanoutStats { return &metric.FanoutStats{Workers: n} }
	probe := func(n int) *result.BroadcastProbeResults { return &result.BroadcastProbeResults{Conns: n} }
	for _, tc := range []struct {
		c  result.Cell
		b  *result.BroadcastAccounting
		ok bool
	}{
		{parallel, &result.BroadcastAccounting{ServerFanout: workers(8), Probe: probe(4)}, true},
		{parallel, &result.BroadcastAccounting{ServerFanout: workers(4), Probe: probe(4)}, false},
		{parallel, &result.BroadcastAccounting{Probe: probe(4)}, false},
		{parallel, &result.BroadcastAccounting{ServerFanout: workers(8)}, false},
		{parallel, nil, false},
		{serial, &result.BroadcastAccounting{}, true},
		{serial, &result.BroadcastAccounting{ServerFanout: workers(8)}, false},
		{serial, &result.BroadcastAccounting{Probe: probe(1)}, false},
		{result.Cell{Workload: "broadcast"}, nil, true},
	} {
		if err := verifyBroadcast(tc.c, tc.b); (err == nil) != tc.ok {
			t.Fatalf("%+v %+v: %v", tc.c, tc.b, err)
		}
	}
}
