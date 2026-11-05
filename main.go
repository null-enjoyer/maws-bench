// Command maws-bench benchmarks the maws WebSocket library against other Go providers
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/srv"
	"github.com/null-enjoyer/maws-bench/internal/workload"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = cmdServe(args)
	case "load":
		err = cmdLoad(args)
	case "cell":
		err = cmdCell(args)
	case "run", "all":
		err = cmdRun(args)
	case "presets":
		err = cmdPresets(args)
	case "report":
		err = cmdReport(args)
	case "regress":
		err = cmdRegress(args)
	case "version", "-version", "--version":
		fmt.Println("maws-bench (maws benchmark)")
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// usage prints the top-level command synopsis with the live provider and workload lists
func usage() {
	fmt.Fprintf(os.Stderr, `maws-bench - WebSocket server benchmark

usage:
  bench run     [--preset NAME] [--presets FILE] [--lib L,..] [--workload W,..]
                [--conns 32,64,128] [--sizes 1KiB,64KiB,..] [--payload json,random]
                [--compress raw,deflate] [--reps N] [--duration D] [--out DIR]
                [--base-epoll LIB] [--base-gpc LIB] [--base-stream LIB]
                [--values relative|absolute] [--diagnostics=false]
  bench presets [--presets FILE] [NAME]
  bench cell    --lib L --workload W [--payload C --size N --conns N --duration D --compress]
                [--diagnostics-file FILE]
  bench report  [--base-epoll LIB] [--base-gpc LIB] [--base-stream LIB]
                [--values relative|absolute] DIR
  bench regress BASELINE.json SUMMARY.json
  bench serve   --lib L --workload W [--compress --max-msg BYTES]      (spawned by orchestrator)
  bench load    --ws URL --ctrl ADDR --lib L --workload W ...          (spawned by orchestrator)

providers (--lib):      %s
workloads (--workload): %s

run "bench run -h" for the full matrix flag reference and examples.
`, strings.Join(srv.Keys(), " "), strings.Join(workload.Keys(), " "))
}
