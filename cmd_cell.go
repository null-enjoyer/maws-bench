package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/cpuset"
	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/srv"
	"github.com/null-enjoyer/maws-bench/internal/sysguard"
	"github.com/null-enjoyer/maws-bench/internal/workload"
)

// loadClientFlag selects the load-generator client library: "gorilla" (the
// neutral-comparison constant) or "maws" (dogfood); forwarded to each load child
var loadClientFlag = "gorilla"

// runCell executes one cell end to end: it spawns the serve child, then the load
// child against its printed addresses, and decodes the load's JSON result
func runCell(self string, c result.Cell, p workload.Params, rep int, diagnostics *runDiagnostics) (res result.Result, runErr error) {
	c.Pinned = pinnedFor(c)
	if c.Workload == "churn" {
		c.ChurnMethod = workload.ChurnMethod(p, loadClientFlag)
	}
	if c.Workload == "idle" {
		c.IdleTCPKeepAlive = result.IdleTCPKeepAliveDisabled
	}
	if c.Workload == "latency" {
		c.LatencyMethod = workload.LatencyMethod(p, loadClientFlag, c.Pinned)
	}
	if c.Compress {
		var err error
		c.Compression, err = srv.CompressionProfileFor(c.Lib, loadClientFlag)
		if err != nil {
			return result.Result{}, err
		}
	} else {
		c.Compression = nil
	}
	observations := diagnostics.begin(c, rep)
	defer func() { observations.finish(res, runErr) }()
	// Every churn rep (including rep 0, which may follow an idle x250k teardown)
	// waits for the previous cell/rep's conntrack entries to expire first
	if c.Workload == "churn" {
		sysguard.DrainConntrack(os.Stderr)
	}
	// Pinning is scoped to latency cells: it stops single-box client_bound
	// rejections without capping the throughput cells that need every core
	pin := pinnedFor(c)
	observations.setPhase("startup", time.Now().UTC())

	serveArgs := []string{"serve", "--lib", c.Lib, "--workload", c.Workload,
		"--max-msg", itoa64(maxMsgFor(c.Size))}
	serveArgs = append(serveArgs, engineArgs(c.Engine)...)
	if c.ServerTCPKeepAlive != "" {
		serveArgs = append(serveArgs, "--server-keepalive", c.ServerTCPKeepAlive)
	}
	if c.BroadcastMethod != "" {
		serveArgs = append(serveArgs, "--broadcast-method", c.BroadcastMethod)
	}
	if c.BroadcastFanout != "" {
		serveArgs = append(serveArgs, "--broadcast-fanout", c.BroadcastFanout)
	}
	if c.Compress {
		serveArgs = append(serveArgs, "--compress")
	}
	scmd := childCommand(pin, c.Placement, "serve", self, serveArgs)
	serveStderr := &childStderr{}
	scmd.Stderr = serveStderr
	sout, err := scmd.StdoutPipe()
	if err != nil {
		observations.event("process_start_error", "serve", err.Error())
		return result.Result{}, err
	}
	if err := scmd.Start(); err != nil {
		observations.event("process_start_error", "serve", err.Error())
		return result.Result{}, err
	}
	observations.track("serve", scmd.Process.Pid)
	serveDone := make(chan error, 1)
	go func() { serveDone <- scmd.Wait() }()
	defer func() {
		observations.setPhase("server_shutdown", time.Now().UTC())
		observations.snapshot("before_server_shutdown", true)
		exit := stopServe(scmd, serveDone, 3*time.Second)
		exit.Stderr = serveStderr.text()
		observations.exited("serve", exit)
		if !exit.Expected || exit.Forced || exit.Error != "" {
			reason := fmt.Sprintf("serve %s/%s exited unexpectedly (code=%d expected=%t forced=%t): %s", c.Lib, c.Workload, exit.ExitCode, exit.Expected, exit.Forced, exit.Error)
			if stderr := strings.TrimSpace(exit.Stderr); stderr != "" {
				reason = appendReason(reason, boundedText(stderr, 2048))
			}
			if runErr != nil {
				res.Reason = appendReason(res.Reason, runErr.Error())
			}
			res.Status = result.Fail
			res.Reason = appendReason(res.Reason, reason)
			runErr = errors.Join(runErr, errors.New(reason))
		}
	}()

	wsAddr, ctrlAddr, err := readAddrs(sout, 15*time.Second)
	if err != nil {
		observations.event("startup_error", "serve", err.Error())
		return result.Result{}, fmt.Errorf("serve %s/%s startup: %w", c.Lib, c.Workload, err)
	}
	// Drain the rest of serve's stdout so a full pipe never stalls the server
	go func() { _, _ = io.Copy(io.Discard, sout) }()
	observations.event("server_ready", "serve", nil)
	var baseline *control.Resources
	cleanup := diagnostics != nil && c.Workload == "churn" && p.Duration >= cleanupMinDuration
	if cleanup {
		observed, baselineErr := observeBaseline(ctrlAddr)
		err = baselineErr
		if err != nil {
			diagnostics.issue(c, "cleanup_baseline", err.Error())
			observations.event("cleanup_baseline_error", "serve", err.Error())
		} else {
			baseline = &observed
			observations.event("cleanup_baseline", "serve", baseline)
		}
	}

	loadArgs := []string{"load",
		"--ws", "ws://" + wsAddr + "/", "--ctrl", ctrlAddr,
		"--lib", c.Lib, "--workload", c.Workload, "--payload", c.Payload,
		"--size", itoa(c.Size), "--conns", itoa(c.Conns), "--rate", itoa(c.Rate),
		"--duration", p.Duration.String(), "--warmup", p.Warmup.String(),
		"--target-conns", itoa(p.TargetConns), "--rep", itoa(rep),
		"--load-client", loadClientFlag}
	if c.ChurnMethod != nil {
		loadArgs = append(loadArgs, "--churn-timing", c.ChurnMethod.Timing)
	}
	if c.EchoClient != "" {
		loadArgs = append(loadArgs, "--echo-client", c.EchoClient)
	}
	if c.BroadcastProbes > 0 {
		loadArgs = append(loadArgs, "--broadcast-probes", itoa(c.BroadcastProbes))
	}
	if c.Compress {
		loadArgs = append(loadArgs, "--compress")
	}
	// Pacing (latency cells only) drives sender scheduling on the load side; the
	// serve process does not need it
	if c.Pacing != "" {
		loadArgs = append(loadArgs, "--pacing", c.Pacing)
	}
	lcmd := childCommand(pin, c.Placement, "load", self, loadArgs)
	loadStderr := &childStderr{}
	lcmd.Stderr = loadStderr
	phasePipe, err := attachLoadPhases(lcmd, observations)
	if err != nil {
		diagnostics.issue(c, "load_startup", "phase pipe: "+err.Error())
		observations.event("phase_error", "load", err.Error())
	}
	defer phasePipe.close()
	var out bytes.Buffer
	lcmd.Stdout = &out
	observations.setPhase("load_startup", time.Now().UTC())
	if err := lcmd.Start(); err != nil {
		observations.event("process_start_error", "load", err.Error())
		return result.Result{}, fmt.Errorf("load %s/%s start: %w", c.Lib, c.Workload, err)
	}
	observations.track("load", lcmd.Process.Pid)
	phasePipe.started()
	// Watchdog: the load child sets no socket deadlines, so a stalled server would
	// hang the whole serial run; the budget dwarfs any legitimate cell
	budget := p.Warmup + p.Duration + 150*time.Second
	var timedOut atomic.Bool
	watchdogDone := make(chan struct{})
	watchdog := time.AfterFunc(budget, func() {
		defer close(watchdogDone)
		timedOut.Store(true)
		_ = lcmd.Process.Kill()
		observations.event("process_timeout", "load", map[string]string{"budget": budget.String()})
	})
	err = lcmd.Wait()
	if !watchdog.Stop() {
		<-watchdogDone
	}
	if err == nil && timedOut.Load() {
		err = fmt.Errorf("watchdog deadline exceeded")
	}
	exit := describeExit(lcmd, err)
	exit.Forced, exit.Stderr = timedOut.Load(), loadStderr.text()
	observations.exited("load", exit)
	phasePipe.close()
	observations.setPhase("cleanup", time.Now().UTC())
	observations.snapshot("load_joined", true)
	if cleanup {
		outcome, cleanupErr := observeCleanup(ctrlAddr, baseline, func(kind string, detail any) {
			observations.event(kind, "serve", detail)
		})
		if cleanupErr != nil || !outcome.LiveAvailable || !outcome.LiveDrained || outcome.TimedOut {
			reason := outcome.Reason
			if cleanupErr != nil {
				reason = cleanupErr.Error()
			}
			if reason == "" {
				reason = "live connection cleanup was not observed"
			}
			diagnostics.issue(c, "cleanup", reason)
		}
	}
	if err != nil {
		if timedOut.Load() {
			return result.Result{}, fmt.Errorf("load %s/%s timed out after %s: %w", c.Lib, c.Workload, budget, err)
		}
		return result.Result{}, fmt.Errorf("load %s/%s: %w", c.Lib, c.Workload, err)
	}
	if err := json.Unmarshal(lastJSONLine(out.Bytes()), &res); err != nil {
		observations.event("result_parse_error", "", err.Error())
		return result.Result{}, fmt.Errorf("parse load result: %w (out=%q)", err, boundedText(out.String(), 2048))
	}
	if c.EchoClient != "" && (res.EchoClient != c.EchoClient || res.EchoLoadLibrary != c.EchoLoadLibrary) {
		return result.Result{}, fmt.Errorf("load reported echo method %s/%s, planned %s/%s",
			res.EchoLoadLibrary, res.EchoClient, c.EchoLoadLibrary, c.EchoClient)
	}
	if c.ChurnMethod != nil && !reflect.DeepEqual(c.ChurnMethod, res.ChurnMethod) {
		return result.Result{}, fmt.Errorf("load reported churn method %+v, planned %+v", res.ChurnMethod, c.ChurnMethod)
	}
	if res.Status != result.Fail && res.Status != result.Skip {
		if err := verifyCell(c, &res); err != nil {
			observations.event("method_mismatch", "serve", err.Error())
			res.Cell = c
			res.Status = result.Fail
			res.Reason = appendReason(res.Reason, err.Error())
			return res, err
		}
	}
	// Stamp the effective (pinned-stamped) cell for the manual `bench cell` path;
	// `bench run` overwrites Cell with its own plan cell
	res.Cell = c
	return res, nil
}

type childExit struct {
	ExitCode int    `json:"exit_code"`
	Signal   string `json:"signal,omitempty"`
	Expected bool   `json:"expected"`
	Forced   bool   `json:"forced"`
	Error    string `json:"error,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
}

func describeExit(cmd *exec.Cmd, err error) childExit {
	out := childExit{ExitCode: -1, Expected: true}
	if cmd.ProcessState != nil {
		out.ExitCode = cmd.ProcessState.ExitCode()
		if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			out.Signal = status.Signal().String()
		}
	}
	if err != nil {
		out.Error = err.Error()
	}
	return out
}

func stopServe(cmd *exec.Cmd, done <-chan error, timeout time.Duration) childExit {
	select {
	case err := <-done:
		out := describeExit(cmd, err)
		out.Expected = false
		return out
	default:
	}
	signalErr := cmd.Process.Signal(syscall.SIGTERM)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		out := describeExit(cmd, err)
		out.Expected = signalErr == nil
		return out
	case <-timer.C:
		_ = cmd.Process.Kill()
		out := describeExit(cmd, <-done)
		out.Expected, out.Forced = false, true
		return out
	}
}

type childStderr struct {
	tail []byte
}

func (w *childStderr) Write(p []byte) (int, error) {
	const limit = 4096
	if len(p) >= limit {
		w.tail = append(w.tail[:0], p[len(p)-limit:]...)
	} else {
		if len(w.tail)+len(p) > limit {
			w.tail = w.tail[len(w.tail)+len(p)-limit:]
		}
		w.tail = append(w.tail, p...)
	}
	return os.Stderr.Write(p)
}

func (w *childStderr) text() string { return string(w.tail) }

func boundedText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:limit] + " [truncated]"
}

// pinnedFor reports whether a cell will actually run CPU-pinned: --pin requested,
// a latency cell, and pinning can take effect here. The pinningAvailable gate keeps
// the recorded Pinned flag honest so an unpinned fallback never merges with a pinned baseline
func pinnedFor(c result.Cell) bool {
	return pinCPU && c.Workload == "latency" && pinningAvailable()
}

// readAddrs scans r for the "WS=" and "CTRL=" lines the serve process prints and
// returns both addresses once seen, or an error on stream end or timeout
func readAddrs(r io.Reader, timeout time.Duration) (ws, ctrl string, err error) {
	type res struct{ ws, ctrl string }
	ch := make(chan res, 1)
	errCh := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(r)
		var out res
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "WS="):
				out.ws = strings.TrimPrefix(line, "WS=")
			case strings.HasPrefix(line, "CTRL="):
				out.ctrl = strings.TrimPrefix(line, "CTRL=")
			}
			if out.ws != "" && out.ctrl != "" {
				ch <- out
				return
			}
		}
		if err := sc.Err(); err != nil {
			errCh <- err
			return
		}
		errCh <- io.EOF
	}()
	select {
	case r := <-ch:
		return r.ws, r.ctrl, nil
	case e := <-errCh:
		return "", "", e
	case <-time.After(timeout):
		return "", "", fmt.Errorf("timeout waiting for serve addresses")
	}
}

// lastJSONLine returns the last line of b that looks like a JSON object (so the
// result survives stray stdout log lines), or the whole buffer when none exists
func lastJSONLine(b []byte) []byte {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		s := strings.TrimSpace(lines[i])
		if strings.HasPrefix(s, "{") {
			return []byte(s)
		}
	}
	return b
}

// maxMsgFor returns the server's max inbound message size for a cell: a 512 MiB
// floor, or twice the payload size when that is larger
func maxMsgFor(size int) int64 {
	const floor = 512 << 20
	if int64(size)*2 > floor {
		return int64(size) * 2
	}
	return floor
}

// cmdCell runs a single cell described by flags and prints its result as
// indented JSON. It is the manual/debugging entrypoint that bypasses presets
func cmdCell(args []string) error {
	fs := flag.NewFlagSet("cell", flag.ContinueOnError)
	lib := fs.String("lib", "maws-engine", "library key")
	wl := fs.String("workload", "echo", "workload key")
	pl := fs.String("payload", "random", "payload name")
	size := fs.Int("size", 1024, "payload size bytes")
	conns := fs.Int("conns", 32, "concurrent connections")
	rate := fs.Int("rate", 0, "offered msgs/sec (open-loop); 0 = closed-loop")
	compress := fs.Bool("compress", false, "permessage-deflate")
	dur := fs.Duration("duration", 2*time.Second, "measured window")
	warmup := fs.Duration("warmup", 500*time.Millisecond, "warmup")
	targetConns := fs.Int("target-conns", 0, "idle ramp target")
	loadCl := fs.String("load-client", "gorilla", "load-generator client: gorilla (default) or maws (dogfood maws.Dialer; not a fair baseline)")
	pin := fs.Bool("pin", false, "pin serve/load to disjoint CPU halves via taskset (latency cells only)")
	serverCPUs := fs.String("server-cpus", "", "server child CPU list of whole physical cores (with --load-cpus; any workload)")
	loadCPUs := fs.String("load-cpus", "", "load child CPU list of whole physical cores, disjoint from --server-cpus")
	serverProcs := fs.Int("server-gomaxprocs", 0, "server child GOMAXPROCS with explicit placement (0 = server CPU count)")
	loadProcs := fs.Int("load-gomaxprocs", 0, "load child GOMAXPROCS with explicit placement (0 = load CPU count)")
	pacing := fs.String("pacing", "", "latency arrival pattern: spread (default; staggered) or batch (synchronized burst)")
	diagnosticsPath := fs.String("diagnostics-file", "", "optional capped diagnostics JSONL file (disabled when empty)")
	var methodFlags methodSpec
	methodFlags.engineFlags(fs)
	methodFlags.serverFlags(fs)
	methodFlags.broadcastFlag(fs)
	methodFlags.broadcastProbeFlag(fs)
	methodFlags.echoFlag(fs)
	methodFlags.churnFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !workload.ValidPacing(*pacing) {
		return fmt.Errorf("--pacing %q invalid (want spread or batch)", *pacing)
	}
	method, err := resolveMethod(methodFlags, methodSpec{})
	if err != nil {
		return err
	}
	if result.EngineProvider(*lib) {
		if err := method.resolveSpinBudget(); err != nil {
			return err
		}
	}
	if err := validateLoadClient(*loadCl); err != nil {
		return err
	}
	placement, err := explicitPlacement(*serverCPUs, *loadCPUs, *serverProcs, *loadProcs, *pin)
	if err != nil {
		return err
	}
	loadClientFlag = *loadCl
	pinCPU = *pin
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// Pacing applies only to the latency workload; leave it empty elsewhere so
	// non-open-loop cells carry no spurious pacing tag
	var pace string
	if *wl == "latency" {
		pace = workload.NormalizePacing(*pacing)
	}
	c := result.Cell{Lib: *lib, Workload: *wl, Payload: *pl, Size: *size,
		Conns: *conns, Rate: *rate, Compress: *compress, Pacing: pace, Placement: placement}
	if err := method.apply(&c, *loadCl); err != nil {
		return err
	}
	if a, err := srv.Get(c.Lib); err == nil {
		if ok, reason := broadcastApplicable(a, c); !ok {
			return encodeSkip(c, reason)
		}
	}
	p := workload.Params{ChurnTiming: method.churn, Payload: payload.Kind(*pl), Size: *size, Conns: *conns,
		Rate: *rate, Compress: *compress, Duration: *dur, Warmup: *warmup,
		TargetConns: *targetConns, Pacing: pace}
	diagnostics := openRunDiagnostics(*diagnosticsPath, *diagnosticsPath != "")
	if state, _ := diagnostics.state(); state.Status == "error" {
		diagnostics.close()
		return fmt.Errorf("initialize diagnostics: %s", state.Error)
	}
	res, runErr := runCell(self, c, p, 0, diagnostics)
	diagnostics.close()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if runErr == nil || res.Status != "" {
		if err := enc.Encode(res); err != nil {
			return errors.Join(runErr, err)
		}
	}
	state, issues := diagnostics.state()
	if state.Status == "error" {
		runErr = errors.Join(runErr, fmt.Errorf("diagnostics: %s", state.Error))
	}
	if len(issues) > 0 {
		runErr = errors.Join(runErr, fmt.Errorf("runtime diagnostics: %s", strings.Join(issues[0].Reasons, "; ")))
	}
	if runErr == nil && res.Status == result.Fail {
		runErr = fmt.Errorf("cell failed: %s", res.Reason)
	}
	return runErr
}

func itoa(n int) string     { return fmt.Sprintf("%d", n) }
func itoa64(n int64) string { return fmt.Sprintf("%d", n) }

// verifyKeepAlive records the effective server keepalive policy and fails the
// cell when a sampled accepted socket contradicts it
func verifyKeepAlive(c result.Cell, res *result.Result) error {
	observed := res.KeepAliveObserved
	if observed == nil {
		return nil
	}
	policy, expect := c.ServerTCPKeepAlive, srv.ExpectKeepAlive(c.Lib, c.ServerTCPKeepAlive)
	if c.Workload == "idle" {
		policy, expect = result.KeepAliveDisabled, false
	}
	observed.Effective = srv.EffectiveKeepAlive(c.Lib, policy)
	// Off at first read is final for an off policy. An on policy forgives sockets
	// that turned on at the recheck or vanished before it.
	on, sampled := observed.Enabled+observed.Recovered, observed.Sampled
	if expect {
		sampled -= observed.Unresolved
	}
	want := 0
	if expect {
		want = sampled
	}
	if on != want {
		return fmt.Errorf("server keepalive %s: %d of %d sampled accepted sockets have SO_KEEPALIVE, want %d",
			observed.Effective, on, sampled, want)
	}
	// Nothing resolved, or a failed sample, verifies nothing: flag, do not fail
	observed.Verified = "verified"
	if sampled == 0 || observed.Error != "" {
		observed.Verified = "unobserved"
		note := fmt.Sprintf("server keepalive %s unobserved: %d sockets resolved", observed.Effective, sampled)
		if observed.Error != "" {
			note += "; sampler error: " + observed.Error
		}
		res.Asymmetry = append(res.Asymmetry, note)
	}
	return nil
}

// verifyEngine checks the Engine settings the server adapter reports against the request.
// Auto workers resolve to the server's CPU count.
func verifyEngine(m *result.EngineMethod, info *cpuset.RuntimeInfo) error {
	if m == nil {
		return nil
	}
	if info == nil || info.Engine == nil {
		return fmt.Errorf("Engine settings unverified: server did not report them")
	}
	got := *info.Engine
	if got.SpinBudget == "" {
		return fmt.Errorf("Engine settings unverified: server did not report the resolved spin budget")
	}
	spin, err := m.SpinOption()
	if err != nil {
		return err
	}
	want := cpuset.EngineRuntime{Admission: m.Admission, Listeners: max(1, m.Acceptors), ReusePort: m.Acceptors > 0,
		Workers: m.Workers, SpinOption: spin, SpinBudget: m.SpinBudget}
	if want.Admission == "" {
		want.Admission = "http"
	}
	if want.Workers == 0 {
		want.Workers = info.NumCPU
	}
	if got != want {
		return fmt.Errorf("Engine settings mismatch: requested %+v, server adapter configured %+v", want, got)
	}
	return nil
}

// verifyCell compares what the children report about themselves with the planned method
func verifyCell(c result.Cell, res *result.Result) error {
	if err := verifyKeepAlive(c, res); err != nil {
		return err
	}
	if err := verifyEngine(c.Engine, res.ServerRuntime); err != nil {
		return err
	}
	if err := verifyBroadcast(c, res.Broadcast); err != nil {
		return err
	}
	return verifyPlacement(c.Placement, *res)
}

// verifyBroadcast checks that the server ran the planned fan-out and the load ran the planned probes
func verifyBroadcast(c result.Cell, b *result.BroadcastAccounting) error {
	if c.Workload != "broadcast" || c.BroadcastFanout == "" {
		return nil
	}
	workers, err := result.BroadcastFanoutWorkers(c.BroadcastFanout)
	if err != nil {
		return err
	}
	if b == nil {
		return errors.New("broadcast accounting missing")
	}
	switch {
	case workers == 0 && b.ServerFanout != nil:
		return fmt.Errorf("server reported %d fan-out workers for serial fan-out", b.ServerFanout.Workers)
	case workers > 0 && (b.ServerFanout == nil || b.ServerFanout.Workers != workers):
		return fmt.Errorf("server did not report %d fan-out workers", workers)
	}
	probes := 0
	if b.Probe != nil {
		probes = b.Probe.Conns
	}
	if probes != c.BroadcastProbes {
		return fmt.Errorf("load ran %d broadcast probes, planned %d", probes, c.BroadcastProbes)
	}
	return nil
}

// encodeSkip prints a skipped cell's result without starting any process
func encodeSkip(c result.Cell, reason string) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(skipResult(c, 0, reason))
}
