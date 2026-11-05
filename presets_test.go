package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/report"
)

func embeddedSet(t *testing.T) *presetSet {
	t.Helper()
	d, err := parsePresetsDoc(embeddedPresets)
	if err != nil {
		t.Fatalf("parse embedded: %v", err)
	}
	return &presetSet{raw: d.Presets, colors: d.Colors}
}

// fixtureSet loads the test-only catalog (testdata/fixture-presets.yml) so the
// mechanism tests never depend on the shipping presets.yml
func fixtureSet(t *testing.T) *presetSet {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "fixture-presets.yml"))
	if err != nil {
		t.Fatalf("read fixture catalog: %v", err)
	}
	d, err := parsePresetsDoc(b)
	if err != nil {
		t.Fatalf("parse fixture catalog: %v", err)
	}
	return &presetSet{raw: d.Presets, colors: d.Colors}
}

func sortedNames(s *presetSet) []string {
	names := make([]string, 0, len(s.raw))
	for n := range s.raw {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func regenGoldens(t *testing.T, name string, lines []string) {
	if os.Getenv("BENCH_REGEN") != "1" {
		return
	}
	path := filepath.Join("testdata", "golden_"+name+".txt")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("regen %s: %v", path, err)
	}
}

// TestEmbeddedCatalogInvariants checks the shipping catalog without pinning any
// name or value: every entry must resolve and yield a runnable cell
func TestEmbeddedCatalogInvariants(t *testing.T) {
	set := embeddedSet(t)
	names := sortedNames(set)
	if len(names) == 0 {
		t.Fatal("embedded catalog is empty")
	}
	for _, name := range names {
		p, err := set.Resolve(name)
		if err != nil {
			t.Errorf("resolve %s: %v", name, err)
			continue
		}
		if p.Reps < 1 {
			t.Errorf("%s: reps=%d, want >=1", name, p.Reps)
		}
		if time.Duration(p.Duration) <= 0 || time.Duration(p.Warmup) < 0 {
			t.Errorf("%s timing: dur=%s warm=%s", name, time.Duration(p.Duration), time.Duration(p.Warmup))
		}
		if len(p.Workloads) == 0 {
			t.Errorf("%s: no workloads", name)
		}
		plans := buildMatrix(p, matrixOpts{})
		runnable := 0
		for _, pl := range plans {
			if pl.skip == "" {
				runnable++
			}
			if pl.reps < 1 {
				t.Errorf("%s: cell %s/%s has reps=%d, want >=1", name, pl.cell.Lib, pl.cell.Workload, pl.reps)
			}
			// Open-loop workloads drive a fixed offered rate; a cell without one
			// would divide by zero in the driver's interval math
			if wl := pl.cell.Workload; wl == "latency" || wl == "broadcast" {
				if pl.cell.Rate <= 0 || pl.p.Rate != pl.cell.Rate {
					t.Errorf("%s: %s cell rate=%d params rate=%d, want a positive shared rate",
						name, wl, pl.cell.Rate, pl.p.Rate)
				}
			}
			if wl := pl.cell.Workload; wl == "echo" || wl == "broadcast" || wl == "latency" {
				if pl.p.Warmup != time.Duration(p.Warmup) {
					t.Errorf("%s: %s warmup=%s, want %s", name, wl, pl.p.Warmup, time.Duration(p.Warmup))
				}
			}
		}
		if runnable == 0 {
			t.Errorf("%s: matrix has %d plans but no runnable cells", name, len(plans))
		}
	}
}

// TestMatrixEquivalenceGolden pins each fixture preset's exact plan list against
// testdata/golden_<name>.txt; regen after editing the fixture with BENCH_REGEN=1
func TestMatrixEquivalenceGolden(t *testing.T) {
	set := fixtureSet(t)
	for _, name := range sortedNames(set) {
		p, err := set.Resolve(name)
		if err != nil {
			t.Fatalf("resolve %s: %v", name, err)
		}
		plans := buildMatrix(p, matrixOpts{})
		got := planFingerprints(plans)
		sort.Strings(got)
		regenGoldens(t, name, got)

		golden := filepath.Join("testdata", "golden_"+name+".txt")
		b, err := os.ReadFile(golden)
		if err != nil {
			t.Fatalf("read golden %s (run BENCH_REGEN=1 go test after editing the fixture): %v", golden, err)
		}
		want := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(got) != len(want) {
			t.Fatalf("%s: %d plans, golden has %d", name, len(got), len(want))
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s[%d]:\n got=%s\nwant=%s", name, i, got[i], want[i])
			}
		}
	}
}

// TestInflightBudgetCarvesSkips pins max-inflight-bytes: over-budget echo corners
// surface as skip plans, everything under budget stays runnable
func TestInflightBudgetCarvesSkips(t *testing.T) {
	set := fixtureSet(t)
	p, err := set.Resolve("fx-all")
	if err != nil {
		t.Fatal(err)
	}
	skips, runnable := 0, 0
	for _, pl := range buildMatrix(p, matrixOpts{}) {
		if pl.cell.Workload != "echo" {
			continue
		}
		over := int64(pl.cell.Size)*int64(pl.cell.Conns) > 512<<20
		switch {
		case pl.skip != "" && !over:
			t.Errorf("under-budget echo cell skipped: size=%d conns=%d (%s)", pl.cell.Size, pl.cell.Conns, pl.skip)
		case pl.skip == "" && over:
			t.Errorf("over-budget echo cell not skipped: size=%d conns=%d", pl.cell.Size, pl.cell.Conns)
		case pl.skip != "":
			skips++
		default:
			runnable++
		}
	}
	if skips == 0 || runnable == 0 {
		t.Errorf("fixture must exercise both sides of the budget: skips=%d runnable=%d", skips, runnable)
	}
}

func TestDeflatePayloadCrossProduct(t *testing.T) {
	set := fixtureSet(t)
	p, err := set.Resolve("fx-deflate")
	if err != nil {
		t.Fatal(err)
	}
	got := planFingerprints(buildMatrix(p, matrixOpts{}))
	libs := effectiveLibs(p, matrixOpts{})
	eqStrs(t, "fx-deflate libs", libs, []string{"gws", "maws-engine"})
	if want := len(libs) * 3 * 2; len(got) != want { // libs x payloads x compression
		t.Errorf("fx-deflate plan count: got %d, want %d", len(got), want)
	}
	seen := map[string]int{}
	for _, l := range got {
		if !strings.Contains(l, "wl=echo ") {
			t.Errorf("fx-deflate cell not echo: %s", l)
		}
		for _, c := range []string{"json", "prose", "random"} {
			for _, comp := range []string{"comp=true", "comp=false"} {
				if strings.Contains(l, "payload="+c+" ") && strings.Contains(l, comp+" ") {
					seen[c+"/"+comp]++
				}
			}
		}
	}
	for _, c := range []string{"json", "prose", "random"} {
		for _, comp := range []string{"comp=true", "comp=false"} {
			if seen[c+"/"+comp] != len(libs) {
				t.Errorf("fx-deflate %s %s: %d cells, want %d", c, comp, seen[c+"/"+comp], len(libs))
			}
		}
	}
}

func TestBroadcastSweepsAxes(t *testing.T) {
	set := &presetSet{raw: map[string]map[string]any{
		"x": {
			"reps": 1, "duration": "1s", "warmup": "0s",
			"libs": []any{"maws-engine"},
			"workloads": map[string]any{
				"broadcast": map[string]any{
					"message-size": []any{"256B", "1KiB"},
					"connections":  []any{1000},
					"rate":         3000,
					"payload":      []any{"random", "json"},
					"compression":  []any{"raw", "deflate"},
				},
			},
		},
	}}
	p, err := set.Resolve("x")
	if err != nil {
		t.Fatal(err)
	}
	plans := buildMatrix(p, matrixOpts{})
	if len(plans) != 8 {
		t.Fatalf("broadcast cross-product: got %d cells, want 8", len(plans))
	}
	seen := map[string]bool{}
	for _, pl := range plans {
		c := pl.cell
		if c.Workload != "broadcast" || c.Rate != 3000 {
			t.Errorf("unexpected cell: %+v", c)
		}
		seen[fmt.Sprintf("%d/%s/%t", c.Size, c.Payload, c.Compress)] = true
	}
	for _, k := range []string{"256/random/false", "256/json/true", "1024/json/false", "1024/random/true"} {
		if !seen[k] {
			t.Errorf("missing broadcast cell %s", k)
		}
	}
}

// TestPerSizeRateExpansion pins the {size: rate} form of `rate`: every emitted
// latency cell carries its own size's rate, not one scalar shared across sizes
func TestPerSizeRateExpansion(t *testing.T) {
	set := &presetSet{raw: map[string]map[string]any{
		"x": {
			"reps": 1, "duration": "1s", "warmup": "0s",
			"libs": []any{"maws-engine"},
			"workloads": map[string]any{
				"latency": map[string]any{
					"message-size": []any{"1KiB", "64KiB"},
					"connections":  []any{100},
					"rate":         map[string]any{"1KiB": 50000, "64KiB": 12500},
					"payload":      []any{"random"},
					"compression":  []any{"raw"},
				},
			},
		},
	}}
	p, err := set.Resolve("x")
	if err != nil {
		t.Fatal(err)
	}
	plans := buildMatrix(p, matrixOpts{})
	if len(plans) != 2 {
		t.Fatalf("per-size rate cross-product: got %d cells, want 2", len(plans))
	}
	want := map[int]int{1 << 10: 50000, 64 << 10: 12500}
	seen := map[int]bool{}
	for _, pl := range plans {
		w, ok := want[pl.cell.Size]
		if !ok {
			t.Fatalf("unexpected cell size %d", pl.cell.Size)
		}
		if pl.cell.Rate != w || pl.p.Rate != w {
			t.Errorf("size %s: cell rate=%d params rate=%d, want %d",
				sizeLabel(pl.cell.Size), pl.cell.Rate, pl.p.Rate, w)
		}
		seen[pl.cell.Size] = true
	}
	if len(seen) != 2 {
		t.Errorf("sizes emitted: %v, want both 1KiB and 64KiB", seen)
	}
}

// TestPerSizeRateValidation pins the map-form guard rails: the map must cover the
// message-size list exactly and requires one
func TestPerSizeRateValidation(t *testing.T) {
	mk := func(axes map[string]any) error {
		set := &presetSet{raw: map[string]map[string]any{
			"x": {"reps": 1, "duration": "1s", "warmup": "0s",
				"workloads": map[string]any{"latency": axes}},
		}}
		_, err := set.Resolve("x")
		return err
	}
	cases := []struct {
		name string
		axes map[string]any
		want string
	}{
		{"missing size entry",
			map[string]any{"message-size": []any{"1KiB", "64KiB"}, "rate": map[string]any{"1KiB": 1000}},
			"no entry for message-size 64KiB"},
		{"entry without matching size",
			map[string]any{"message-size": []any{"1KiB"}, "rate": map[string]any{"1KiB": 1000, "4KiB": 2000}},
			"entry 4KiB matches no message-size"},
		{"map without message-size",
			map[string]any{"rate": map[string]any{"1KiB": 1000}},
			"requires an explicit message-size list"},
		{"bad size key",
			map[string]any{"message-size": []any{"1KiB"}, "rate": map[string]any{"bogus": 1000}},
			"invalid size"},
		{"non-int value",
			map[string]any{"message-size": []any{"1KiB"}, "rate": map[string]any{"1KiB": "fast"}},
			"rate[1KiB]"},
		{"zero rate entry",
			map[string]any{"message-size": []any{"1KiB"}, "rate": map[string]any{"1KiB": 0}},
			"want a positive rate"},
		{"negative rate entry",
			map[string]any{"message-size": []any{"1KiB"}, "rate": map[string]any{"1KiB": -5}},
			"want a positive rate"},
		{"negative scalar rate",
			map[string]any{"rate": -100},
			"want a positive rate"},
	}
	for _, tc := range cases {
		err := mk(tc.axes)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want error containing %q", tc.name, err, tc.want)
		}
	}
	if err := mk(map[string]any{"rate": 5000}); err != nil {
		t.Errorf("scalar rate without message-size: unexpected error %v", err)
	}
}

func TestLibsAllAndList(t *testing.T) {
	mk := func(libs any) Preset {
		raw := map[string]any{
			"reps": 1, "duration": "1s", "warmup": "0s",
			"workloads": map[string]any{"echo": map[string]any{}},
		}
		if libs != nil {
			raw["libs"] = libs
		}
		set := &presetSet{raw: map[string]map[string]any{"x": raw}}
		p, err := set.Resolve("x")
		if err != nil {
			t.Fatalf("resolve libs=%v: %v", libs, err)
		}
		return p
	}
	if p := mk("all"); p.Libs != nil {
		t.Errorf(`libs: all -> got %v, want nil`, p.Libs)
	}
	if p := mk(nil); p.Libs != nil {
		t.Errorf("libs omitted -> got %v, want nil", p.Libs)
	}
	if got := effectiveLibs(mk("all"), matrixOpts{}); len(got) == 0 {
		t.Errorf("libs: all resolved to no providers")
	}
	p := mk([]any{"maws-engine", "gws"})
	eqStrs(t, "libs list", []string(p.Libs), []string{"maws-engine", "gws"})
	got := effectiveLibs(p, matrixOpts{})
	eqStrs(t, "effectiveLibs", got, []string{"gws", "maws-engine"})
}

func TestAxisValidationPerWorkload(t *testing.T) {
	cases := []struct {
		wl, axis string
		val      any
	}{
		{"idle", "message-size", []any{"1KiB"}},
		{"idle", "rate", 100},
		{"churn", "message-size", []any{"1KiB"}},
		{"churn", "payload", []any{"random"}},
		{"echo", "rate", 100},
	}
	for _, tc := range cases {
		set := &presetSet{raw: map[string]map[string]any{
			"x": {
				"reps": 1, "duration": "1s", "warmup": "0s",
				"workloads": map[string]any{tc.wl: map[string]any{tc.axis: tc.val}},
			},
		}}
		_, err := set.Resolve("x")
		if err == nil {
			t.Errorf("%s+%s: expected error, got nil", tc.wl, tc.axis)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, tc.wl) || !strings.Contains(msg, tc.axis) || !strings.Contains(msg, "does not support") {
			t.Errorf("%s+%s: error missing workload/axis/'does not support': %v", tc.wl, tc.axis, err)
		}
	}
	set := &presetSet{raw: map[string]map[string]any{
		"x": {"reps": 1, "duration": "1s", "warmup": "0s",
			"workloads": map[string]any{"idle": map[string]any{"message-size": []any{"1KiB"}}}},
	}}
	_, err := set.Resolve("x")
	want := `preset "x": workload "idle" does not support "message-size" (valid: connections, reps, duration, cells)`
	if err == nil || err.Error() != want {
		t.Errorf("idle/message-size error:\n got=%v\nwant=%s", err, want)
	}
}

func TestUnknownWorkloadName(t *testing.T) {
	set := &presetSet{raw: map[string]map[string]any{
		"x": {"reps": 1, "duration": "1s", "warmup": "0s",
			"workloads": map[string]any{"bogus": map[string]any{}}},
	}}
	_, err := set.Resolve("x")
	if err == nil || !strings.Contains(err.Error(), "unknown workload") || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("want unknown-workload error, got %v", err)
	}
}

func TestExternalPrecedence(t *testing.T) {
	// Pick embedded names dynamically so this survives catalog edits: override the
	// first name, leave the last untouched
	embNames := sortedNames(embeddedSet(t))
	if len(embNames) < 2 {
		t.Skip("needs at least two embedded presets")
	}
	overridden, untouched := embNames[0], embNames[len(embNames)-1]

	dir := t.TempDir()
	ext := filepath.Join(dir, "p.yml")
	body := `presets:
  ` + overridden + `:
    reps: 9
    duration: 2s
    warmup: 100ms
    workloads:
      echo: { message-size: [2KiB], payload: [json], compression: [raw] }
      idle: { connections: [7] }
  soak:
    reps: 1
    duration: 1s
    warmup: 0s
    workloads:
      echo: { message-size: [1KiB], payload: [random], compression: [raw] }
`
	if err := os.WriteFile(ext, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := loadPresets(ext)
	if err != nil {
		t.Fatal(err)
	}
	p, err := set.Resolve(overridden)
	if err != nil {
		t.Fatal(err)
	}
	if p.Reps != 9 || p.Workloads["idle"].Connections[0] != 7 {
		t.Errorf("external did not replace embedded %q: reps=%d idle=%v", overridden, p.Reps, p.Workloads["idle"].Connections)
	}
	if _, err := set.Resolve("soak"); err != nil {
		t.Errorf("new external preset not added: %v", err)
	}
	if _, err := set.Resolve(untouched); err != nil {
		t.Errorf("embedded %q lost: %v", untouched, err)
	}
}

func TestValidationUnknownRefs(t *testing.T) {
	cases := map[string]map[string]any{
		"badlib":     {"reps": 1, "duration": "1s", "warmup": "0s", "libs": []any{"nope"}, "workloads": map[string]any{"echo": map[string]any{}}},
		"badpayload": {"reps": 1, "duration": "1s", "warmup": "0s", "workloads": map[string]any{"echo": map[string]any{"payload": []any{"nope"}}}},
		"badcomp":    {"reps": 1, "duration": "1s", "warmup": "0s", "workloads": map[string]any{"echo": map[string]any{"compression": []any{"gzip"}}}},
	}
	for name, raw := range cases {
		set := &presetSet{raw: map[string]map[string]any{name: raw}}
		_, err := set.Resolve(name)
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: want validation error naming preset, got %v", name, err)
		}
	}
}

func TestValidationUnknownField(t *testing.T) {
	set := &presetSet{raw: map[string]map[string]any{
		"x": {"reps": 1, "duration": "1s", "warmup": "0s", "bogus": 5,
			"workloads": map[string]any{"echo": map[string]any{}}},
	}}
	_, err := set.Resolve("x")
	if err == nil || !strings.Contains(err.Error(), "x") {
		t.Fatalf("want unknown-field error naming preset, got %v", err)
	}
}

func TestUnknownPresetListsNames(t *testing.T) {
	set := embeddedSet(t)
	names := sortedNames(set)
	_, err := set.Resolve("does-not-exist")
	if err == nil || !strings.Contains(err.Error(), "available") {
		t.Fatalf("want error listing available names, got %v", err)
	}
	for _, n := range names {
		if !strings.Contains(err.Error(), n) {
			t.Errorf("error listing misses embedded preset %q: %v", n, err)
		}
	}
}

// TestCellsExpansion pins the fx-cells fixture beyond the golden: exact points
// with defaults filled in, per-cell rates with the scalar fallback, per-workload
// reps/duration overrides, and the budget carve inside a cells list
func TestCellsExpansion(t *testing.T) {
	set := fixtureSet(t)
	p, err := set.Resolve("fx-cells")
	if err != nil {
		t.Fatal(err)
	}
	plans := buildMatrix(p, matrixOpts{})

	byWL := map[string][]plan{}
	for _, pl := range plans {
		byWL[pl.cell.Workload] = append(byWL[pl.cell.Workload], pl)
	}

	echo := byWL["echo"]
	if len(echo) != 3 {
		t.Fatalf("echo: %d plans, want 3", len(echo))
	}
	wantEcho := []struct {
		size, conns int
		skip        bool
	}{
		{1 << 10, 100, false},
		{1 << 20, 1000, true}, // 1GiB in flight > 512MiB budget
		{64 << 10, 32, false}, // partial cell: conns falls back to connsForSize
	}
	for i, w := range wantEcho {
		pl := echo[i]
		if pl.cell.Size != w.size || pl.cell.Conns != w.conns || (pl.skip != "") != w.skip {
			t.Errorf("echo[%d]: size=%d conns=%d skip=%q, want size=%d conns=%d skip=%v",
				i, pl.cell.Size, pl.cell.Conns, pl.skip, w.size, w.conns, w.skip)
		}
		if pl.reps != 3 || pl.p.Duration != 2*time.Second {
			t.Errorf("echo[%d]: reps=%d dur=%s, want run-level 3/2s", i, pl.reps, pl.p.Duration)
		}
	}

	lat := byWL["latency"]
	if len(lat) != 2 {
		t.Fatalf("latency: %d plans, want 2", len(lat))
	}
	wantLat := []struct{ size, conns, rate int }{
		{1 << 10, 10, 1000},
		{4 << 10, 100, 700}, // no cell rate: workload scalar fallback
	}
	for i, w := range wantLat {
		pl := lat[i]
		if pl.cell.Size != w.size || pl.cell.Conns != w.conns || pl.cell.Rate != w.rate || pl.p.Rate != w.rate {
			t.Errorf("latency[%d]: size=%d conns=%d rate=%d/%d, want %+v",
				i, pl.cell.Size, pl.cell.Conns, pl.cell.Rate, pl.p.Rate, w)
		}
		if pl.reps != 1 || pl.p.Duration != 5*time.Second {
			t.Errorf("latency[%d]: reps=%d dur=%s, want overrides 1/5s", i, pl.reps, pl.p.Duration)
		}
	}

	if bc := byWL["broadcast"]; len(bc) != 1 {
		t.Errorf("broadcast: %d plans, want 1", len(bc))
	} else if c := bc[0].cell; c.Size != 256 || c.Conns != 50 || c.Rate != 500 {
		t.Errorf("broadcast cell: %+v", c)
	}

	if idle := byWL["idle"]; len(idle) != 1 {
		t.Errorf("idle: %d plans, want 1", len(idle))
	} else if pl := idle[0]; pl.cell.Conns != 25 || pl.reps != 1 || pl.p.Duration != 4*time.Second {
		t.Errorf("idle: conns=%d reps=%d hold=%s, want 25/1/4s", pl.cell.Conns, pl.reps, pl.p.Duration)
	}

	if ch := byWL["churn"]; len(ch) != 1 {
		t.Errorf("churn: %d plans, want 1", len(ch))
	} else if pl := ch[0]; pl.cell.Conns != 8 || pl.reps != 2 || pl.p.Duration != 3*time.Second {
		t.Errorf("churn: conns=%d reps=%d dur=%s, want 8/2/3s", pl.cell.Conns, pl.reps, pl.p.Duration)
	}
}

// TestIdleHoldDefaultUnchanged pins that the run-level duration still never
// stretches idle's 2s memory-settle hold; only an explicit workload duration does
func TestIdleHoldDefaultUnchanged(t *testing.T) {
	set := &presetSet{raw: map[string]map[string]any{
		"x": {"reps": 1, "duration": "30s", "warmup": "0s",
			"libs":      []any{"maws-conn"},
			"workloads": map[string]any{"idle": map[string]any{"connections": []any{10}}}},
	}}
	p, err := set.Resolve("x")
	if err != nil {
		t.Fatal(err)
	}
	plans := buildMatrix(p, matrixOpts{})
	if len(plans) != 1 || plans[0].p.Duration != 2*time.Second {
		t.Errorf("idle hold: %v, want fixed 2s", plans[0].p.Duration)
	}
}

func TestCellsValidation(t *testing.T) {
	mk := func(wl string, axes map[string]any) error {
		set := &presetSet{raw: map[string]map[string]any{
			"x": {"reps": 1, "duration": "1s", "warmup": "0s",
				"workloads": map[string]any{wl: axes}},
		}}
		_, err := set.Resolve("x")
		return err
	}
	cell := func(kv map[string]any) []any { return []any{kv} }
	cases := []struct {
		name, wl string
		axes     map[string]any
		want     string
	}{
		{"cells plus message-size list", "echo",
			map[string]any{"message-size": []any{"1KiB"}, "cells": cell(map[string]any{"connections": 10})},
			"cells replaces the message-size/connections axis lists"},
		{"cells plus connections list", "latency",
			map[string]any{"connections": []any{10}, "cells": cell(map[string]any{"message-size": "1KiB"})},
			"cells replaces the message-size/connections axis lists"},
		{"cells plus per-size rate map", "latency",
			map[string]any{"rate": map[string]any{"1KiB": 1000}, "cells": cell(map[string]any{"message-size": "1KiB"})},
			"cells cannot combine with a per-size rate map"},
		{"rate key on an echo cell", "echo",
			map[string]any{"cells": cell(map[string]any{"message-size": "1KiB", "rate": 100})},
			`cells[0] does not support "rate" (valid: message-size, connections)`},
		{"payload key inside a cell", "latency",
			map[string]any{"cells": cell(map[string]any{"payload": []any{"random"}})},
			`cells[0] does not support "payload"`},
		{"empty cells", "echo",
			map[string]any{"cells": []any{}},
			"cells must not be empty"},
		{"cells not a list", "echo",
			map[string]any{"cells": map[string]any{"message-size": "1KiB"}},
			"cells must be a list"},
		{"cell not a map", "echo",
			map[string]any{"cells": []any{"1KiB"}},
			"cells[0]: must be an {axis: value} map"},
		{"negative cell connections", "idle",
			map[string]any{"cells": cell(map[string]any{"connections": -1})},
			"cells[0]: connections must be non-negative"},
		{"negative cell rate", "latency",
			map[string]any{"cells": cell(map[string]any{"rate": -5})},
			"cells[0]: rate must be non-negative"},
		{"negative workload reps", "echo",
			map[string]any{"reps": -1},
			"reps: must be non-negative"},
		{"negative workload duration", "echo",
			map[string]any{"duration": "-5s"},
			"duration: must be non-negative"},
	}
	for _, tc := range cases {
		err := mk(tc.wl, tc.axes)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want error containing %q", tc.name, err, tc.want)
		}
	}
	if err := mk("latency", map[string]any{
		"rate":  5000,
		"cells": cell(map[string]any{"message-size": "1KiB", "connections": 10}),
	}); err != nil {
		t.Errorf("cells with scalar rate fallback: unexpected error %v", err)
	}
}

// TestCellsConflict pins the CLI guard: --sizes/--conns cannot rebuild a grid
// for a workload that enumerates explicit cells, but filtering that workload
// away with --workload lifts the conflict
func TestCellsConflict(t *testing.T) {
	set := fixtureSet(t)
	p, err := set.Resolve("fx-cells")
	if err != nil {
		t.Fatal(err)
	}
	if err := cellsConflict(p, matrixOpts{}); err != nil {
		t.Errorf("no overrides: unexpected error %v", err)
	}
	if err := cellsConflict(p, matrixOpts{sizes: []int{1024}}); err == nil {
		t.Error("--sizes vs cells: want error, got nil")
	}
	if err := cellsConflict(p, matrixOpts{conns: []int{10}}); err == nil {
		t.Error("--conns vs cells: want error, got nil")
	}
	grid, err := set.Resolve("fx-all")
	if err != nil {
		t.Fatal(err)
	}
	if err := cellsConflict(grid, matrixOpts{sizes: []int{1024}, conns: []int{10}}); err != nil {
		t.Errorf("grid preset with overrides: unexpected error %v", err)
	}
}

func planFingerprints(plans []plan) []string {
	out := make([]string, 0, len(plans))
	for _, pl := range plans {
		c, p := pl.cell, pl.p
		out = append(out, fmt.Sprintf(
			"lib=%s wl=%s payload=%s size=%d conns=%d rate=%d comp=%v pace=%s | reps=%d dur=%s warm=%s prate=%d pconns=%d ptgt=%d pcomp=%v ppace=%s",
			c.Lib, c.Workload, c.Payload, c.Size, c.Conns, c.Rate, c.Compress, c.Pacing,
			pl.reps, p.Duration, p.Warmup, p.Rate, p.Conns, p.TargetConns, p.Compress, p.Pacing))
	}
	return out
}

func eqStrs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s: got %v want %v", what, got, want)
	}
}

// TestEmbeddedPresetsDeclareBaselines pins that every shipped preset records its
// per-group reference points, so a run never has to type the flags to start
func TestEmbeddedPresetsDeclareBaselines(t *testing.T) {
	set := embeddedSet(t)
	for _, name := range sortedNames(set) {
		p, err := set.Resolve(name)
		if err != nil {
			t.Fatalf("resolve %s: %v", name, err)
		}
		// Against the libraries the preset's own matrix produces, not against the group
		// catalog: a preset that runs two of the three groups needs two fields, and one
		// that reaches the streaming-API providers needs its field too
		libs := planLibs(buildMatrix(p, matrixOpts{}))
		opts := report.Options{BaseEpoll: p.BaseEpoll, BaseGPC: p.BaseGPC, BaseStream: p.BaseStream}
		if err := report.ValidateBaselines(libs, opts); err != nil {
			t.Errorf("%s must be runnable as declared: %v", name, err)
		}
	}
}

// TestRawYAMLStampsBaselines pins that the preset copy written into a results dir
// records the effective reference points, and that presetBaselines reads them back -
// the round trip `bench report <dir>` depends on
func TestRawYAMLStampsBaselines(t *testing.T) {
	set := embeddedSet(t)
	name := sortedNames(set)[0]
	spec, err := set.RawYAML(name, baselineOverrides(report.Options{
		BaseEpoll: "nbio", BaseGPC: "gws", BaseStream: "gorilla-stream",
	}))
	if err != nil {
		t.Fatalf("RawYAML: %v", err)
	}
	for _, want := range []string{"base_epoll: nbio", "base_gpc: gws", "base_stream: gorilla-stream"} {
		if !strings.Contains(spec, want) {
			t.Errorf("stamped spec must record %q, got:\n%s", want, spec)
		}
	}
	// A group this run resolved no baseline for is left out of the copy rather than
	// written as an empty field, which would read as a declared baseline of nothing.
	// pulse runs no streaming-API provider, so it declares no base_stream either
	partial, err := set.RawYAML("pulse", baselineOverrides(report.Options{BaseEpoll: "nbio", BaseGPC: "gws"}))
	if err != nil {
		t.Fatalf("RawYAML: %v", err)
	}
	if strings.Contains(partial, "base_stream:") {
		t.Errorf("an unresolved group must not be stamped, got:\n%s", partial)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "preset.yml")
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	epoll, gpc, stream := presetBaselines(path)
	if epoll != "nbio" || gpc != "gws" || stream != "gorilla-stream" {
		t.Errorf("presetBaselines = %q/%q/%q, want nbio/gws/gorilla-stream", epoll, gpc, stream)
	}

	// An archived run that predates the fields resolves nothing: the flags must supply
	// the reference point rather than a silent default being invented
	old := filepath.Join(dir, "old.yml")
	if err := os.WriteFile(old, []byte("legacy:\n  reps: 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if e, g, st := presetBaselines(old); e != "" || g != "" || st != "" {
		t.Errorf("pre-field preset resolved %q/%q/%q, want empty", e, g, st)
	}
	if e, g, st := presetBaselines(filepath.Join(dir, "missing.yml")); e != "" || g != "" || st != "" {
		t.Errorf("missing preset.yml resolved %q/%q/%q, want empty", e, g, st)
	}
}

// TestExternalPresetExampleRuns pins the repo's own external-preset example against the
// same load path a user takes: a shipped example that fails at load teaches the format
// wrongly, and this file is what people copy
func TestExternalPresetExampleRuns(t *testing.T) {
	set, err := loadPresets("maws-vs-gws.yml")
	if err != nil {
		t.Fatalf("load maws-vs-gws.yml: %v", err)
	}
	p, err := set.Resolve("maws-vs-gws")
	if err != nil {
		t.Fatalf("resolve maws-vs-gws: %v", err)
	}
	plans := buildMatrix(p, matrixOpts{})
	if len(plans) == 0 {
		t.Fatal("maws-vs-gws produced no cells")
	}
	libs := planLibs(plans)
	opts := report.Options{BaseEpoll: p.BaseEpoll, BaseGPC: p.BaseGPC, BaseStream: p.BaseStream}
	if err := report.ValidateBaselines(libs, opts); err != nil {
		t.Errorf("the example preset must be runnable as written: %v", err)
	}
}

// TestPresetRejectsMisroutedBaseline pins that a baseline naming the wrong group's
// library is caught at load, where the operator who wrote it sees it, rather than on a
// later run that happens to include that group
func TestPresetRejectsMisroutedBaseline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "p.yml")
	body := `presets:
  bad:
    base_epoll: gws
    base_gpc: maws-conn
    reps: 1
    duration: 1s
    warmup: 0s
    workloads:
      echo: { message-size: [ 1KiB ] }
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := loadPresets(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	_, err = set.Resolve("bad")
	if err == nil {
		t.Fatal("a base_epoll naming a goroutine-per-conn library must be rejected at load")
	}
	if !strings.Contains(err.Error(), "base_epoll") || !strings.Contains(err.Error(), "gws") {
		t.Errorf("error %q must name the field and the library", err)
	}
}
