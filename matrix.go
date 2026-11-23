package main

import (
	"cmp"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/srv"
	"github.com/null-enjoyer/maws-bench/internal/workload"
)

// plan pairs a benchmark cell with the workload Params used to drive it
type plan struct {
	cell result.Cell
	p    workload.Params
	reps int    // resolved repetitions for this cell (workload override, else run-level)
	skip string // non-empty: do not run; emit a skip result with this reason
}

// connsForSize chooses a default echo connection count that shrinks as the
// payload grows, keeping total in-flight bytes bounded for large messages
func connsForSize(size int) int {
	switch {
	case size <= 1<<20:
		return 32
	case size <= 64<<20:
		return 4
	case size <= 128<<20:
		return 2
	default:
		return 1
	}
}

// matrixOpts holds command-line overrides that take precedence over a preset's
// axes; an empty field falls back to the preset, then to a built-in default
type matrixOpts struct {
	libs     []string
	wls      []string
	sizes    []int // message sizes in bytes
	conns    []int
	payloads []string
	compress []string // "raw"/"deflate"
	pacing   string   // "spread"/"batch"; empty = preset/default
}

// effectiveLibs resolves the provider list (--lib override, else preset libs,
// else every registered provider), filtered to and ordered by srv.Keys()
func effectiveLibs(p Preset, o matrixOpts) []string {
	allow := o.libs
	if len(allow) == 0 {
		allow = []string(p.Libs)
	}
	if len(allow) == 0 {
		return srv.Keys()
	}
	var out []string
	for _, k := range srv.Keys() {
		if inSlice(allow, k) {
			out = append(out, k)
		}
	}
	return out
}

// selectedWorkloads returns the preset's workloads, in runWorkloadOrder, that
// pass the --workload filter and are actually registered
func selectedWorkloads(p Preset, o matrixOpts) []string {
	var out []string
	for _, wl := range runWorkloadOrder {
		if _, ok := p.Workloads[wl]; !ok {
			continue
		}
		if len(o.wls) > 0 && !inSlice(o.wls, wl) {
			continue
		}
		if _, err := workload.Get(wl); err != nil {
			continue
		}
		out = append(out, wl)
	}
	return out
}

// pickSizes returns override if non-empty, else the preset spec converted to
// ints, else def
func pickSizes(override []int, spec []Size, def []int) []int {
	if len(override) > 0 {
		return override
	}
	if len(spec) > 0 {
		return sizesToInts(spec)
	}
	return def
}

// pickStrs returns the first non-empty of override, spec, def
func pickStrs(override, spec, def []string) []string {
	if len(override) > 0 {
		return override
	}
	if len(spec) > 0 {
		return spec
	}
	return def
}

// point is one expanded matrix coordinate: either a swept-grid combination or
// one cells: entry with its defaults filled in
type point struct {
	size, conns, rate int
}

// cellsConflict rejects CLI axis overrides against a preset whose selected
// workloads enumerate explicit cells - there is no single axis to replace, so
// silently rebuilding the grid would misrepresent the preset
func cellsConflict(p Preset, o matrixOpts) error {
	if len(o.sizes) == 0 && len(o.conns) == 0 {
		return nil
	}
	for _, wl := range selectedWorkloads(p, o) {
		if len(p.Workloads[wl].Cells) > 0 {
			return fmt.Errorf("--sizes/--conns cannot override preset %q: workload %q uses explicit cells", p.Name, wl)
		}
	}
	return nil
}

// buildMatrix expands a preset and overrides into one plan per provider x
// workload x axis combination; each workload type sweeps a different axis set
func buildMatrix(p Preset, o matrixOpts) []plan {
	warmup := time.Duration(p.Warmup)
	libs := effectiveLibs(p, o)
	wls := selectedWorkloads(p, o)

	// Warn once per overridden latency size that uses the default rate
	latencyWarned := map[int]bool{}

	var plans []plan
	for _, lib := range libs {
		for _, wl := range wls {
			spec := p.Workloads[wl]
			reps := p.Reps
			if spec.Reps > 0 {
				reps = spec.Reps
			}
			dur := time.Duration(p.Duration)
			if spec.Duration > 0 {
				dur = time.Duration(spec.Duration)
			}
			switch wl {
			case "echo":
				payloads := pickStrs(o.payloads, spec.Payload, []string{"random"})
				comps := pickStrs(o.compress, spec.Compression, []string{"raw"})
				var pts []point
				if len(spec.Cells) > 0 {
					for _, c := range spec.Cells {
						size := int(c.MessageSize)
						if size == 0 {
							size = 64 << 10
						}
						nc := c.Connections
						if nc == 0 {
							nc = connsForSize(size)
						}
						pts = append(pts, point{size: size, conns: nc})
					}
				} else {
					for _, size := range pickSizes(o.sizes, spec.MessageSize, []int{64 << 10}) {
						for _, nc := range echoConns(o.conns, spec.Connections, size) {
							pts = append(pts, point{size: size, conns: nc})
						}
					}
				}
				// MaxInflightBytes (0 = unbounded) caps size x conns: over-budget corners
				// become skip plans so the ladder renders N/A, not a gap
				budget := int64(spec.MaxInflightBytes)
				for _, pl := range payloads {
					for _, pt := range pts {
						for _, variant := range comps {
							deflate := variant == "deflate"
							pl := plan{
								cell: result.Cell{Lib: lib, Workload: "echo", Payload: pl, Size: pt.size, Conns: pt.conns, Compress: deflate},
								p:    workload.Params{Duration: dur, Warmup: warmup, Compress: deflate},
								reps: reps,
							}
							if budget > 0 && int64(pt.size)*int64(pt.conns) > budget {
								pl.skip = ">budget"
							}
							plans = append(plans, pl)
						}
					}
				}
			case "broadcast":
				payloads := pickStrs(o.payloads, spec.Payload, []string{"random"})
				comps := pickStrs(o.compress, spec.Compression, []string{"raw"})
				var pts []point
				if len(spec.Cells) > 0 {
					for _, c := range spec.Cells {
						size := int(c.MessageSize)
						if size == 0 {
							size = 256
						}
						nc := c.Connections
						if nc == 0 {
							nc = 1000
						}
						pts = append(pts, point{size: size, conns: nc, rate: broadcastRate(c.Rate, spec, size)})
					}
				} else {
					for _, size := range pickSizes(o.sizes, spec.MessageSize, []int{256}) {
						for _, nc := range pickInts(o.conns, spec.Connections, []int{1000}) {
							pts = append(pts, point{size: size, conns: nc, rate: broadcastRate(0, spec, size)})
						}
					}
				}
				for _, pl := range payloads {
					for _, pt := range pts {
						for _, variant := range comps {
							deflate := variant == "deflate"
							plans = append(plans, plan{
								cell: result.Cell{Lib: lib, Workload: "broadcast", Payload: pl, Size: pt.size, Conns: pt.conns, Rate: pt.rate, Compress: deflate},
								p:    workload.Params{Duration: dur, Warmup: warmup, Rate: pt.rate, Compress: deflate},
								reps: reps,
							})
						}
					}
				}
			case "latency":
				payloads := pickStrs(o.payloads, spec.Payload, []string{"random"})
				comps := pickStrs(o.compress, spec.Compression, []string{"raw"})
				// --pacing override wins over the preset's; empty falls back to spread
				pacing := o.pacing
				if pacing == "" {
					pacing = spec.Pacing
				}
				pacing = workload.NormalizePacing(pacing)
				var pts []point
				if len(spec.Cells) > 0 {
					for _, c := range spec.Cells {
						size := int(c.MessageSize)
						if size == 0 {
							size = 64 << 10
						}
						nc := c.Connections
						if nc == 0 {
							nc = 32
						}
						rate := c.Rate
						if rate == 0 {
							rate = spec.Rate.For(size)
						}
						if rate == 0 {
							rate = 10000
						}
						pts = append(pts, point{size: size, conns: nc, rate: rate})
					}
				} else {
					for _, size := range pickSizes(o.sizes, spec.MessageSize, []int{64 << 10}) {
						rate := spec.Rate.For(size)
						if rate == 0 {
							rate = 10000
							// A --sizes override lands after preset validation, so a size absent from a non-empty rate map falls back to the generic default here - disclosed, not substituted silently
							if len(o.sizes) > 0 && len(spec.Rate.BySize) > 0 && !latencyWarned[size] {
								if _, ok := spec.Rate.BySize[size]; !ok {
									latencyWarned[size] = true
									fmt.Fprintf(os.Stderr, "warning: latency: overridden --sizes %s absent from preset rate map; using fallback rate %d/s\n", sizeLabel(size), rate)
								}
							}
						}
						for _, nc := range pickInts(o.conns, spec.Connections, []int{32}) {
							pts = append(pts, point{size: size, conns: nc, rate: rate})
						}
					}
				}
				for _, pl := range payloads {
					for _, pt := range pts {
						for _, variant := range comps {
							deflate := variant == "deflate"
							plans = append(plans, plan{
								cell: result.Cell{Lib: lib, Workload: "latency", Payload: pl, Size: pt.size, Conns: pt.conns, Rate: pt.rate, Compress: deflate, Pacing: pacing},
								p:    workload.Params{Duration: dur, Warmup: warmup, Rate: pt.rate, Compress: deflate, Pacing: pacing},
								reps: reps,
							})
						}
					}
				}
			case "idle":
				// idle holds for a fixed 2s memory settle unless the workload sets an
				// explicit duration; the run-level duration never stretches it
				hold := 2 * time.Second
				if spec.Duration > 0 {
					hold = time.Duration(spec.Duration)
				}
				for _, nc := range connPoints(spec, o.conns, 10000) {
					plans = append(plans, plan{
						cell: result.Cell{Lib: lib, Workload: "idle", Payload: "random", Size: 0, Conns: nc},
						p:    workload.Params{TargetConns: nc, Duration: hold},
						reps: reps,
					})
				}
			case "churn":
				for _, nc := range connPoints(spec, o.conns, 64) {
					plans = append(plans, plan{
						cell: result.Cell{Lib: lib, Workload: "churn", Payload: "random", Size: 256, Conns: nc},
						p:    workload.Params{Duration: dur, Conns: nc},
						reps: reps,
					})
				}
			}
		}
	}
	return plans
}

// broadcastRate resolves a broadcast operating rate: the cell's own rate, else
// the workload rate for size, else the 100/s default
func broadcastRate(cellRate int, spec workloadSpec, size int) int {
	if cellRate > 0 {
		return cellRate
	}
	if r := spec.Rate.For(size); r > 0 {
		return r
	}
	return 100
}

// connPoints resolves a connections-only workload's counts: the CLI override,
// else the cells list (unset entries take def), else the swept axis, else def
func connPoints(spec workloadSpec, override []int, def int) []int {
	if len(override) > 0 {
		return override
	}
	if len(spec.Cells) > 0 {
		out := make([]int, len(spec.Cells))
		for i, c := range spec.Cells {
			out[i] = c.Connections
			if out[i] == 0 {
				out[i] = def
			}
		}
		return out
	}
	return pickInts(nil, spec.Connections, []int{def})
}

// echoConns picks echo connection counts: the override, else the preset spec,
// else a single size-adaptive default from connsForSize
func echoConns(override, spec []int, size int) []int {
	if len(override) > 0 {
		return override
	}
	if len(spec) > 0 {
		return spec
	}
	return []int{connsForSize(size)}
}

// pickInts returns the first non-empty of override, spec, def
func pickInts(override, spec, def []int) []int {
	if len(override) > 0 {
		return override
	}
	if len(spec) > 0 {
		return spec
	}
	return def
}

// applicable reports whether a provider can run a cell, returning a human reason
// when it cannot (size cap, no deflate support, or ramp payload + compression)
func applicable(a srv.Adapter, c result.Cell) (bool, string) {
	caps := a.Caps()
	if caps.CompressionOnly && !c.Compress {
		return false, "compression-only adapter variant"
	}
	if c.Size > 0 && int64(c.Size) > caps.MaxMessageBytes {
		return false, fmt.Sprintf("payload %s exceeds %s cap", sizeLabel(c.Size), a.Name())
	}
	if c.Compress && !caps.Compression {
		return false, "no permessage-deflate support"
	}
	if c.Compress && c.Payload == "ramp" {
		return false, "ramp payload barred from compression cells"
	}
	return broadcastApplicable(a, c)
}

// broadcastApplicable skips the prepared method for adapters without an
// equivalent facility instead of scoring WriteMessage under its name
func broadcastApplicable(a srv.Adapter, c result.Cell) (bool, string) {
	if c.Workload != "broadcast" {
		return true, ""
	}
	if c.BroadcastMethod == result.BroadcastPrepared && a.Caps().PreparedBroadcast == "" {
		if why := a.Caps().NoPreparedBroadcast; why != "" {
			return false, "no prepared broadcast facility: " + why
		}
		return false, "no prepared broadcast facility"
	}
	if c.BroadcastFanout != "" && c.BroadcastFanout != result.BroadcastFanoutSerial {
		method := cmp.Or(c.BroadcastMethod, result.BroadcastWriteMessage)
		if ok, why := a.Caps().ParallelFanoutFor(method); !ok {
			return false, "no parallel fan-out for " + method + ": " + why
		}
	}
	if c.BroadcastProbes > 0 && !a.Caps().BroadcastProbe {
		return false, "no broadcast probe echo"
	}
	return true, ""
}

// splitCSV splits a comma-separated list, trimming whitespace and dropping empties
func splitCSV(csv string) []string {
	var out []string
	for _, p := range strings.Split(csv, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func inSlice(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// parseInts parses a comma-separated list of positive integers
func parseInts(csv string) ([]int, error) {
	var out []int
	for _, tok := range splitCSV(csv) {
		n, err := strconv.Atoi(tok)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid count %q", tok)
		}
		out = append(out, n)
	}
	return out, nil
}

// sizeLabel formats a byte count using binary units (B/KiB/MiB)
func sizeLabel(n int) string {
	switch {
	case n >= 1<<20:
		return strconv.Itoa(n>>20) + "MiB"
	case n >= 1<<10:
		return strconv.Itoa(n>>10) + "KiB"
	default:
		return strconv.Itoa(n) + "B"
	}
}

// parseSizes parses a comma-separated list of human-readable sizes (e.g
// "1KiB,64KiB"), returning nil for empty input
func parseSizes(csv string) ([]int, error) {
	csv = strings.TrimSpace(csv)
	if csv == "" {
		return nil, nil
	}
	var out []int
	for _, tok := range strings.Split(csv, ",") {
		if strings.TrimSpace(tok) == "" {
			continue
		}
		n, err := parseSize(tok)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// parseSize parses a single size with an optional unit suffix (bare number =
// bytes); decimal-looking suffixes (KB/MB, K/M) are treated as powers of two
func parseSize(s string) (int, error) {
	s = strings.TrimSpace(s)
	mult := 1
	ls := strings.ToLower(s)
	for _, u := range []struct {
		suf string
		m   int
	}{
		{"gib", 1 << 30}, {"mib", 1 << 20}, {"kib", 1 << 10},
		{"gb", 1 << 30}, {"mb", 1 << 20}, {"kb", 1 << 10},
		{"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10}, {"b", 1},
	} {
		if strings.HasSuffix(ls, u.suf) {
			mult, s = u.m, s[:len(s)-len(u.suf)]
			break
		}
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return n * mult, nil
}
