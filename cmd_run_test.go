package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/report"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/workload"
)

func TestRunArchiveCapturesCLIOverridesOutsideCheckout(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bench-old")
	build := exec.Command("go", append(append([]string{"build"}, buildTagArgs()...), "-o", bin, ".")...)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build bench: %v\n%s", err, out)
	}
	outBase := filepath.Join(root, "results")
	run := exec.Command(bin, "run",
		"--preset", "smoke", "--lib", "maws-conn", "--base-gpc", "maws-conn",
		"--workload", "echo", "--sizes", "64B", "--conns", "1", "--payload", "random",
		"--compress", "raw", "--echo-client", "small-buffered", "--reps", "1", "--duration", "100ms", "--out", outBase)
	run.Dir = root
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("run copied bench outside checkout: %v\n%s", err, out)
	}
	entries, err := os.ReadDir(outBase)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("result dirs = %v, want one", entries)
	}
	dir := filepath.Join(outBase, entries[0].Name())

	var archived runArchive
	readJSONTestFile(t, filepath.Join(dir, "run.json"), &archived)
	if len(archived.Plans) != 1 {
		t.Fatalf("archived plans = %d, want 1", len(archived.Plans))
	}
	p := archived.Plans[0]
	if p.Cell.Lib != "maws-conn" || p.Cell.Workload != "echo" || p.Cell.Size != 64 || p.Cell.Conns != 1 || p.Cell.Payload != "random" || p.Cell.Compress {
		t.Fatalf("archived overridden cell = %+v", p.Cell)
	}
	if p.Repetitions != 1 || p.Duration != "100ms" || p.Payload == nil || p.Payload.TemplateSize != 64 {
		t.Fatalf("archived overridden plan = %+v", p)
	}

	var env report.Env
	readJSONTestFile(t, filepath.Join(dir, "env.json"), &env)
	if env.RunSettings["echo-client"] != "small-buffered" || archived.RunSettings["echo-client"] != "small-buffered" ||
		p.Cell.EchoClient != "small-buffered" || p.Cell.EchoLoadLibrary != "gorilla" || p.Cell.Engine != nil {
		t.Fatalf("echo method metadata: env=%v run=%v cell=%+v", env.RunSettings, archived.RunSettings, p.Cell)
	}
	if env.Executable.Name != "bench-old" || env.Executable.Revision == "" || len(env.Executable.SHA256) != 64 {
		t.Fatalf("executable provenance = %+v", env.Executable)
	}
	raw, err := os.Open(filepath.Join(dir, "raw.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	scan := bufio.NewScanner(raw)
	if !scan.Scan() {
		t.Fatalf("raw.jsonl has no row: %v", scan.Err())
	}
	var measured result.Result
	if err := json.Unmarshal(scan.Bytes(), &measured); err != nil {
		t.Fatal(err)
	}
	if measured.Cell != p.Cell || measured.Rep != 0 {
		t.Fatalf("raw cell %+v does not match archived plan %+v", measured.Cell, p.Cell)
	}
	if scan.Scan() {
		t.Fatal("raw.jsonl has more than one row")
	}
}

func readJSONTestFile(t *testing.T, path string, dst any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, dst); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

func TestRunArchiveReconstructsEffectiveOverriddenPlans(t *testing.T) {
	plans := []plan{{
		cell: result.Cell{Lib: "gws", Workload: "latency", Payload: "json", Size: 4096, Conns: 7, Rate: 321, Compress: true, Pacing: "batch", Pinned: true},
		p:    workload.Params{Duration: 175 * time.Millisecond, Warmup: 25 * time.Millisecond}, reps: 4,
	}}
	wantArgs := []string{"--preset", "smoke", "--lib", "gws", "--workload", "latency", "--sizes", "4KiB", "--conns", "7", "--payload", "json", "--compress", "deflate", "--reps", "4", "--duration", "175ms", "--pacing", "batch", "--load-client", "maws", "--pin"}
	archived := archiveRun("smoke", "", wantArgs, "maws", true, plans, report.Options{BaseGPC: "gws"})
	b, err := json.Marshal(archived)
	if err != nil {
		t.Fatal(err)
	}
	var got runArchive
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Arguments, " ") != strings.Join(wantArgs, " ") || got.LoadClient != "maws" {
		t.Fatalf("invocation lost: args=%v load-client=%q", got.Arguments, got.LoadClient)
	}
	if len(got.Plans) != 1 {
		t.Fatalf("plans = %d, want 1", len(got.Plans))
	}
	p := got.Plans[0]
	if p.Cell != plans[0].cell || p.Repetitions != 4 || p.Duration != "175ms" || p.Warmup != "25ms" {
		t.Fatalf("effective plan = %+v", p)
	}
	if p.Payload == nil || p.Payload.Seed == 0 || len(p.Payload.TemplateSHA256) != 64 || got.Baselines.GPC != "gws" {
		t.Fatalf("payload/baseline provenance incomplete: %+v", p)
	}
	if p.Payload.TemplateSize != 4096 || p.Payload.DynamicPrefixBytes != 16 || p.Payload.DynamicPrefix != "actual_and_intended_time_unix_nano_be" {
		t.Fatalf("latency payload policy = %+v", p.Payload)
	}
}

func TestArchivePlansDoesNotGenerateSkippedPayload(t *testing.T) {
	plans := []plan{{cell: result.Cell{Workload: "echo", Payload: "random", Size: 128 << 30}, skip: ">budget"}}
	got := archivePlans(plans, func(payload.Kind, int) string {
		t.Fatal("digest called for skipped plan")
		return ""
	})
	if len(got) != 1 || got[0].Payload != nil {
		t.Fatalf("skipped plan payload = %+v, want nil", got)
	}
}

func TestArchivePlansRecordsEffectivePayloadTemplates(t *testing.T) {
	plans := []plan{
		{cell: result.Cell{Lib: "a", Workload: "echo", Payload: "json", Size: 1}},
		{cell: result.Cell{Lib: "b", Workload: "echo", Payload: "json", Size: 1}},
		{cell: result.Cell{Workload: "echo", Payload: "json", Size: 16}},
		{cell: result.Cell{Workload: "broadcast", Payload: "json", Size: 1}},
		{cell: result.Cell{Workload: "latency", Payload: "json", Size: 1}},
		{cell: result.Cell{Workload: "churn", Payload: "random", Size: 256}},
		{cell: result.Cell{Workload: "idle", Payload: "random"}},
	}
	var calls []int
	got := archivePlans(plans, func(_ payload.Kind, size int) string {
		calls = append(calls, size)
		return strings.Repeat("a", 64)
	})
	if strings.Join(intStrings(calls), ",") != "1,16,8" {
		t.Fatalf("digest sizes = %v, want one digest per effective template [1 16 8]", calls)
	}
	if p := got[3].Payload; p.TemplateSize != 8 || p.DynamicPrefixBytes != 8 || p.DynamicPrefix != "send_time_unix_nano_be" {
		t.Fatalf("broadcast payload = %+v", p)
	}
	if p := got[4].Payload; p.TemplateSize != 16 || p.DynamicPrefixBytes != 16 || p.DynamicPrefix != "actual_and_intended_time_unix_nano_be" {
		t.Fatalf("latency payload = %+v", p)
	}
	if p := got[5].Payload; p.Generator != "literal" || p.Kind != "ping" || p.TemplateSize != 4 || len(p.TemplateSHA256) != 64 {
		t.Fatalf("churn payload = %+v", p)
	}
	if got[6].Payload != nil {
		t.Fatalf("idle payload = %+v, want nil", got[6].Payload)
	}
}

func intStrings(xs []int) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = strconv.Itoa(x)
	}
	return out
}

func TestTSPrefixIsISO8601UTC(t *testing.T) {
	got := tsPrefix()
	ts, err := time.Parse(time.RFC3339, got)
	if err != nil {
		t.Fatalf("tsPrefix() = %q, not RFC 3339: %v", got, err)
	}
	if _, off := ts.Zone(); off != 0 {
		t.Errorf("tsPrefix() = %q, want UTC (Z offset)", got)
	}
	if d := time.Since(ts); d < -2*time.Second || d > 2*time.Second {
		t.Errorf("tsPrefix() = %q, not the current wall clock", got)
	}
}

// TestEstimateRun pins the preflight estimate arithmetic: window + warmup +
// spawn + dial time per rep, with skip and capability-forfeit plans free
func TestEstimateRun(t *testing.T) {
	mk := func(payload string, conns, reps int, warmup, dur time.Duration, compress bool, skip string) plan {
		return plan{
			cell: result.Cell{Lib: "maws-conn", Workload: "echo", Payload: payload, Conns: conns, Compress: compress},
			p:    workload.Params{Warmup: warmup, Duration: dur},
			reps: reps,
			skip: skip,
		}
	}
	plans := []plan{
		// 2 reps x (1s + 3s + 2s spawn + 10000/10000s dial) = 14s
		mk("random", 10000, 2, time.Second, 3*time.Second, false, ""),
		// budget-skipped: free
		mk("random", 30000, 5, time.Second, 3*time.Second, false, ">budget"),
		// capability-forfeit (ramp payload barred from compression cells): free
		mk("ramp", 100, 5, time.Second, 3*time.Second, true, ""),
	}
	if got, want := estimateRun(plans), 14*time.Second; got != want {
		t.Errorf("estimateRun = %s, want %s", got, want)
	}
}

// TestMaxChurnActive verifies the preflight estimate uses the churn plans'
// actual warmup+duration (churn Warmup=0), ignoring skips and other workloads
func TestMaxChurnActive(t *testing.T) {
	mk := func(wl, skip string, warmup, dur time.Duration) plan {
		return plan{
			cell: result.Cell{Lib: "maws-conn", Workload: wl},
			p:    workload.Params{Warmup: warmup, Duration: dur},
			skip: skip,
		}
	}
	cases := []struct {
		name  string
		plans []plan
		want  time.Duration
	}{
		{"no churn", []plan{mk("echo", "", time.Second, 3*time.Second)}, 0},
		{"skipped churn ignored", []plan{mk("churn", "unsupported", 0, 30*time.Second)}, 0},
		{"churn warmup=0 uses duration only",
			[]plan{mk("echo", "", time.Second, 3*time.Second), mk("churn", "", 0, 3*time.Second)},
			3 * time.Second},
		{"max over churn plans",
			[]plan{mk("churn", "", 0, 3*time.Second), mk("churn", "", time.Second, 5*time.Second)},
			6 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := maxChurnActive(tc.plans); got != tc.want {
				t.Errorf("maxChurnActive = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestBaselinePrecedence pins flag-over-preset for the per-group report baselines
func TestBaselinePrecedence(t *testing.T) {
	cases := []struct{ flag, preset, want string }{
		{"nbio", "maws-engine", "nbio"}, // the flag overrides what the preset recorded
		{"", "maws-engine", "maws-engine"},
		{"nbio", "", "nbio"},
		{"", "", ""}, // neither: a present group then fails validation
	}
	for _, tc := range cases {
		if got := firstNonEmpty(tc.flag, tc.preset); got != tc.want {
			t.Errorf("firstNonEmpty(%q, %q) = %q, want %q", tc.flag, tc.preset, got, tc.want)
		}
	}
}

// TestParseValuesMode pins the --values switch: relative is the default notation and an
// unknown mode is a loud error, never a silent fallback
func TestParseValuesMode(t *testing.T) {
	if abs, err := parseValuesMode("relative"); err != nil || abs {
		t.Errorf("parseValuesMode(relative) = %v,%v; want false,nil", abs, err)
	}
	if abs, err := parseValuesMode("absolute"); err != nil || !abs {
		t.Errorf("parseValuesMode(absolute) = %v,%v; want true,nil", abs, err)
	}
	if _, err := parseValuesMode("ratio"); err == nil {
		t.Error("parseValuesMode must reject an unknown mode")
	}
}

// TestPlanLibsDistinct pins the library list the startup baseline check runs against:
// every library the matrix will touch, once, in plan order
func TestPlanLibsDistinct(t *testing.T) {
	mk := func(lib string) plan { return plan{cell: result.Cell{Lib: lib, Workload: "echo"}} }
	got := planLibs([]plan{mk("maws-engine"), mk("gorilla"), mk("maws-engine")})
	if len(got) != 2 || got[0] != "maws-engine" || got[1] != "gorilla" {
		t.Errorf("planLibs = %v, want [maws-engine gorilla]", got)
	}
}

// exampleCommands pulls the "bench run ..." command lines out of a help-text block,
// joining backslash continuations, so a test reads exactly what a user is handed
func exampleCommands(block string) []string {
	var out []string
	var cur string
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if cur == "" && !strings.HasPrefix(line, "bench run ") {
			continue
		}
		cont := strings.HasSuffix(line, `\`)
		cur += " " + strings.TrimSuffix(line, `\`)
		if !cont {
			out = append(out, strings.TrimSpace(cur))
			cur = ""
		}
	}
	return out
}

// exampleFlags parses a command line's "--name value" pairs. A flag whose next token is
// another flag (or the end) is a boolean; no example uses one today, and reading it as a
// value would silently swallow the flag after it.
func exampleFlags(cmdline string) map[string]string {
	tok := strings.Fields(cmdline)
	out := map[string]string{}
	for i := 0; i < len(tok); i++ {
		name := strings.TrimPrefix(tok[i], "--")
		if name == tok[i] {
			continue
		}
		if i+1 < len(tok) && !strings.HasPrefix(tok[i+1], "--") {
			out[name] = tok[i+1]
			i++
			continue
		}
		out[name] = "true"
	}
	return out
}

// TestRunUsageExamplesResolveBaselines drives every example "bench run -h" prints through
// the startup gate a reader would hit: the matrix it expands, the libraries that matrix
// touches, and the per-group baselines resolved flag-over-preset. An example that names a
// catalog outside the repo cannot be expanded and is skipped by name, not silently.
func TestRunUsageExamplesResolveBaselines(t *testing.T) {
	set, err := loadPresets("")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, cmdline := range exampleCommands(runExamples) {
		f := exampleFlags(cmdline)
		if f["presets"] != "" {
			continue // an illustrative external catalog: nothing in the repo to resolve
		}
		name := f["preset"]
		if name == "" {
			name = "smoke" // the --preset default in cmdRun
		}
		preset, err := set.Resolve(name)
		if err != nil {
			t.Fatalf("%s: %v", cmdline, err)
		}
		conns, err := parseInts(f["conns"])
		if err != nil {
			t.Fatalf("%s: --conns: %v", cmdline, err)
		}
		sizes, err := parseSizes(f["sizes"])
		if err != nil {
			t.Fatalf("%s: --sizes: %v", cmdline, err)
		}
		plans := buildMatrix(preset, matrixOpts{
			libs:     splitCSV(f["lib"]),
			wls:      splitCSV(f["workload"]),
			sizes:    sizes,
			conns:    conns,
			payloads: splitCSV(f["payload"]),
			compress: splitCSV(f["compress"]),
		})
		if len(plans) == 0 {
			t.Fatalf("%s: expands to no cells", cmdline)
		}
		opts := report.Options{
			BaseEpoll:  firstNonEmpty(f["base-epoll"], preset.BaseEpoll),
			BaseGPC:    firstNonEmpty(f["base-gpc"], preset.BaseGPC),
			BaseStream: firstNonEmpty(f["base-stream"], preset.BaseStream),
		}
		if err := report.ValidateBaselines(planLibs(plans), opts); err != nil {
			t.Errorf("%s\n  fails at startup: %v", cmdline, err)
		}
		checked++
	}
	if checked < 2 {
		t.Fatalf("only %d example(s) were resolvable; the help block must carry runnable ones", checked)
	}
}

// TestRunBaselineValidationRejectsMissing pins the startup gate: a matrix whose group
// has no baseline fails before any cell runs, with an error naming that group's members
func TestRunBaselineValidationRejectsMissing(t *testing.T) {
	libs := planLibs([]plan{{cell: result.Cell{Lib: "maws-engine"}}, {cell: result.Cell{Lib: "gorilla"}}})
	err := report.ValidateBaselines(libs, report.Options{BaseEpoll: "maws-engine"})
	if err == nil {
		t.Fatal("a present group with no baseline must fail at startup")
	}
	for _, want := range []string{"gorilla", "--base-gpc"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("startup error %q must mention %q", err, want)
		}
	}
	if err := report.ValidateBaselines(libs, report.Options{BaseEpoll: "maws-engine", BaseGPC: "gorilla"}); err != nil {
		t.Errorf("a fully-resolved matrix must pass: %v", err)
	}

	// A --base-* naming a library of another group is rejected even when this matrix has no
	// column for that group. baselineOverrides stamps every resolved value into the results
	// dir's preset.yml, and the preset loader checks membership regardless of presence, so
	// accepting it here writes a file bench cannot read back.
	bad := report.Options{BaseEpoll: "maws-engine", BaseGPC: "gorilla", BaseStream: "gorilla"}
	if err := report.ValidateBaselines(libs, bad); err == nil {
		t.Error("--base-stream naming a goroutine-per-conn library must fail at startup")
	} else if !strings.Contains(err.Error(), "--base-stream") {
		t.Errorf("startup error %q must name the flag that is wrong", err)
	}
}
