package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/report"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/srv"
	"github.com/null-enjoyer/maws-bench/internal/sysguard"
	"github.com/null-enjoyer/maws-bench/internal/workload"
)

type runArchive struct {
	RunSettings map[string]string  `json:"run_settings,omitempty"`
	Schema      int                `json:"schema"`
	Preset      string             `json:"preset"`
	Source      string             `json:"preset_source"`
	Arguments   []string           `json:"arguments"`
	LoadClient  string             `json:"load_client"`
	Pin         pinArchive         `json:"pinning"`
	Baselines   runBaselines       `json:"baselines"`
	Plans       []planArchive      `json:"plans"`
	Diagnostics diagnosticsArchive `json:"diagnostics"`
}

type runBaselines struct {
	Epoll  string `json:"epoll,omitempty"`
	GPC    string `json:"gpc,omitempty"`
	Stream string `json:"stream,omitempty"`
}

type pinArchive struct {
	Requested   bool   `json:"requested"`
	Available   bool   `json:"available"`
	ServeCPUs   string `json:"serve_cpus,omitempty"`
	LoadCPUs    string `json:"load_cpus,omitempty"`
	Policy      string `json:"policy,omitempty"`
	AllowedCPUs string `json:"allowed_cpus,omitempty"`
	Unavailable string `json:"unavailable,omitempty"`
}

type planArchive struct {
	Cell        result.Cell     `json:"cell"`
	Repetitions int             `json:"repetitions"`
	Duration    string          `json:"duration"`
	Warmup      string          `json:"warmup"`
	TargetConns int             `json:"target_conns,omitempty"`
	Skip        string          `json:"skip,omitempty"`
	Payload     *payloadArchive `json:"payload,omitempty"`
}

type payloadArchive struct {
	Generator          string `json:"generator"`
	Kind               string `json:"kind,omitempty"`
	Seed               int64  `json:"seed,omitempty"`
	TemplateSize       int    `json:"template_size"`
	TemplateSHA256     string `json:"template_sha256"`
	DynamicPrefixBytes int    `json:"dynamic_prefix_bytes,omitempty"`
	DynamicPrefix      string `json:"dynamic_prefix,omitempty"`
}

func archiveRun(name, source string, args []string, loadClient string, pinRequested bool, plans []plan, opts report.Options) runArchive {
	if source == "" {
		source = "built-in"
	}
	placement := pinPlacement()
	available := placement.Unavailable == ""
	out := runArchive{Schema: 1, Preset: name, Source: source, Arguments: append([]string(nil), args...),
		LoadClient: loadClient, Pin: pinArchive{Requested: pinRequested, Available: available, ServeCPUs: placement.Serve, LoadCPUs: placement.Load, Policy: placement.Policy, AllowedCPUs: placement.Allowed, Unavailable: placement.Unavailable},
		Baselines: runBaselines{Epoll: opts.BaseEpoll, GPC: opts.BaseGPC, Stream: opts.BaseStream}}
	out.Plans = archivePlans(plans, func(kind payload.Kind, size int) string {
		return payload.Sum(payload.Gen(kind, size))
	})
	return out
}

func archivePlans(plans []plan, digest func(payload.Kind, int) string) []planArchive {
	digests := make(map[string]string)
	out := make([]planArchive, 0, len(plans))
	for _, pl := range plans {
		var archivedPayload *payloadArchive
		if pl.skip == "" {
			archivedPayload = archivePayload(pl.cell, digests, digest)
		}
		out = append(out, planArchive{Cell: pl.cell, Repetitions: pl.reps,
			Duration: pl.p.Duration.String(), Warmup: pl.p.Warmup.String(), TargetConns: pl.p.TargetConns,
			Skip: pl.skip, Payload: archivedPayload})
	}
	return out
}

func archivePayload(cell result.Cell, digests map[string]string, digest func(payload.Kind, int) string) *payloadArchive {
	if cell.Workload == "idle" {
		return nil
	}
	if cell.Workload == "churn" {
		const probe = "ping"
		return &payloadArchive{Generator: "literal", Kind: probe, TemplateSize: len(probe), TemplateSHA256: payload.Sum([]byte(probe))}
	}
	size := cell.Size
	prefixBytes, prefix := 0, ""
	switch cell.Workload {
	case "broadcast":
		if size < 8 {
			size = 8
		}
		prefixBytes, prefix = 8, "send_time_unix_nano_be"
	case "latency":
		if size < 16 {
			size = 16
		}
		prefixBytes, prefix = 16, "actual_and_intended_time_unix_nano_be"
	}
	kind := payload.Kind(cell.Payload)
	key := fmt.Sprintf("%s:%d", kind, size)
	templateDigest, ok := digests[key]
	if !ok {
		templateDigest = digest(kind, size)
		digests[key] = templateDigest
	}
	p := &payloadArchive{Generator: "wsbench-payload-v1", Kind: cell.Payload, Seed: payload.Seed(kind),
		TemplateSize: size, TemplateSHA256: templateDigest, DynamicPrefixBytes: prefixBytes, DynamicPrefix: prefix}
	return p
}

// cmdRun is the "bench run"/"bench all" orchestrator: it expands the preset's
// cell matrix, spawns serve+load children per cell x rep, and builds report.md
func cmdRun(args []string) (runErr error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	presetName := fs.String("preset", "smoke", "preset NAME to run (see `bench presets`)")
	presetsFile := fs.String("presets", "", "external presets.yml to load (overrides built-ins by name)")
	outBase := fs.String("out", "results", "results base directory")
	repsOverride := fs.Int("reps", 0, "override repetitions per cell (0 = preset default)")
	libF := fs.String("lib", "", "comma-separated provider allow-list to compare (e.g. maws-engine,gws,gorilla); empty = preset default / all")
	wlF := fs.String("workload", "", "comma-separated workload allow-list (e.g. echo); empty = preset default / all")
	durOverride := fs.Duration("duration", 0, "override per-cell measured window (0 = preset default)")
	connsF := fs.String("conns", "", "comma-separated connection counts applied across every workload with a connection axis (echo, broadcast, latency, idle, churn), e.g. 32,64,128 (empty = preset / size-adaptive default)")
	sizesF := fs.String("sizes", "", "comma-separated message sizes applied across every workload with a size axis (echo, broadcast, latency), e.g. 1KiB,64KiB,1MiB (empty = preset default)")
	payloadF := fs.String("payload", "", "comma-separated payloads, e.g. json,random (empty = preset default)")
	compressF := fs.String("compress", "", "raw/deflate for selected echo, broadcast and latency workloads (empty = preset default)")
	loadClF := fs.String("load-client", "gorilla", "load-generator client: gorilla (default, the neutral-comparison constant) or maws (dogfood maws's maws.Dialer - NOT a fair comparison baseline)")
	pinF := fs.Bool("pin", false, "pin serve/load to disjoint physical-core groups via taskset (latency cells only)")
	pacingF := fs.String("pacing", "", "latency arrival pattern: spread (default; staggered) or batch (synchronized burst); empty = preset/default")
	baseEpollF := fs.String("base-epoll", "", "report baseline for the event-loop group, overriding the preset's `base_epoll` (e.g. maws-engine)")
	baseGPCF := fs.String("base-gpc", "", "report baseline for the goroutine-per-conn group, overriding the preset's `base_gpc` (e.g. maws-conn)")
	baseStreamF := fs.String("base-stream", "", "report baseline for the streaming-API group, overriding the preset's `base_stream` (e.g. maws-stream)")
	valuesF := fs.String("values", "relative", "report cell notation: relative (multiples of each group's baseline) or absolute")
	diagnosticsF := fs.Bool("diagnostics", true, "collect capped lifecycle and external host/process diagnostics (disable for overhead calibration)")
	var methodFlags methodSpec
	methodFlags.engineFlags(fs)
	methodFlags.serverFlags(fs)
	methodFlags.broadcastFlag(fs)
	methodFlags.broadcastProbeFlag(fs)
	methodFlags.echoFlag(fs)
	methodFlags.churnFlag(fs)
	fs.Usage = func() { runUsage(fs) }
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if !workload.ValidPacing(*pacingF) {
		return fmt.Errorf("--pacing %q invalid (want spread or batch)", *pacingF)
	}
	absolute, err := parseValuesMode(*valuesF)
	if err != nil {
		return err
	}
	loadClientFlag = *loadClF
	pinCPU = *pinF
	raiseFDLimit()

	set, err := loadPresets(*presetsFile)
	if err != nil {
		return err
	}
	preset, err := set.Resolve(*presetName)
	if err != nil {
		return err
	}

	method, err := resolveMethod(methodFlags, preset.Method)
	if err != nil {
		return err
	}
	if err := validateLoadClient(*loadClF); err != nil {
		return err
	}
	conns, err := parseInts(*connsF)
	if err != nil {
		return fmt.Errorf("--conns: %w", err)
	}
	sizes, err := parseSizes(*sizesF)
	if err != nil {
		return fmt.Errorf("--sizes: %w", err)
	}
	variants := splitCSV(*compressF)
	for _, v := range variants {
		if v != "raw" && v != "deflate" {
			return fmt.Errorf("--compress %q invalid (want raw and/or deflate)", v)
		}
	}
	mopts := matrixOpts{
		libs:     splitCSV(*libF),
		wls:      splitCSV(*wlF),
		sizes:    sizes,
		conns:    conns,
		payloads: splitCSV(*payloadF),
		compress: variants,
		pacing:   *pacingF,
	}

	if err := cellsConflict(preset, mopts); err != nil {
		return err
	}
	effDur := time.Duration(preset.Duration)
	if *durOverride > 0 {
		effDur = *durOverride
		preset.Duration = Duration(*durOverride)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}

	plans := buildMatrix(preset, mopts)
	if slices.ContainsFunc(planLibs(plans), result.EngineProvider) {
		if err := method.resolveSpinBudget(); err != nil {
			return err
		}
	}
	if len(plans) == 0 {
		return fmt.Errorf("no cells for preset %q with the given filters", *presetName)
	}
	// The report is anchored on an explicit per-group baseline: resolve it (flag over
	// preset) and check it against the libraries this matrix will actually produce, so a
	// missing or misrouted reference point fails now rather than after hours of cells
	repOpts := report.Options{
		BaseEpoll:  firstNonEmpty(*baseEpollF, preset.BaseEpoll),
		BaseGPC:    firstNonEmpty(*baseGPCF, preset.BaseGPC),
		BaseStream: firstNonEmpty(*baseStreamF, preset.BaseStream),
		Absolute:   absolute,
		Colors:     set.Colors(),
	}
	if err := report.ValidateBaselines(planLibs(plans), repOpts); err != nil {
		return err
	}
	// CLI overrides beat both the run-level values and any per-workload override
	// already resolved into the plans (idle keeps its fixed memory-settle hold)
	for i := range plans {
		if err := method.apply(&plans[i].cell, loadClientFlag); err != nil {
			return err
		}
		if *repsOverride > 0 {
			plans[i].reps = *repsOverride
		}
		if *durOverride > 0 && plans[i].cell.Workload != "idle" {
			plans[i].p.Duration = *durOverride
		}
		plans[i].cell.Pinned = pinnedFor(plans[i].cell)
		if plans[i].cell.Workload == "churn" {
			plans[i].p.ChurnTiming = method.churn
			plans[i].cell.ChurnMethod = workload.ChurnMethod(plans[i].p, loadClientFlag)
		}
		if plans[i].cell.Workload == "idle" {
			plans[i].cell.IdleTCPKeepAlive = result.IdleTCPKeepAliveDisabled
		}
		if plans[i].cell.Workload == "latency" {
			plans[i].cell.LatencyMethod = workload.LatencyMethod(plans[i].p, loadClientFlag, plans[i].cell.Pinned)
		}
		if plans[i].cell.Compress {
			profile, err := srv.CompressionProfileFor(plans[i].cell.Lib, loadClientFlag)
			if err != nil {
				return err
			}
			plans[i].cell.Compression = profile
		}
	}

	env, err := report.CollectEnv(time.Now().UTC().Format(time.RFC3339), self)
	if err != nil {
		return fmt.Errorf("collect executable provenance: %w", err)
	}
	env.Preset = *presetName
	run := archiveRun(*presetName, set.source, args, loadClientFlag, pinCPU, plans, repOpts)
	run.Diagnostics = archiveDiagnostics(*diagnosticsF)
	overrides := baselineOverrides(repOpts)
	for k, v := range method.settings() {
		env.RunSettings[k] = v
		overrides[k] = v
	}
	// An observed output, not a preset key: env.json and run.json only
	if method.engine.SpinBudget != "" {
		env.RunSettings["engine-spin-budget"] = method.engine.SpinBudget
	}
	run.RunSettings = env.RunSettings
	specYAML, err := set.RawYAML(*presetName, overrides)
	if err != nil {
		return fmt.Errorf("resolve archived preset: %w", err)
	}

	dir, err := createRunDir(*outBase, time.Now(), *presetName)
	if err != nil {
		return err
	}
	if err := writeJSONFile(filepath.Join(dir, "env.json"), env); err != nil {
		return fmt.Errorf("write required provenance: %w", err)
	}
	if err := writeJSONFile(filepath.Join(dir, "run.json"), run); err != nil {
		return fmt.Errorf("write required run configuration: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "preset.yml"), []byte(specYAML), 0o644); err != nil {
		return fmt.Errorf("write required preset: %w", err)
	}
	diagnostics := openRunDiagnostics(filepath.Join(dir, "diagnostics.jsonl"), *diagnosticsF)
	health := newRunHealth(plans)
	defer func() {
		diagnostics.close()
		if runErr != nil {
			health.ArtifactErrors = append(health.ArtifactErrors, runErr.Error())
		}
		health.finish(diagnostics)
		healthPath := filepath.Join(dir, "health.json")
		if err := writeJSONFile(healthPath, health); err != nil {
			health.ArtifactErrors = append(health.ArtifactErrors, "write health.json: "+err.Error())
			health.finish(diagnostics)
			runErr = errors.Join(runErr, fmt.Errorf("write health: %w", err))
		}
		health.print(os.Stderr)
		fmt.Fprintf(os.Stderr, "health: %s\n", healthPath)
		fmt.Println(dir)
		if health.failed() && runErr == nil {
			runErr = fmt.Errorf("run health is %s (fail=%d recorded=%d/%d runtime_issues=%d diagnostics=%s)",
				health.Status, health.Totals.Fail, health.Totals.Recorded, health.Totals.Planned, len(health.RuntimeIssues), health.Diagnostics.Status)
		}
	}()
	if state, _ := diagnostics.state(); state.Status == "error" {
		return fmt.Errorf("initialize diagnostics: %s", state.Error)
	}

	rawPath := filepath.Join(dir, "raw.jsonl")
	raw, err := os.Create(rawPath)
	if err != nil {
		return err
	}
	defer func() { _ = raw.Close() }()
	enc := json.NewEncoder(raw)
	// writeRow persists one result row to raw.jsonl. A write failure here (disk
	// full, quota) must abort the run loudly: report.Build over a truncated
	// raw.jsonl would otherwise emit a silently-incomplete report with exit 0
	writeRow := func(r result.Result) error {
		if err := enc.Encode(r); err != nil {
			return fmt.Errorf("write %s: %w", rawPath, err)
		}
		health.record(r)
		return nil
	}

	total := 0
	for _, pl := range plans {
		total += pl.reps
	}
	done := 0
	start := time.Now()
	srcNote := "built-in"
	if set.source != "" {
		srcNote = set.source
	}
	fmt.Fprintf(os.Stderr, "maws-bench: preset=%s (%s) cells=%d total=%d -> %s\n",
		*presetName, srcNote, len(plans), total, dir)
	effReps := preset.Reps
	if *repsOverride > 0 {
		effReps = *repsOverride
	}
	printRunConfig(os.Stderr, plans, effReps, effDur, time.Duration(preset.Warmup))
	if active := maxChurnActive(plans); active > 0 {
		flows := sysguard.EstChurnFlowsPerRep(active)
		if warn := sysguard.ConntrackPressureWarning(flows); warn != "" {
			fmt.Fprintln(os.Stderr, warn)
		}
	}

	for _, pl := range plans {
		// A plan with an explicit skip reason never runs: emit it as N/A per rep
		// so the gap is disclosed rather than silently missing
		if pl.skip != "" {
			for rep := 0; rep < pl.reps; rep++ {
				done++
				r := skipResult(pl.cell, rep, pl.skip)
				r.StartedAtNs = time.Now().UnixNano()
				if err := writeRow(r); err != nil {
					_ = raw.Close()
					return err
				}
				fmt.Fprintf(os.Stderr, "%s [%d/%d] SKIP %s (%s)\n", tsPrefix(), done, total, cellLabel(pl.cell), pl.skip)
			}
			continue
		}
		a, err := srv.Get(pl.cell.Lib)
		if err != nil {
			return err
		}
		ok, reason := applicable(a, pl.cell)
		for rep := 0; rep < pl.reps; rep++ {
			done++
			label := cellLabel(pl.cell)
			if !ok {
				r := skipResult(pl.cell, rep, reason)
				r.StartedAtNs = time.Now().UnixNano()
				if err := writeRow(r); err != nil {
					_ = raw.Close()
					return err
				}
				fmt.Fprintf(os.Stderr, "%s [%d/%d] SKIP %s (%s)\n", tsPrefix(), done, total, label, reason)
				continue
			}
			repStart := time.Now()
			res, cellErr := runCell(self, pl.cell, pl.p, rep, diagnostics)
			if cellErr != nil {
				res.Status = result.Fail
				if res.Reason == "" {
					res.Reason = cellErr.Error()
				}
			}
			res.Cell = pl.cell
			res.Rep = rep
			res.StartedAtNs = repStart.UnixNano()
			if err := writeRow(res); err != nil {
				_ = raw.Close()
				return err
			}
			fmt.Fprintf(os.Stderr, "%s [%d/%d] %-5s %s  %s\n", tsPrefix(), done, total, res.Status, label, headline(res))
		}
	}
	if err := raw.Close(); err != nil {
		return fmt.Errorf("close %s: %w", rawPath, err)
	}
	fmt.Fprintf(os.Stderr, "done in %s; building report...\n", time.Since(start).Round(time.Second))

	if err := report.Build(dir, repOpts); err != nil {
		return fmt.Errorf("report: %w", err)
	}
	fmt.Fprintf(os.Stderr, "report: %s\n", filepath.Join(dir, "report.md"))
	return nil
}

func createRunDir(base string, at time.Time, preset string) (string, error) {
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", fmt.Errorf("create results directory: %w", err)
	}
	pattern := at.UTC().Format("20060102") + "-*-" + presetDirName(preset) + "-" + at.UTC().Format("150405Z")
	dir, err := os.MkdirTemp(base, pattern)
	if err != nil {
		return "", fmt.Errorf("create run directory: %w", err)
	}
	return dir, nil
}

func presetDirName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if b.Len() >= 64 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if slug := strings.Trim(b.String(), "-_"); slug != "" {
		return slug
	}
	return "preset"
}

// tsPrefix returns the ISO-8601 UTC timestamp prefixed to every progress line
func tsPrefix() string { return time.Now().UTC().Format(time.RFC3339) }

// maxChurnActive returns the longest warmup+duration among runnable churn plans
// (0 = none); churn plans carry Warmup=0, so the preset warmup would overcount
func maxChurnActive(plans []plan) time.Duration {
	var active time.Duration
	for _, pl := range plans {
		if pl.skip != "" || pl.cell.Workload != "churn" {
			continue
		}
		if a := pl.p.Warmup + pl.p.Duration; a > active {
			active = a
		}
	}
	return active
}

// Per-run wall-clock overhead constants behind the preflight estimate,
// calibrated against observed full-preset runs: process spawn+teardown per
// serve/load pair, and the loopback dial rate for pre-opened connections
const (
	estSpawnPerRun     = 2 * time.Second
	estDialConnsPerSec = 10000
)

// estimateRun sums the expected wall-clock of every runnable rep: measured
// window + warmup + spawn overhead + connection setup. Skip plans and
// capability-forfeit cells cost nothing.
func estimateRun(plans []plan) time.Duration {
	var total time.Duration
	for _, pl := range plans {
		if pl.skip != "" {
			continue
		}
		if a, err := srv.Get(pl.cell.Lib); err == nil {
			if ok, _ := applicable(a, pl.cell); !ok {
				continue
			}
		}
		perRun := pl.p.Warmup + pl.p.Duration + estSpawnPerRun +
			time.Duration(pl.cell.Conns)*time.Second/estDialConnsPerSec
		total += time.Duration(pl.reps) * perRun
	}
	return total
}

// etaLabel rounds an estimate for display: seconds under two minutes, whole
// minutes above (without the trailing zero seconds unit)
func etaLabel(d time.Duration) string {
	if d < 2*time.Minute {
		return d.Round(time.Second).String()
	}
	return strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
}

// providerDisplayOrder fixes the left-to-right ordering of providers in run
// output; providers not listed here are appended alphabetically
var providerDisplayOrder = []string{
	"maws-conn", "maws-conn-klauspost", "maws-engine", "maws-engine-klauspost", "gorilla", "coder", "gws", "nbio", "gobwas",
	"maws-stream", "maws-stream-klauspost", "gorilla-stream", "coder-stream",
}

// runWorkloadOrder fixes workload iteration and display ordering
var runWorkloadOrder = []string{"echo", "broadcast", "latency", "idle", "churn"}

// printRunConfig writes a human-readable run summary to w; reps and effDur are
// the run-level values, per-workload overrides are annotated on their lines
func printRunConfig(w io.Writer, plans []plan, reps int, effDur, warmup time.Duration) {
	libSeen := map[string]bool{}
	wlSeen := map[string]bool{}
	wlDur := map[string]time.Duration{}
	wlReps := map[string]int{}
	echoRawSizes, echoRawPayload := map[int]bool{}, map[string]bool{}
	cmpSizes, cmpPayload := map[int]bool{}, map[string]bool{}
	rawPresent, deflatePresent := false, false
	idleConns, churnConc := 0, 0
	bcastPoints := map[string]bool{}
	latRates := map[int]int{}
	latPacing := map[string]bool{}
	skipCount := 0

	for _, pl := range plans {
		c := pl.cell
		libSeen[c.Lib] = true
		wlSeen[c.Workload] = true
		wlDur[c.Workload] = pl.p.Duration
		wlReps[c.Workload] = pl.reps
		switch c.Workload {
		case "echo":
			if c.Compress {
				deflatePresent = true
				cmpSizes[c.Size] = true
				cmpPayload[c.Payload] = true
			} else {
				rawPresent = true
				echoRawSizes[c.Size] = true
				echoRawPayload[c.Payload] = true
			}
		case "idle":
			idleConns = c.Conns
		case "broadcast":
			bcastPoints[fmt.Sprintf("%s/%d subs@%d publishes/s", sizeLabel(c.Size), c.Conns, c.Rate)] = true
		case "latency":
			latRates[c.Size] = c.Rate
			latPacing[c.Pacing] = true
		case "churn":
			churnConc = c.Conns
		}
		if a, err := srv.Get(c.Lib); err == nil {
			if ok, _ := applicable(a, c); !ok {
				skipCount++
			}
		}
	}

	// note annotates a workload line when its plans override the run-level
	// timing; base is the workload's implicit duration (2s idle hold, else effDur)
	note := func(wl string, base time.Duration) string {
		var parts []string
		if d := wlDur[wl]; d != base {
			parts = append(parts, "dur="+d.String())
		}
		if r := wlReps[wl]; r != reps {
			parts = append(parts, fmt.Sprintf("reps=%d", r))
		}
		if len(parts) == 0 {
			return ""
		}
		return "  (" + strings.Join(parts, " ") + ")"
	}

	_, _ = fmt.Fprintln(w, "configuration:")
	_, _ = fmt.Fprintf(w, "  reps: %d · duration: %s · warmup: %s\n", reps, effDur, warmup)
	if loadClientFlag != "gorilla" {
		_, _ = fmt.Fprintf(w, "  load-client: %s  (DOGFOOD - not the neutral-comparison baseline)\n", loadClientFlag)
	}
	_, _ = fmt.Fprintf(w, "  providers: %s\n", providersLabel(libSeen))
	_, _ = fmt.Fprintf(w, "  workloads: %s\n", strings.Join(orderedPresent(wlSeen, runWorkloadOrder), ", "))
	printPinConfig(w)

	if wlSeen["echo"] {
		sizes, pl := echoRawSizes, echoRawPayload
		if !rawPresent {
			sizes, pl = cmpSizes, cmpPayload
		}
		var variants []string
		if rawPresent {
			variants = append(variants, "raw")
		}
		if deflatePresent {
			variants = append(variants, "deflate")
		}
		_, _ = fmt.Fprintf(w, "  echo:        sizes=%s payloads=%s compress=[%s]%s\n",
			intSetLabel(sizes, sizeLabel), strSetLabel(pl), strings.Join(variants, "|"), note("echo", effDur))
	}
	if deflatePresent {
		_, _ = fmt.Fprintf(w, "  compression: sizes=%s payloads=%s\n",
			intSetLabel(cmpSizes, sizeLabel), strSetLabel(cmpPayload))
	}
	if wlSeen["idle"] {
		_, _ = fmt.Fprintf(w, "  idle:        conns=%d%s\n", idleConns, note("idle", 2*time.Second))
	}
	if wlSeen["broadcast"] {
		_, _ = fmt.Fprintf(w, "  broadcast:   %s%s\n", strSetLabel(bcastPoints), note("broadcast", effDur))
	}
	if wlSeen["latency"] {
		_, _ = fmt.Fprintf(w, "  latency:     %s  pacing=%s%s\n", latencyLabel(latRates), strSetLabel(latPacing), note("latency", effDur))
	}
	if wlSeen["churn"] {
		_, _ = fmt.Fprintf(w, "  churn:       concurrency=%d%s\n", churnConc, note("churn", effDur))
	}
	if skipCount > 0 {
		_, _ = fmt.Fprintf(w, "  (%d cells will skip by capability - shown as SKIP below)\n", skipCount)
	}
	total, uniform := 0, true
	for _, pl := range plans {
		total += pl.reps
		uniform = uniform && pl.reps == reps
	}
	eta := etaLabel(estimateRun(plans))
	if uniform {
		_, _ = fmt.Fprintf(w, "plan: %d cells × %d reps = %d runs (~%s measured each, est. wall-clock ~%s)\n",
			len(plans), reps, total, effDur, eta)
	} else {
		_, _ = fmt.Fprintf(w, "plan: %d cells, %d runs (per-workload reps), est. wall-clock ~%s\n", len(plans), total, eta)
	}
}

// providersLabel renders the provider set, collapsing to "all N (...)" when
// every known provider is present
func providersLabel(seen map[string]bool) string {
	libs := orderedPresent(seen, providerDisplayOrder)
	if len(libs) == len(providerDisplayOrder) {
		return fmt.Sprintf("all %d (%s)", len(libs), strings.Join(libs, ", "))
	}
	return strings.Join(libs, ", ")
}

// orderedPresent returns the keys of seen that are true: first those listed in
// order (in that order), then any remaining keys sorted alphabetically
func orderedPresent(seen map[string]bool, order []string) []string {
	var out []string
	ranked := map[string]bool{}
	for _, k := range order {
		if seen[k] {
			out = append(out, k)
			ranked[k] = true
		}
	}
	var extra []string
	for k := range seen {
		if !ranked[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	return append(out, extra...)
}

// intSetLabel renders an int set as a sorted, bracketed list via f
func intSetLabel(set map[int]bool, f func(int) string) string {
	xs := make([]int, 0, len(set))
	for v := range set {
		xs = append(xs, v)
	}
	sort.Ints(xs)
	parts := make([]string, len(xs))
	for i, v := range xs {
		parts[i] = f(v)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// strSetLabel renders a set of strings as a sorted, bracketed list
func strSetLabel(set map[string]bool) string {
	xs := make([]string, 0, len(set))
	for v := range set {
		xs = append(xs, v)
	}
	sort.Strings(xs)
	return "[" + strings.Join(xs, ", ") + "]"
}

// latencyLabel renders the latency workload's size@rate pairs, sorted by size
func latencyLabel(rates map[int]int) string {
	sizes := make([]int, 0, len(rates))
	for sz := range rates {
		sizes = append(sizes, sz)
	}
	sort.Ints(sizes)
	parts := make([]string, len(sizes))
	for i, sz := range sizes {
		parts[i] = fmt.Sprintf("%s@%d/s", sizeLabel(sz), rates[sz])
	}
	return strings.Join(parts, ", ")
}

// runUsage prints the "bench run" flag reference and usage examples
func runUsage(fs *flag.FlagSet) {
	fmt.Fprint(os.Stderr, `bench run - enumerate a benchmark matrix and build report.md

usage:
  bench run [flags]

flags:
`)
	fs.PrintDefaults()
	fmt.Fprintf(os.Stderr, "\nproviders (--lib):      %s\nworkloads (--workload): %s\n",
		strings.Join(srv.Keys(), " "), strings.Join(workload.Keys(), " "))
	fmt.Fprint(os.Stderr, runExamples)
	fmt.Fprint(os.Stderr, `
run "bench presets" to list available presets; results land in
<out>/<date>-<unique-id>-<preset>-<UTC-time>/report.md (+ raw data and metadata).
`)
}

// runExamples is the example block "bench run -h" prints, kept as one string so a test
// can drive the same command lines through the startup gate a reader would hit. A printed
// example that fails at startup is worse than none: it is the first thing tried.
const runExamples = `
examples:
  # maws vs gws, echo, sweep 32/64/128 conns, json 64KiB, raw + deflate.
  # --lib filters the preset's declared goroutine-per-conn baseline out of the
  # run, so that group needs a new reference point.
  bench run --workload echo --lib maws-engine,gws --conns 32,64,128 \
            --sizes 64KiB --payload json --compress raw,deflate --base-gpc gws

  # one preset, echo only, every provider (the preset declares its own baselines)
  bench run --preset smoke --workload echo

  # a preset defined in an external catalog
  bench run --presets ./my-presets.yml --preset my-soak
`

// cmdReport rebuilds report.md (and summary artifacts) from an existing results dir.
// The per-group baselines come from the run's own preset.yml copy unless a flag
// overrides them; an archived run whose preset predates those fields needs the flags.
// The chart palette is re-read from the preset catalog each render (not persisted), so
// editing colors: recolors an old run.
func cmdReport(args []string) error {
	const usage = "usage: bench report [--base-epoll LIB] [--base-gpc LIB] [--base-stream LIB] [--values relative|absolute] [--presets FILE] <results-dir>"
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	baseEpollF := fs.String("base-epoll", "", "report baseline for the event-loop group, overriding the run's recorded `base_epoll`")
	baseGPCF := fs.String("base-gpc", "", "report baseline for the goroutine-per-conn group, overriding the run's recorded `base_gpc`")
	baseStreamF := fs.String("base-stream", "", "report baseline for the streaming-API group, overriding the run's recorded `base_stream`")
	valuesF := fs.String("values", "relative", "report cell notation: relative (multiples of each group's baseline) or absolute")
	presetsFile := fs.String("presets", "", "external presets.yml supplying the chart palette (`colors:`); empty = ./presets.yml or the built-in")
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, usage+"\n\nflags:\n")
		fs.PrintDefaults()
	}
	// Re-parse past each positional so a flag may appear on either side of the
	// results dir (flag stops at the first non-flag argument)
	dir := ""
	for {
		if err := fs.Parse(args); err != nil {
			if err == flag.ErrHelp {
				return nil
			}
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		dir = fs.Arg(0)
		args = fs.Args()[1:]
	}
	if dir == "" {
		return fmt.Errorf("%s", usage)
	}
	absolute, err := parseValuesMode(*valuesF)
	if err != nil {
		return err
	}
	set, err := loadPresets(*presetsFile)
	if err != nil {
		return err
	}
	epoll, gpc, stream := presetBaselines(filepath.Join(dir, "preset.yml"))
	return report.Build(dir, report.Options{
		BaseEpoll:  firstNonEmpty(*baseEpollF, epoll),
		BaseGPC:    firstNonEmpty(*baseGPCF, gpc),
		BaseStream: firstNonEmpty(*baseStreamF, stream),
		Absolute:   absolute,
		Colors:     set.Colors(),
	})
}

// parseValuesMode maps the --values flag to the model's absolute switch; an unknown mode
// is an error rather than a silent fall back to the default notation
func parseValuesMode(mode string) (bool, error) {
	switch mode {
	case "relative":
		return false, nil
	case "absolute":
		return true, nil
	}
	return false, fmt.Errorf("--values %q invalid (want relative or absolute)", mode)
}

// baselineOverrides is what the results dir's preset.yml copy records: the reference
// point each group resolved to. A group this run set none for is left out rather than
// written as an empty field, which would read as a declared baseline of nothing.
func baselineOverrides(o report.Options) map[string]any {
	out := map[string]any{}
	for key, lib := range map[string]string{
		"base_epoll":  o.BaseEpoll,
		"base_gpc":    o.BaseGPC,
		"base_stream": o.BaseStream,
	} {
		if lib != "" {
			out[key] = lib
		}
	}
	return out
}

// firstNonEmpty is the baseline precedence rule in one place: the flag, then whatever
// the preset recorded, then nothing (which a present group fails validation on)
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// planLibs lists the libraries a matrix will touch, once each, in plan order - the set
// the startup baseline check runs against, since a baseline naming a library no cell
// will produce leaves its group without a reference point
func planLibs(plans []plan) []string {
	seen := make(map[string]bool, len(plans))
	out := make([]string, 0, len(plans))
	for _, pl := range plans {
		if seen[pl.cell.Lib] {
			continue
		}
		seen[pl.cell.Lib] = true
		out = append(out, pl.cell.Lib)
	}
	return out
}

// cmdRegress compares a summary against a baseline and exits 3 if any metric
// regressed beyond the 5% threshold
func cmdRegress(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: bench regress <baseline.json> <summary.json>")
	}
	regressed, msg, err := report.Regress(args[0], args[1], 5.0)
	if err != nil {
		return err
	}
	fmt.Println(msg)
	if regressed {
		os.Exit(3)
	}
	return nil
}

// skipResult builds a Result marking a cell skipped with the given reason
func skipResult(c result.Cell, rep int, reason string) result.Result {
	return result.Result{Cell: c, Rep: rep, Status: result.Skip, Reason: reason}
}

// cellLabel formats a compact human identifier for a cell, e.g
// "gws/echo/64KiB/json/deflate x128"
func cellLabel(c result.Cell) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s/%s", c.Lib, c.Workload)
	if c.Size > 0 {
		fmt.Fprintf(&b, "/%s", sizeLabel(c.Size))
	}
	if c.Payload != "" && c.Payload != "random" {
		fmt.Fprintf(&b, "/%s", c.Payload)
	}
	if c.Compress {
		b.WriteString("/deflate")
	}
	if c.Conns > 0 {
		fmt.Fprintf(&b, " x%d", c.Conns)
	}
	return b.String()
}

// headline returns the per-run one-line metric summary for the cell's workload
func headline(r result.Result) string {
	switch r.Workload {
	case "idle":
		return fmt.Sprintf("%d conns, %.0f B/conn, %.2f gor/conn", r.IdleConns, r.BytesPerConn, r.GoroutinesPerConn)
	case "broadcast":
		return fmt.Sprintf("%.0f deliv/s, p99=%s, %.2f allocs/op", r.MsgsPerSec, dur(r.P99), r.AllocsPerOp)
	case "latency":
		return fmt.Sprintf("p50=%s p99=%s p999=%s", dur(r.P50), dur(r.P99), dur(r.P999))
	case "churn":
		return fmt.Sprintf("%.0f cycles/s, cycle p99=%s, %.0f allocs/op", r.MsgsPerSec, dur(r.P99), r.AllocsPerOp)
	default:
		return fmt.Sprintf("%.0f MB/s, %.2f allocs/op", r.MBPerSec, r.AllocsPerOp)
	}
}

// dur formats a nanosecond duration rounded to the nearest microsecond
func dur(ns int64) string { return time.Duration(ns).Round(time.Microsecond).String() }

func shortRevision(revision string) string {
	if len(revision) > 12 {
		return revision[:12]
	}
	return revision
}

// writeJSONFile writes v as indented JSON to path
func writeJSONFile(path string, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}
