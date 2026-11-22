package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

func compressionCell(lib string) result.Cell {
	settings := result.DeflateSettings{
		Codec: "compress/flate", Version: "go-test", Level: 1, ThresholdBytes: 1, WindowBits: 15,
	}
	return result.Cell{
		Lib: lib, Workload: "echo", Payload: "json", Size: 4096, Conns: 100, Compress: true,
		Compression: &result.CompressionProfile{Server: settings, Client: settings, ClientLibrary: "gorilla"},
	}
}

func TestCompressionIdentityPreservesLegacyAndOperatingPoints(t *testing.T) {
	known := compressionCell("maws-conn")
	legacy := known
	legacy.Compression = nil
	changed := compressionCell("maws-conn")
	changed.Compression.Server.SkipIfNotSmaller = true
	rows := []result.Result{
		{Cell: known, Status: result.OK},
		{Cell: legacy, Status: result.OK},
		{Cell: changed, Status: result.OK},
	}
	summaries := aggregate(rows)
	if len(summaries) != len(rows) {
		t.Fatalf("exact profiles merged: got %d cells, want %d", len(summaries), len(rows))
	}
	reportRows, varying := buildRows(summaries)
	if len(reportRows) != len(rows) || !varying["compression_exact"] {
		t.Fatalf("same-library profiles overwritten in comparison rows: rows=%d varying=%v", len(reportRows), varying)
	}
	labels := map[string]bool{}
	for _, row := range reportRows {
		label := rowLabel(row.cell, varying)
		if labels[label] {
			t.Errorf("exact profiles are indistinguishable to the reader: %q", label)
		}
		labels[label] = true
	}
	if got := compressionLabel(legacy); strings.Contains(got, "stdlib") || !strings.Contains(got, "unavailable") {
		t.Errorf("legacy profile was attributed to the current backend: %q", got)
	}
}

func TestCompressionCohortsMatchCodecWithoutHidingStackPolicies(t *testing.T) {
	maws := compressionCell("maws-conn")
	maws.Compression.Server.SkipIfNotSmaller = true
	gorilla := compressionCell("gorilla")
	gorilla.Compression.Server.ThresholdBytes = 0
	klauspost := compressionCell("maws-conn-klauspost")
	klauspost.Compression.Server.Codec = "github.com/klauspost/compress/flate"
	klauspost.Compression.Server.Version = "v-test"
	rows, _ := buildRows([]CellSummary{{Cell: maws}, {Cell: gorilla}, {Cell: klauspost}})
	if len(rows) != 2 {
		t.Fatalf("got %d cohorts, want stdlib and klauspost", len(rows))
	}
	for _, row := range rows {
		if _, ok := row.byLib["maws-conn"]; ok && len(row.byLib) != 2 {
			t.Errorf("stdlib operating point lost its peer: %+v", row.byLib)
		}
	}
	disclosure := compressionDisclosure(maws)
	for _, want := range []string{"compress/flate go-test", "level 1", "threshold 1B", "window 15", "no context takeover", "sends raw", "client gorilla"} {
		if !strings.Contains(disclosure, want) {
			t.Errorf("missing %q in disclosure %q", want, disclosure)
		}
	}
}

func TestCompressionArtifactsKeepConfigurationIdentity(t *testing.T) {
	first := compressionCell("maws-conn")
	second := compressionCell("maws-conn")
	second.Compression.Server.Version = "go-other"
	summary := func(c result.Cell) CellSummary {
		return CellSummary{Cell: c, Reps: 3, Status: "ok", Metrics: map[string]stat.Summary{
			"mean_ns": {Median: 10}, "mb_per_sec": {Median: 100},
			"b_per_op": {Median: 1}, "allocs_per_op": {Median: 1},
		}}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "benchmarks.txt")
	if err := writeBenchmarks(path, []CellSummary{summary(first), summary(second)}, Env{}, 2); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"go-test", "go-other"} {
		if !strings.Contains(string(data), "server=stdlib-"+version) {
			t.Errorf("benchstat lost version %q: %s", version, data)
		}
	}
	basePath, currentPath := filepath.Join(dir, "base.json"), filepath.Join(dir, "current.json")
	if err := writeSummaryJSON(basePath, []CellSummary{summary(first)}); err != nil {
		t.Fatal(err)
	}
	if err := writeSummaryJSON(currentPath, []CellSummary{summary(second)}); err != nil {
		t.Fatal(err)
	}
	regressed, message, err := Regress(basePath, currentPath, 10)
	if err != nil || regressed || !strings.Contains(message, "no comparable cells") {
		t.Fatalf("mismatched backends implied a successful regression check: %v %q %v", regressed, message, err)
	}
}

func TestCompressionInboundDecoderIsStackNotCohort(t *testing.T) {
	kp := func(c result.Cell) result.Cell {
		c.Compression.Server.Codec = "github.com/klauspost/compress/flate"
		c.Compression.Server.Version = "v-test"
		return c
	}
	maws := kp(compressionCell("maws-conn-klauspost"))
	maws.Compression.Server.Inbound = "maws"
	gws := kp(compressionCell("gws"))
	rows, _ := buildRows([]CellSummary{{Cell: maws}, {Cell: gws}})
	if len(rows) != 1 || len(rows[0].byLib) != 2 {
		t.Fatalf("inbound decoder split the klauspost cohort: %d rows", len(rows))
	}
	if got := compressionDisclosure(maws); !strings.Contains(got, "inbound decoded by maws's built-in inflater") {
		t.Errorf("maws disclosure does not name its inbound decoder: %q", got)
	}
	if got := compressionDisclosure(gws); !strings.Contains(got, "inbound decoded by the same codec") {
		t.Errorf("codec disclosure implies another decoder: %q", got)
	}
	// An archived record without the field stays a separate exact profile
	legacy := kp(compressionCell("maws-conn-klauspost"))
	if compressionKey(legacy) == compressionKey(maws) {
		t.Fatal("archived and current maws decoders share an exact profile")
	}
	exact, varying := buildRows([]CellSummary{{Cell: maws}, {Cell: legacy}})
	if len(exact) != 2 || rowLabel(exact[0].cell, varying) == rowLabel(exact[1].cell, varying) {
		t.Fatalf("archived and current decoders are indistinguishable: rows=%d varying=%v", len(exact), varying)
	}
}

func TestRegressNamesInboundDecoderExclusions(t *testing.T) {
	archived := compressionCell("maws-conn")
	current := compressionCell("maws-conn")
	current.Compression.Server.Inbound = "maws"
	summary := func(c result.Cell) CellSummary {
		return CellSummary{Cell: c, Reps: 3, Status: "ok", Metrics: map[string]stat.Summary{"mb_per_sec": {Median: 100}}}
	}
	dir := t.TempDir()
	basePath, currentPath := filepath.Join(dir, "base.json"), filepath.Join(dir, "current.json")
	if err := writeSummaryJSON(basePath, []CellSummary{summary(archived)}); err != nil {
		t.Fatal(err)
	}
	if err := writeSummaryJSON(currentPath, []CellSummary{summary(current)}); err != nil {
		t.Fatal(err)
	}
	regressed, message, err := Regress(basePath, currentPath, 10)
	if err != nil || regressed || !strings.Contains(message, "(inbound deflate decoder differs)") {
		t.Fatalf("exclusion not reported: %v %q %v", regressed, message, err)
	}
}

func TestCompressionRowsNameDifferentClients(t *testing.T) {
	first := compressionCell("maws-conn")
	second := compressionCell("maws-conn")
	second.Compression.ClientLibrary = "maws"
	rows, varying := buildRows([]CellSummary{{Cell: first}, {Cell: second}})
	if len(rows) != 2 || !varying["compression_client"] {
		t.Fatalf("client settings not represented as an axis: rows=%d varying=%v", len(rows), varying)
	}
	labels := map[string]bool{}
	for _, row := range rows {
		label := rowLabel(row.cell, varying)
		if labels[label] {
			t.Errorf("distinct client profiles have the same label: %q", label)
		}
		labels[label] = true
		if !strings.Contains(label, "client "+row.cell.Compression.ClientLibrary) {
			t.Errorf("row does not identify its client: %q", label)
		}
	}
}

func TestBroadcastHeadlineRanksTailAtCommonLoad(t *testing.T) {
	summary := func(lib string, p99, throughput float64) CellSummary {
		return CellSummary{Cell: result.Cell{Lib: lib, Workload: "broadcast", Rate: 100, Conns: 1000},
			Status: "ok", Reps: 3, Metrics: map[string]stat.Summary{
				"p99_ns":       {N: 3, Median: p99, CILo: p99, CIHi: p99},
				"msgs_per_sec": {N: 3, Median: throughput, CILo: throughput, CIHi: throughput},
			}}
	}
	m := Project([]CellSummary{summary("maws-engine", 1000, 99000), summary("nbio", 2000, 100000)}, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	tables := m.Workloads[0].Tables
	if tables[0].Metric.Metric != "p99_ns" || !tables[0].Rows[0].Cells["maws-engine"].IsBest {
		t.Fatalf("broadcast headline does not prefer delivery tail: %+v", tables[0])
	}
	if tables[1].Metric.Metric != "msgs_per_sec" || !tables[1].Rows[0].Cells["nbio"].IsBest {
		t.Fatalf("in-window throughput is not retained as supporting data: %+v", tables[1])
	}
}
