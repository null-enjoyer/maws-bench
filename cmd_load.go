package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime/pprof"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/cpuset"
	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/workload"
)

// cmdLoad is the load-generator subprocess entrypoint; it prints the measured
// Result as JSON. --lib is identity only; --load-client picks the actual client
func cmdLoad(args []string) error {
	fs := flag.NewFlagSet("load", flag.ContinueOnError)
	ws := fs.String("ws", "", "ws:// URL of the server under test")
	ctrlAddr := fs.String("ctrl", "", "control endpoint addr")
	lib := fs.String("lib", "", "library key (identity only)")
	wl := fs.String("workload", "echo", "workload key")
	pl := fs.String("payload", "random", "payload name")
	size := fs.Int("size", 1024, "payload size bytes")
	conns := fs.Int("conns", 32, "concurrent connections")
	rate := fs.Int("rate", 0, "offered msgs/sec (open-loop); 0 = closed-loop")
	compress := fs.Bool("compress", false, "client offers permessage-deflate")
	dur := fs.Duration("duration", 2*time.Second, "measured window")
	warmup := fs.Duration("warmup", 500*time.Millisecond, "warmup before measurement")
	targetConns := fs.Int("target-conns", 0, "idle ramp target")
	rep := fs.Int("rep", 0, "repetition index")
	loadClient := fs.String("load-client", "gorilla", "load-generator client library: gorilla (default, the neutral-comparison constant) or maws (dogfood maws's own maws.Dialer - NOT a fair comparison baseline)")
	pacing := fs.String("pacing", "", "open-loop arrival pattern: spread (default) or batch")
	phaseFD := fs.Int("phase-fd", 0, "orchestrator lifecycle pipe descriptor")
	var methodFlags methodSpec
	methodFlags.echoFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	method, err := resolveMethod(methodFlags, methodSpec{})
	if err != nil {
		return err
	}
	if err := validateLoadClient(*loadClient); err != nil {
		return err
	}
	cell := result.Cell{
		Lib: *lib, Workload: *wl, Payload: *pl, Size: *size,
		Conns: *conns, Rate: *rate, Compress: *compress, Pacing: *pacing,
	}
	if err := method.applyEcho(&cell, *loadClient); err != nil {
		return err
	}
	workload.UseLoadClient(*loadClient)
	raiseFDLimit()
	var phases *os.File
	var phaseEncoder *json.Encoder
	if *phaseFD > 0 {
		phases = os.NewFile(uintptr(*phaseFD), "lifecycle")
		defer func() { _ = phases.Close() }()
		phaseEncoder = json.NewEncoder(phases)
	}
	emitPhase := func(phase string) {
		if phaseEncoder != nil {
			_ = phaseEncoder.Encode(loadPhase{Phase: phase, At: time.Now().UTC()})
		}
	}
	emitPhase("load_startup")

	d, err := workload.Get(*wl)
	if err != nil {
		return err
	}
	cl := control.Dial(*ctrlAddr)
	if err := cl.WaitReady(15 * time.Second); err != nil {
		return err
	}

	p := workload.Params{
		EchoClient:  cell.EchoClient,
		Payload:     payload.Kind(*pl),
		Size:        *size,
		Conns:       *conns,
		Rate:        *rate,
		Compress:    *compress,
		Duration:    *dur,
		Warmup:      *warmup,
		TargetConns: *targetConns,
		Pacing:      *pacing,
	}
	profilePath := os.Getenv("WSBENCH_LOAD_CPUPROFILE")
	var profileFile *os.File
	var profileErr error
	profiling := false
	stopProfile := func() {
		if profiling {
			pprof.StopCPUProfile()
			profiling = false
		}
	}
	if profilePath != "" {
		profileFile, err = os.Create(profilePath)
		if err != nil {
			return fmt.Errorf("load profile: %w", err)
		}
		defer func() { _ = profileFile.Close() }()
		defer stopProfile()
	}
	if phaseEncoder != nil || profileFile != nil {
		p.ObservePhase = func(phase workload.Phase) {
			if profileFile != nil && phase == workload.PhaseMeasureStart {
				profileErr = pprof.StartCPUProfile(profileFile)
				profiling = profileErr == nil
			}
			emitPhase(string(phase))
			if phase == workload.PhaseMeasureEnd {
				stopProfile()
			}
		}
	}
	emitPhase("load")
	res, err := d.Run(*ws, cl, p)
	if profileErr != nil {
		return fmt.Errorf("load profile: %w", profileErr)
	}
	emitPhase("cleanup")
	if err != nil {
		return err
	}

	res.Cell = cell
	if *wl == "latency" {
		res.LatencyMethod = workload.LatencyMethod(p, *loadClient, false)
	}
	loadRuntime := cpuset.Current()
	res.LoadRuntime = &loadRuntime
	res.Rep = *rep
	return json.NewEncoder(os.Stdout).Encode(res)
}
