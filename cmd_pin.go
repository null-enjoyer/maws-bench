package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"

	"github.com/null-enjoyer/maws-bench/internal/cpuset"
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

func childCommand(pin bool, role, self string, args []string) *exec.Cmd {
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
