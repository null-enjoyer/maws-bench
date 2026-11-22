package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/null-enjoyer/maws-bench/internal/cpuset"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// pinCPU confines latency serve/load children to disjoint physical-core groups
var pinCPU bool

var pinWarnOnce sync.Once

func pinPlacement() cpuset.Placement {
	p := cpuset.Discover()
	if p.Unavailable == "" {
		if _, err := exec.LookPath("taskset"); err != nil {
			p.Unavailable = "taskset(1) is not in PATH"
		}
	}
	return p
}

func tasksetPrefix(role string) []string {
	p := pinPlacement()
	if p.Unavailable != "" {
		pinWarnOnce.Do(func() {
			fmt.Fprintf(os.Stderr, "maws-bench: --pin unavailable: %s; running unpinned\n", p.Unavailable)
		})
		return nil
	}
	cpus := p.Serve
	if role == "load" {
		cpus = p.Load
	}
	return []string{"taskset", "-c", cpus}
}

func pinningAvailable() bool { return pinPlacement().Unavailable == "" }

func childCommand(pin bool, placement *result.Placement, role, self string, args []string) *exec.Cmd {
	if placement != nil {
		cpus, procs := placement.ServerCPUs, placement.ServerGOMAXPROCS
		if role == "load" {
			cpus, procs = placement.LoadCPUs, placement.LoadGOMAXPROCS
		}
		argv := append([]string{"taskset", "-c", cpus, self}, args...)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = append(childEnv(), "GOMAXPROCS="+strconv.Itoa(procs))
		return cmd
	}
	if pin {
		if prefix := tasksetPrefix(role); prefix != nil {
			argv := append(prefix, self)
			argv = append(argv, args...)
			return exec.Command(argv[0], argv[1:]...)
		}
	}
	return exec.Command(self, args...)
}

func printPinConfig(w io.Writer) {
	if !pinCPU {
		return
	}
	p := pinPlacement()
	if p.Unavailable != "" {
		_, _ = fmt.Fprintf(w, "  cpu-pin:     requested but %s - running unpinned\n", p.Unavailable)
		return
	}
	_, _ = fmt.Fprintf(w, "  cpu-pin:     latency physical cores -> serve=[%s] load=[%s] (taskset, SMT siblings stay together)\n", p.Serve, p.Load)
}

func childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOMAXPROCS=") {
			env = append(env, kv)
		}
	}
	return env
}

// explicitPlacement validates per-process server/load CPU lists. Empty lists keep
// inherited placement. GOMAXPROCS zero selects the list's CPU count.
func explicitPlacement(serverCPUs, loadCPUs string, serverProcs, loadProcs int, pin bool) (*result.Placement, error) {
	if serverCPUs == "" && loadCPUs == "" {
		if serverProcs != 0 || loadProcs != 0 {
			return nil, fmt.Errorf("--server-gomaxprocs and --load-gomaxprocs require --server-cpus and --load-cpus")
		}
		return nil, nil
	}
	if serverCPUs == "" || loadCPUs == "" {
		return nil, fmt.Errorf("--server-cpus and --load-cpus must be set together")
	}
	if pin {
		return nil, fmt.Errorf("--pin and explicit --server-cpus/--load-cpus are exclusive")
	}
	if serverProcs < 0 || loadProcs < 0 {
		return nil, fmt.Errorf("GOMAXPROCS overrides must be positive")
	}
	if _, err := exec.LookPath("taskset"); err != nil {
		return nil, fmt.Errorf("explicit placement needs taskset(1): %w", err)
	}
	server, load, err := cpuset.Explicit(serverCPUs, loadCPUs)
	if err != nil {
		return nil, err
	}
	count := func(list string, override int) int {
		if override > 0 {
			return override
		}
		cpus, _ := cpuset.Parse(list)
		return len(cpus)
	}
	return &result.Placement{Policy: result.PlacementExplicit, ServerCPUs: server, LoadCPUs: load,
		ServerGOMAXPROCS: count(server, serverProcs), LoadGOMAXPROCS: count(load, loadProcs)}, nil
}

// verifyPlacement compares each child's own affinity and GOMAXPROCS report with the request
func verifyPlacement(p *result.Placement, res result.Result) error {
	if p == nil {
		return nil
	}
	for _, role := range []struct {
		name  string
		info  *cpuset.RuntimeInfo
		cpus  string
		procs int
	}{{"server", res.ServerRuntime, p.ServerCPUs, p.ServerGOMAXPROCS}, {"load", res.LoadRuntime, p.LoadCPUs, p.LoadGOMAXPROCS}} {
		if role.info == nil || role.info.AllowedCPUs == "" {
			return fmt.Errorf("%s placement unverified: runtime affinity not reported", role.name)
		}
		if role.info.AllowedCPUs != role.cpus || role.info.GOMAXPROCS != role.procs {
			return fmt.Errorf("%s placement mismatch: requested cpus=%s GOMAXPROCS=%d, observed cpus=%s GOMAXPROCS=%d",
				role.name, role.cpus, role.procs, role.info.AllowedCPUs, role.info.GOMAXPROCS)
		}
	}
	return nil
}
