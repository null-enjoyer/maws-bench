package report

import (
	"os"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

// writeBenchmarks emits OK echo cells (with all four required metrics) in Go's textual
// benchmark format for benchstat
func writeBenchmarks(path string, summaries []CellSummary, env Env, gomaxprocs int) error {
	var b strings.Builder
	if env.GOOS != "" {
		b.WriteString("goos: " + env.GOOS + "\n")
	}
	if env.GOARCH != "" {
		b.WriteString("goarch: " + env.GOARCH + "\n")
	}
	b.WriteString("pkg: github.com/null-enjoyer/maws-bench\n")
	// benchstat's "cpu:" key (as a go test -bench header carries it), omitted when no CPU model
	if env.Host != nil && env.Host.CPUModel != "" {
		b.WriteString("cpu: " + env.Host.CPUModel + "\n")
	}

	for _, s := range summaries {
		if s.Cell.Workload != "echo" || s.Status != "ok" {
			continue
		}
		nsPerOp, ok1 := median(s, "mean_ns")
		mbPerSec, ok2 := median(s, "mb_per_sec")
		bPerOp, ok3 := median(s, "b_per_op")
		allocs, ok4 := median(s, "allocs_per_op")
		if !ok1 || !ok2 || !ok3 || !ok4 {
			continue
		}
		// Conns and compression go in the name too, else distinct cells collide and
		// benchstat pools incomparable configs. The "-N" GOMAXPROCS suffix stays last so
		// benchstat still parses the line.
		name := "BenchmarkEcho/" + s.Cell.Lib + "/" + s.Cell.Payload + "/" +
			sizeLabel(s.Cell.Size) + "/c" + itoa(s.Cell.Conns) + "/" +
			compressionBenchmarkAxis(s.Cell) + echoAxis(s.Cell) + engineAxis(s.Cell) + placementAxis(s.Cell) + procSuffix(benchmarkProcs(s.Cell, gomaxprocs))
		b.WriteString(name)
		b.WriteString("\t")
		b.WriteString(itoa(s.Reps))
		b.WriteString("\t")
		b.WriteString(ftoa(nsPerOp, 1))
		b.WriteString(" ns/op\t")
		b.WriteString(ftoa(mbPerSec, 2))
		b.WriteString(" MB/s\t")
		b.WriteString(ftoa(bPerOp, 1))
		b.WriteString(" B/op\t")
		b.WriteString(ftoa(allocs, 1))
		b.WriteString(" allocs/op\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// median returns a metric's median from a summary, or false if absent
func median(s CellSummary, metric string) (float64, bool) {
	m, ok := s.Metrics[metric]
	if !ok {
		return 0, false
	}
	return m.Median, true
}

// compressAxis renders the permessage-deflate axis as a benchstat name segment
func compressAxis(compress bool) string {
	if compress {
		return "deflate"
	}
	return "raw"
}

// benchmarkProcs prefers the placed server's GOMAXPROCS over the orchestrator's
func benchmarkProcs(c result.Cell, gomaxprocs int) int {
	if c.Placement != nil {
		return c.Placement.ServerGOMAXPROCS
	}
	return gomaxprocs
}

// procSuffix returns the "-N" GOMAXPROCS suffix Go benchmark names carry, empty when unknown
func procSuffix(gomaxprocs int) string {
	if gomaxprocs <= 0 {
		return ""
	}
	return "-" + itoa(gomaxprocs)
}
