package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func latRep(rep int, st result.Status, p99 int64) result.Result {
	return result.Result{
		Cell:   result.Cell{Lib: "maws-engine", Workload: "latency", Payload: "random", Size: 65536, Conns: 1000, Rate: 10000},
		Rep:    rep,
		Status: st,
		P50:    p99 / 10, P99: p99, P999: p99 * 2,
		E2EP50: p99 / 8, E2EP99: p99 * 2, E2EP999: p99 * 3,
	}
}

// TestServerSaturatedRepsExcludedFromCleanStats pins that a server_saturated rep
// never feeds a cell's clean Metrics: they come from the OK reps alone
func TestServerSaturatedRepsExcludedFromCleanStats(t *testing.T) {
	subs := aggregate([]result.Result{
		latRep(0, result.OK, 2_000_000),
		latRep(1, result.ServerSaturated, 900_000_000), // queue depth, not latency
		latRep(2, result.OK, 4_000_000),
	})
	if len(subs) != 1 {
		t.Fatalf("aggregate produced %d cells, want 1", len(subs))
	}
	s := subs[0]
	if s.Status != string(result.OK) {
		t.Errorf("cell status = %q, want ok (OK reps present)", s.Status)
	}
	if s.Reps != 2 || s.NServerSat != 1 {
		t.Errorf("reps = %d, n_server_saturated = %d; want 2 and 1", s.Reps, s.NServerSat)
	}
	m, ok := s.Metrics["p99_ns"]
	if !ok {
		t.Fatal("missing p99_ns summary for the OK reps")
	}
	if m.N != 2 {
		t.Errorf("p99_ns summarised over %d samples, want 2 (OK reps only)", m.N)
	}
	if m.Max > 4_000_000 {
		t.Errorf("p99_ns max = %v: the saturated rep's 900ms leaked into clean stats", m.Max)
	}
}

// TestAllServerSaturatedCellIsNeverRankedOrShownClean pins the contract for an
// all-saturated cell: status server_saturated, no clean/bound metrics, unrankable,
// and rendered through the annotation path (no number, no bold)
func TestAllServerSaturatedCellIsNeverRankedOrShownClean(t *testing.T) {
	subs := aggregate([]result.Result{
		latRep(0, result.ServerSaturated, 900_000_000),
		latRep(1, result.ServerSaturated, 800_000_000),
	})
	s := subs[0]
	if s.Status != string(result.ServerSaturated) {
		t.Fatalf("cell status = %q, want server_saturated", s.Status)
	}
	if s.NServerSat != 2 || s.Reps != 0 {
		t.Errorf("n_server_saturated = %d, reps = %d; want 2 and 0", s.NServerSat, s.Reps)
	}
	if len(s.Metrics) != 0 {
		t.Errorf("clean Metrics = %v, want none for an all-saturated cell", s.Metrics)
	}
	if s.BoundMetrics != nil || s.UnderLoadMetrics != nil {
		t.Errorf("bound/under-load metrics must not be built from saturated reps (got %v / %v)",
			s.BoundMetrics, s.UnderLoadMetrics)
	}
	if _, _, ok := rankValue(s, "p99_ns"); ok {
		t.Error("rankValue ranked a server_saturated cell; it must be unrankable")
	}
	got := renderedCell("maws-engine", s, "p99_ns", false, true)
	if strings.Contains(got, "**") || strings.ContainsAny(got, "0123456789") {
		t.Errorf("rendered cell = %q: a saturated cell must render as an annotation, never a (bold) number", got)
	}
	// The annotation must be labeled: a bare "-" reads as a lib that never ran
	if !strings.Contains(got, "server_saturated") {
		t.Errorf("rendered cell = %q: an all-saturated cell must carry the server_saturated label", got)
	}

	// The per-cell CSV row must expose the saturated-rep count
	path := filepath.Join(t.TempDir(), "summary.csv")
	if err := writeSummaryCSV(path, subs); err != nil {
		t.Fatalf("writeSummaryCSV: %v", err)
	}
	csv, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(csv)), "\n")
	if !strings.Contains(lines[0], "n_server_saturated") {
		t.Errorf("CSV header must carry n_server_saturated, got %q", lines[0])
	}
	hdr, row := strings.Split(lines[0], ","), strings.Split(lines[1], ",")
	for i, col := range hdr {
		if col == "n_server_saturated" && row[i] != "2" {
			t.Errorf("n_server_saturated CSV cell = %q, want 2", row[i])
		}
	}
}

// TestServerSaturatedRepsCountTowardEffectiveN pins that saturated reps shrink
// the visible effective n: a 2-OK + 1-saturated cell renders [n=2/3]
func TestServerSaturatedRepsCountTowardEffectiveN(t *testing.T) {
	subs := aggregate([]result.Result{
		latRep(0, result.OK, 2_000_000),
		latRep(1, result.ServerSaturated, 900_000_000),
		latRep(2, result.OK, 4_000_000),
	})
	s := subs[0]
	if got := repsAttempted(s); got != 3 {
		t.Fatalf("repsAttempted = %d, want 3 (2 OK + 1 server_saturated)", got)
	}
	got := renderedCell("maws-engine", s, "p99_ns", false, true)
	if !strings.Contains(got, "[n=2/3]") {
		t.Errorf("cell with a saturated rep must show effective n [n=2/3], got %q", got)
	}
}

// TestLossyClientBoundRepsExcludedFromBounds pins that a client-bound rep with
// echo loss above the gate never supplies BoundMetrics: its truncated tail is
// optimistic and would break the one-sided-bound guarantee
func TestLossyClientBoundRepsExcludedFromBounds(t *testing.T) {
	cbRep := func(rep int, loss float64, e2ep99 int64) result.Result {
		return result.Result{
			Cell:   result.Cell{Lib: "coder", Workload: "latency", Payload: "random", Size: 65536, Conns: 100, Rate: 50000},
			Rep:    rep,
			Status: result.ClientBound,
			P50:    e2ep99 / 4, P99: e2ep99 / 2,
			E2EP50: e2ep99 / 2, E2EP99: e2ep99, E2EP999: e2ep99 * 2,
			EchoLossFrac: loss,
		}
	}

	// Mixed: the lossy rep's truncated (optimistic) tail must not soften the bound
	s := aggregate([]result.Result{
		cbRep(0, 0, 130_000_000),
		cbRep(1, 0.05, 60_000_000), // 5% echo loss: truncated tail
	})[0]
	if s.Status != string(result.ClientBound) {
		t.Fatalf("cell status = %q, want client_bound", s.Status)
	}
	m, ok := s.BoundMetrics["e2e_p99_ns"]
	if !ok {
		t.Fatal("lossless client-bound rep must still supply the e2e_p99_ns bound")
	}
	if m.N != 1 || m.Min != 130_000_000 {
		t.Errorf("bound summarised over N=%d min=%v; want N=1 min=1.3e8 (lossy rep excluded)", m.N, m.Min)
	}

	// All lossy: no rep supplies a sound bound, so the cell must be unrankable
	s2 := aggregate([]result.Result{
		cbRep(0, 0.05, 60_000_000),
		cbRep(1, 0.02, 70_000_000),
	})[0]
	if s2.BoundMetrics != nil {
		t.Errorf("BoundMetrics = %v, want nil when every client-bound rep has echo loss", s2.BoundMetrics)
	}
	if _, _, ok := rankValue(s2, "e2e_p99_ns"); ok {
		t.Error("rankValue ranked an all-lossy client-bound cell; it must be unrankable")
	}
	if s2.UnderLoadMetrics == nil {
		t.Error("display-only under-load metrics should survive for the annotation path")
	}
}

// TestRollupStatusServerSaturated pins the precedence: OK, fail, client-bound,
// server-saturated, skip
func TestRollupStatusServerSaturated(t *testing.T) {
	cases := []struct {
		ok, fail, cb, ss, skip int
		want                   string
	}{
		{ok: 1, ss: 4, want: "ok"},
		{fail: 1, ss: 4, want: "fail"},
		{cb: 1, ss: 4, want: "client_bound"},
		{ss: 5, want: "server_saturated"},
		{ss: 3, skip: 2, want: "server_saturated"},
		{skip: 5, want: "skip"},
	}
	for _, c := range cases {
		if got := rollupStatus(c.ok, c.fail, c.cb, c.ss, c.skip); got != c.want {
			t.Errorf("rollupStatus(%d,%d,%d,%d,%d) = %q, want %q",
				c.ok, c.fail, c.cb, c.ss, c.skip, got, c.want)
		}
	}
}
