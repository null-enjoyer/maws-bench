package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime"
	"runtime/pprof"
	"syscall"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/cpuset"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/srv"
	"github.com/null-enjoyer/maws-bench/internal/workload"
)

// cmdServe is the server-under-test subprocess entrypoint: it prints the WS and
// control addresses on stdout, serves until SIGTERM/SIGINT, and honors WSBENCH_{CPU,MEM}PROFILE
func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	lib := fs.String("lib", "", "exact library key")
	wl := fs.String("workload", "echo", "workload (selects server archetype)")
	compress := fs.Bool("compress", false, "negotiate permessage-deflate")
	maxMsg := fs.Int64("max-msg", 512<<20, "max inbound message bytes")
	var methodFlags methodSpec
	methodFlags.engineFlags(fs)
	methodFlags.serverFlags(fs)
	methodFlags.broadcastFlag(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	method, err := resolveMethod(methodFlags, methodSpec{})
	if err != nil {
		return err
	}
	raiseFDLimit()

	if cpf := os.Getenv("WSBENCH_CPUPROFILE"); cpf != "" {
		f, err := os.Create(cpf)
		if err != nil {
			return fmt.Errorf("cpuprofile create: %w", err)
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			_ = f.Close()
			return fmt.Errorf("start cpu profile: %w", err)
		}
		defer func() { _ = f.Close() }()
	}

	a, err := srv.Get(*lib)
	if err != nil {
		return err
	}
	if a.Caps().CompressionOnly && !*compress {
		return fmt.Errorf("--lib %s requires --compress", *lib)
	}
	d, err := workload.Get(*wl)
	if err != nil {
		return err
	}

	keepAlive := method.keepAlive
	if d.Archetype() == workload.ArchIdle {
		if keepAlive != result.KeepAliveAdapterDefault && keepAlive != result.KeepAliveDisabled {
			return fmt.Errorf("--server-keepalive %s: idle keeps keepalive disabled on both endpoints", keepAlive)
		}
		keepAlive = result.KeepAliveDisabled
	}
	ln, err := listenWorkload(keepAlive)
	if err != nil {
		return err
	}
	opt := srv.Options{
		Engine:         method.engine,
		Compression:    *compress,
		MaxMessageSize: *maxMsg,
		// Let idle servers answer WebSocket pings
		AutoPong:  d.Archetype() == workload.ArchIdle,
		KeepAlive: keepAlive,
	}
	var fan *srv.Fanout
	if d.Archetype() == workload.ArchBroadcast {
		opt.Broadcast = method.broadcast
		if opt.Broadcast == result.BroadcastPrepared && a.Caps().PreparedBroadcast == "" {
			_ = ln.Close()
			return fmt.Errorf("--lib %s has no prepared broadcast facility", *lib)
		}
		workers, _ := result.BroadcastFanoutWorkers(method.fanout)
		if workers > 0 {
			if ok, why := a.Caps().ParallelFanoutFor(opt.Broadcast); !ok {
				_ = ln.Close()
				return fmt.Errorf("--lib %s has no parallel fan-out for %s: %s", *lib, opt.Broadcast, why)
			}
			if fan, err = srv.NewFanout(workers); err != nil {
				_ = ln.Close()
				return err
			}
			opt.Fanout = fan
		}
	}
	// The workers stop before the server so no publisher stays blocked on a
	// full queue while the server closes its connections
	stopFanout := func() {
		if fan != nil {
			ctx, cancel := context.WithTimeout(context.Background(), fanoutDrain)
			fan.Shutdown(ctx)
			cancel()
		}
	}

	var h srv.Handle
	switch d.Archetype() {
	case workload.ArchEcho:
		h, err = a.ServeEcho(ln, opt)
	case workload.ArchBroadcast:
		h, err = a.ServeBroadcast(ln, opt)
	case workload.ArchIdle:
		h, err = a.ServeIdle(ln, opt)
	}
	if err != nil {
		stopFanout()
		return fmt.Errorf("serve %s/%s: %w", *lib, *wl, err)
	}

	providers := control.Providers{Live: h.Live}
	if fan != nil {
		providers.Fanout = fan.Stats
	}
	if engine, ok := h.(interface{ EngineShards() int }); ok {
		providers.EngineShards = engine.EngineShards()
	}
	if engine, ok := h.(interface{ EngineRuntime() cpuset.EngineRuntime }); ok {
		resolved := engine.EngineRuntime()
		providers.Engine = &resolved
	}
	ctrlSrv, err := control.Serve("127.0.0.1:0", providers)
	if err != nil {
		stopFanout()
		_ = h.Close()
		return err
	}

	// Emit and flush the addresses so the parent can read them before we block
	fmt.Printf("WS=%s\n", srv.ServerAddr(h, ln).String())
	fmt.Printf("CTRL=%s\n", ctrlSrv.Addr())
	_ = os.Stdout.Sync()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	<-stop

	pprof.StopCPUProfile()
	if mpf := os.Getenv("WSBENCH_MEMPROFILE"); mpf != "" {
		if f, err := os.Create(mpf); err == nil {
			runtime.GC()
			_ = pprof.WriteHeapProfile(f)
			_ = f.Close()
		}
	}

	_ = ctrlSrv.Close()
	stopFanout()
	return h.Close()
}

// fanoutDrain bounds how long shutdown lets queued fan-out jobs finish before
// canceling them
const fanoutDrain = time.Second

func listenWorkload(keepAlive string) (net.Listener, error) {
	config, err := srv.ListenConfig(keepAlive)
	if err != nil {
		return nil, err
	}
	return config.Listen(context.Background(), "tcp", "127.0.0.1:0")
}
