package report

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

// throughputMetrics are the metrics checked for regression (higher is better)
var throughputMetrics = []string{"mb_per_sec", "msgs_per_sec"}

// Regress compares a current summary against a baseline; a cell regresses only
// if its median dropped more than throughputDropPct and the CIs are disjoint
func Regress(baselinePath, summaryPath string, throughputDropPct float64) (regressed bool, msg string, err error) {
	base, err := loadSummaries(baselinePath)
	if err != nil {
		return false, "", fmt.Errorf("baseline %s: %w", baselinePath, err)
	}
	cur, err := loadSummaries(summaryPath)
	if err != nil {
		return false, "", fmt.Errorf("summary %s: %w", summaryPath, err)
	}

	baseByKey := make(map[string]CellSummary, len(base))
	baseWithoutInbound := make(map[string]bool, len(base))
	for _, c := range base {
		if c.Cell.Workload == "churn" && !c.Cell.ChurnMethod.Complete() {
			continue
		}
		// Some historical prototype binaries ran both ordinary HTTP and direct
		// admission without recording either choice, even in the run manifest.
		if result.EngineProvider(c.Cell.Lib) && engineMethod(c.Cell) == "" {
			continue
		}
		baseByKey[cellKey(c.Cell)] = c
		baseWithoutInbound[cellKey(withoutInbound(c.Cell))] = true
	}

	type finding struct {
		cell           string
		metric         string
		oldMed, newMed float64
		oldLo, newHi   float64
		dropPct        float64
	}
	var found []finding
	comparableCells := 0

	var unmatched []string
	for _, c := range cur {
		b, ok := baseByKey[cellKey(c.Cell)]
		if !ok {
			desc := cellDesc(c.Cell) + methodSuffix(c.Cell)
			if baseWithoutInbound[cellKey(withoutInbound(c.Cell))] {
				desc += " (inbound deflate decoder differs)"
			}
			unmatched = append(unmatched, desc)
			continue
		}
		comparableCells++
		for _, m := range throughputMetrics {
			ns, ok1 := c.Metrics[m]
			bs, ok2 := b.Metrics[m]
			if !ok1 || !ok2 || bs.Median == 0 {
				continue
			}
			// Require both a median drop above the threshold and disjoint summary intervals
			worsened := ns.Median < bs.Median*(1-throughputDropPct/100)
			disjoint := ns.CIHi < bs.CILo
			if worsened && disjoint {
				found = append(found, finding{
					cell:    cellDesc(c.Cell),
					metric:  m,
					oldMed:  bs.Median,
					newMed:  ns.Median,
					oldLo:   bs.CILo,
					newHi:   ns.CIHi,
					dropPct: (bs.Median - ns.Median) / bs.Median * 100,
				})
			}
		}
	}

	skipped := unmatchedNote(unmatched)
	if comparableCells == 0 {
		return false, "no comparable cells (configuration identities do not overlap)" + skipped, nil
	}
	if len(found) == 0 {
		return false, fmt.Sprintf("no regressions among %d comparable cells (threshold %.1f%% + disjoint CIs)", comparableCells, throughputDropPct) + skipped, nil
	}

	var b strings.Builder
	if skipped != "" {
		fmt.Fprintf(&b, "%s\n\n", strings.TrimPrefix(skipped, "\n"))
	}
	fmt.Fprintf(&b, "REGRESSIONS: %d (threshold %.1f%% drop + disjoint CIs)\n\n", len(found), throughputDropPct)
	fmt.Fprintf(&b, "%-44s %-13s %12s %12s %8s  %s\n",
		"cell", "metric", "baseline", "new", "drop", "CI (new.hi < base.lo)")
	for _, f := range found {
		fmt.Fprintf(&b, "%-44s %-13s %12s %12s %7.1f%%  %s < %s\n",
			f.cell, f.metric,
			ftoa(f.oldMed, 2), ftoa(f.newMed, 2), f.dropPct,
			ftoa(f.newHi, 2), ftoa(f.oldLo, 2))
	}
	return true, b.String(), nil
}

// withoutInbound drops the inbound decoder from a cell's compression profile
func withoutInbound(c result.Cell) result.Cell {
	if c.Compression != nil {
		p := *c.Compression
		p.Server.Inbound, p.Client.Inbound = "", ""
		c.Compression = &p
	}
	return c
}

// loadSummaries reads a summary.json file into CellSummaries
func loadSummaries(path string) ([]CellSummary, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []CellSummary
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	// Canonicalize missing latency pacing to spread so cell keys compare 1:1
	history := readArchivedMethods(filepath.Dir(path))
	for i := range out {
		history.recover(&out[i].Cell, out[i].Asymmetry)
		history.recoverChurn(&out[i].Cell)
		if out[i].Cell.Workload == "latency" && out[i].Cell.Pacing == "" {
			out[i].Cell.Pacing = "spread"
		}
	}
	return out, nil
}

// truncate shortens s to at most n runes, appending an ellipsis when cut
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// unmatchedNote lists current cells with no baseline of the same identity, so a
// method change never reads as a clean comparison
func unmatchedNote(cells []string) string {
	if len(cells) == 0 {
		return ""
	}
	const shown = 20
	var b strings.Builder
	fmt.Fprintf(&b, "\nNOT COMPARED: %d current cells have no baseline with the same identity:", len(cells))
	for i, cell := range cells {
		if i == shown {
			fmt.Fprintf(&b, "\n  ... %d more", len(cells)-shown)
			break
		}
		b.WriteString("\n  " + cell)
	}
	return b.String()
}

// methodSuffix names the method axes that cellDesc omits
func methodSuffix(c result.Cell) string {
	var parts []string
	for _, m := range []string{engineMethod(c), echoMethod(c), placementMethod(c), keepAliveMethod(c), broadcastMethod(c)} {
		if m != "" {
			parts = append(parts, m)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " [" + strings.Join(parts, "; ") + "]"
}
