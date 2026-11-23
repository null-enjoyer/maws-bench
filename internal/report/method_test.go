package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

func TestEngineMethodKeepsPeersAndSeparatesVariants(t *testing.T) {
	first := result.Cell{Lib: "maws-engine", Workload: "churn", Engine: &result.EngineMethod{Admission: "http", Spin: "default"}}
	second := first
	second.Engine = &result.EngineMethod{Admission: "direct", Spin: "disabled", Acceptors: 2}
	fib := result.Cell{Lib: "fib", Workload: "churn"}
	legacy := result.Cell{Lib: "maws-engine", Workload: "churn"}
	rows, _ := buildRows([]CellSummary{{Cell: second}, {Cell: fib}})
	if len(rows) != 1 || len(rows[0].byLib) != 2 {
		t.Fatalf("lost peer: %+v", rows)
	}
	summaries := aggregate([]result.Result{{Cell: first}, {Cell: second}, {Cell: legacy}})
	rows, varying := buildRows(summaries)
	if len(summaries) != 3 || len(rows) != 3 {
		t.Fatalf("collapsed Engine variants: %d summaries, %d rows", len(summaries), len(rows))
	}
	labels := map[string]bool{}
	for _, row := range rows {
		label := rowLabel(row.cell, varying)
		if labels[label] {
			t.Fatalf("indistinguishable labels: %s", label)
		}
		labels[label] = true
	}
}

func TestEngineDefaultSpinNamesResolvedBudget(t *testing.T) {
	cell := func(spin, budget string) result.Cell {
		return result.Cell{Lib: "maws-engine", Workload: "latency",
			Engine: &result.EngineMethod{Admission: "direct", Acceptors: 2, Workers: 8, Spin: spin, SpinBudget: budget}}
	}
	historical, before, after := cell("default", ""), cell("default", "128"), cell("default", "0")
	if got := engineMethod(before); got != "direct,2-reuseport,8-workers,default(128)-spin" {
		t.Fatal(got)
	}
	axes := map[string]bool{engineAxis(historical): true, engineAxis(before): true, engineAxis(after): true}
	if len(axes) != 3 {
		t.Fatalf("default spin merged across resolved budgets: %v", axes)
	}
	if got := engineMethod(cell("disabled", "0")); got != "direct,2-reuseport,8-workers,disabled-spin" {
		t.Fatalf("disabled label changed: %s", got)
	}
	if engineAxis(cell("128", "128")) == engineAxis(before) {
		t.Fatal("explicit count merged with default")
	}
}

func TestEchoMethodIdentityAndHistoricalControls(t *testing.T) {
	first := result.Cell{Lib: "fib", Workload: "echo", EchoLoadLibrary: "gorilla", EchoClient: "baseline"}
	second := first
	second.EchoClient = "small-buffered"
	third := first
	third.EchoLoadLibrary = "maws"
	old := result.Cell{Lib: "fib", Workload: "echo"}
	archive := archivedMethods{LoadClient: "gorilla"}
	archive.recover(&old, []string{"diagnostic: sequential small raw echo client"})
	if !strings.Contains(echoMethod(old), "prototype") {
		t.Fatal(echoMethod(old))
	}
	summaries := aggregate([]result.Result{{Cell: first}, {Cell: second}, {Cell: third}, {Cell: old}})
	rows, _ := buildRows(summaries)
	if len(rows) != 4 || len(summaries) != 4 {
		t.Fatalf("collapsed echo methods: %d rows, %d summaries", len(rows), len(summaries))
	}
	unknown := result.Cell{Lib: "maws-engine", Workload: "churn"}
	archive.recover(&unknown, nil)
	if engineMethod(unknown) != "" {
		t.Fatalf("inferred an unrecorded Engine default: %+v", unknown)
	}
	archive.Settings = map[string]string{"MAWS_DIAG_ACCEPTORS": "4", "MAWS_DIAG_ADMISSION": "direct"}
	archive.recover(&unknown, nil)
	if !strings.Contains(engineMethod(unknown), "acceptors=4") {
		t.Fatalf("lost archived settings: %+v", unknown)
	}
}

func TestUnknownEngineMethodsCannotRegressAcrossArchives(t *testing.T) {
	archive := func(rate float64) string {
		dir := t.TempDir()
		err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(`{"load_client":"gorilla"}`), 0600)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "summary.json")
		err = writeSummaryJSON(path, []CellSummary{{Cell: result.Cell{Lib: "maws-engine", Workload: "churn"}, Metrics: map[string]stat.Summary{"msgs_per_sec": {Median: rate, CILo: rate, CIHi: rate}}}})
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	regressed, msg, err := Regress(archive(220784), archive(145084), 5)
	if err != nil || regressed || !strings.Contains(msg, "no comparable cells") {
		t.Fatalf("unidentified methods compared: %v %q %v", regressed, msg, err)
	}
}

func TestMixedMethodOverviewCannotPoolCurves(t *testing.T) {
	a := result.Cell{Lib: "maws-engine", Workload: "echo", Size: 64, Engine: &result.EngineMethod{Admission: "http", Spin: "default"}, EchoClient: "baseline", EchoLoadLibrary: "gorilla"}
	b := a
	b.Size = 128
	b.Engine = &result.EngineMethod{Admission: "direct", Spin: "disabled", Acceptors: 2}
	ss := []CellSummary{{Cell: a}, {Cell: b}}
	wv := projectWorkload("echo", ss)
	if !wv.MixedMethods {
		t.Fatal("different Engine methods would share the overview curve")
	}
	notes := strings.Join(projectFootnotes(ss).Asymmetries, " ")
	for _, want := range []string{"http", "direct", "gorilla:baseline"} {
		if !strings.Contains(notes, want) {
			t.Errorf("%s missing from %q", want, notes)
		}
	}
}

func TestArchivedNativeMethodRemainsReadable(t *testing.T) {
	var c result.Cell
	if err := json.Unmarshal([]byte(`{"lib":"maws-engine","workload":"churn","engine":{"admission":"native","acceptors":2,"workers":16,"spin":"disabled"}}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.Engine.ValidAdmission() {
		t.Fatal("archived admission accepted for execution")
	}
	if got := engineMethod(c); got != "native,2-reuseport,16-workers,disabled-spin" {
		t.Fatal(got)
	}
	direct := c
	direct.Engine = &result.EngineMethod{Admission: "direct", Acceptors: 2, Workers: 16, Spin: "disabled"}
	if engineAxis(c) == engineAxis(direct) {
		t.Fatal("archived native merged with direct")
	}
	summaries := aggregate([]result.Result{{Cell: c}, {Cell: direct}})
	rows, varying := buildRows(summaries)
	if len(rows) != 2 {
		t.Fatalf("lost archived mode: %+v", rows)
	}
	labels := []string{}
	for _, row := range rows {
		labels = append(labels, rowLabel(row.cell, varying))
	}
	if !strings.Contains(strings.Join(labels, " "), "native") {
		t.Fatal(labels)
	}
}

func TestPlacementSeparatesRowsAndKeepsHistoricalKey(t *testing.T) {
	old := result.Cell{Lib: "fib", Workload: "echo", Size: 1024}
	placed := old
	placed.Placement = &result.Placement{Policy: result.PlacementExplicit, ServerCPUs: "4-7,20-23", LoadCPUs: "8-15,24-31", ServerGOMAXPROCS: 8, LoadGOMAXPROCS: 16}
	other := old
	other.Placement = &result.Placement{Policy: result.PlacementExplicit, ServerCPUs: "4-5,20-21", LoadCPUs: "8-15,24-31", ServerGOMAXPROCS: 4, LoadGOMAXPROCS: 16}
	if cellKey(old) != cellKey(result.Cell{Lib: "fib", Workload: "echo", Size: 1024}) || strings.Contains(cellKey(old), "placement") {
		t.Fatalf("historical key changed: %s", cellKey(old))
	}
	summaries := aggregate([]result.Result{{Cell: old}, {Cell: placed}, {Cell: other}})
	rows, varying := buildRows(summaries)
	if len(summaries) != 3 || len(rows) != 3 || !varying["placement"] {
		t.Fatalf("merged placements: %d summaries, %d rows, %v", len(summaries), len(rows), varying)
	}
	labels := map[string]bool{}
	for _, row := range rows {
		labels[rowLabel(row.cell, varying)] = true
	}
	if len(labels) != 3 {
		t.Fatalf("indistinguishable placement labels: %v", labels)
	}
}

// placedOutputCells mirrors the mixed2 archive: one echo method, placed and unplaced runs
func placedOutputCells() []CellSummary {
	var out []CellSummary
	for _, lib := range []string{"fib", "gws"} {
		for _, placed := range []bool{false, true} {
			c := result.Cell{Lib: lib, Workload: "echo", Payload: "random", Size: 1024, Conns: 10000, EchoClient: "small-buffered", EchoLoadLibrary: "gorilla"}
			rate := 1161.0
			if placed {
				c.Placement = &result.Placement{Policy: result.PlacementExplicit, ServerCPUs: "4-7,20-23", LoadCPUs: "8-15,24-31", ServerGOMAXPROCS: 8, LoadGOMAXPROCS: 16}
				rate = 290
			}
			out = append(out, CellSummary{Cell: c, Reps: 3, Status: "ok", Metrics: map[string]stat.Summary{
				"mean_ns": {Median: 10}, "mb_per_sec": {Median: rate, CILo: rate, CIHi: rate}, "msgs_per_sec": {Median: rate, CILo: rate, CIHi: rate},
				"b_per_op": {Median: 1}, "allocs_per_op": {Median: 1},
			}})
		}
	}
	return out
}

func TestPlacementKeepsReportOutputsSeparate(t *testing.T) {
	summaries := placedOutputCells()
	if wv := projectWorkload("echo", summaries); !wv.MixedMethods {
		t.Fatal("placed and unplaced rows share overview curves")
	}
	dir := t.TempDir()
	bench := filepath.Join(dir, "benchmarks.txt")
	if err := writeBenchmarks(bench, summaries, Env{}, 32); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(bench)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if name, _, ok := strings.Cut(line, "\t"); ok && strings.HasPrefix(name, "Benchmark") {
			if names[name] {
				t.Fatalf("benchstat pools %s", name)
			}
			names[name] = true
			if strings.Contains(name, "placement=") != strings.HasSuffix(name, "-8") {
				t.Fatalf("GOMAXPROCS suffix does not follow placement: %s", name)
			}
		}
	}
	if len(names) != 4 {
		t.Fatalf("benchmark names: %v", names)
	}
	csvPath := filepath.Join(dir, "summary.csv")
	if err := writeSummaryCSV(csvPath, summaries); err != nil {
		t.Fatal(err)
	}
	csvData, err := os.ReadFile(csvPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.SplitN(string(csvData), "\n", 2)[0], ",placement,") || !strings.Contains(string(csvData), "server=4-7") {
		t.Fatal("summary.csv omits placement")
	}
}

func TestRegressListsUnmatchedPlacement(t *testing.T) {
	write := func(summaries []CellSummary) string {
		path := filepath.Join(t.TempDir(), "summary.json")
		if err := writeSummaryJSON(path, summaries); err != nil {
			t.Fatal(err)
		}
		return path
	}
	all := placedOutputCells()
	unplaced := []CellSummary{all[0], all[2]}
	regressed, msg, err := Regress(write(unplaced), write(all), 5)
	if err != nil || regressed || !strings.Contains(msg, "among 2 comparable cells") || !strings.Contains(msg, "NOT COMPARED: 2 current cells") || !strings.Contains(msg, "server=4-7") {
		t.Fatalf("%v %s %v", regressed, msg, err)
	}
	regressed, msg, err = Regress(write(unplaced), write([]CellSummary{all[1], all[3]}), 5)
	if err != nil || regressed || !strings.Contains(msg, "no comparable cells") || !strings.Contains(msg, "NOT COMPARED: 2") {
		t.Fatalf("%v %s %v", regressed, msg, err)
	}
}

func TestServerKeepAliveSeparatesRowsAndKeepsHistoricalKey(t *testing.T) {
	old := result.Cell{Lib: "fib", Workload: "churn"}
	key := cellKey(old)
	var results []result.Result
	for _, policy := range []string{"", result.KeepAliveAdapterDefault, result.KeepAliveDisabled} {
		c := old
		c.ServerTCPKeepAlive = policy
		results = append(results, result.Result{Cell: c})
	}
	if cellKey(results[0].Cell) != key || strings.Contains(key, "keepalive") {
		t.Fatalf("historical key changed: %s", key)
	}
	summaries := aggregate(results)
	rows, varying := buildRows(summaries)
	if len(summaries) != 3 || len(rows) != 3 || !varying["server_keepalive"] {
		t.Fatalf("merged keepalive policies: %d summaries, %d rows", len(summaries), len(rows))
	}
	labels := map[string]bool{}
	for _, row := range rows {
		labels[rowLabel(row.cell, varying)] = true
	}
	if len(labels) != 3 {
		t.Fatalf("indistinguishable labels: %v", labels)
	}
}

func TestRegressSeparatesRecordedMethods(t *testing.T) {
	write := func(c result.Cell, rate float64) string {
		path := filepath.Join(t.TempDir(), "summary.json")
		s := CellSummary{Cell: c, Metrics: map[string]stat.Summary{"msgs_per_sec": {Median: rate, CILo: rate, CIHi: rate}}}
		if err := writeSummaryJSON(path, []CellSummary{s}); err != nil {
			t.Fatal(err)
		}
		return path
	}
	profile := &result.CompressionProfile{Server: result.DeflateSettings{Codec: "github.com/klauspost/compress/flate"}, ClientLibrary: "gorilla"}
	historical := result.Cell{Lib: "gws", Workload: "echo", Compress: true, Compression: profile}
	placed := historical
	placed.Placement = &result.Placement{Policy: result.PlacementExplicit, ServerCPUs: "4-7,20-23", LoadCPUs: "8-15,24-31", ServerGOMAXPROCS: 8, LoadGOMAXPROCS: 16}
	keepAlive := historical
	keepAlive.ServerTCPKeepAlive = result.KeepAliveDisabled
	for name, current := range map[string]result.Cell{"placement": placed, "keepalive": keepAlive} {
		regressed, msg, err := Regress(write(historical, 100), write(current, 50), 5)
		if err != nil || regressed || !strings.Contains(msg, "no comparable cells") || !strings.Contains(msg, "NOT COMPARED: 1 current cells") {
			t.Fatalf("%s: %v %s %v", name, regressed, msg, err)
		}
	}
	if regressed, msg, err := Regress(write(keepAlive, 100), write(keepAlive, 50), 5); err != nil || !regressed {
		t.Fatalf("identical recorded method not compared: %v %s %v", regressed, msg, err)
	}
}

// TestParallelPreparedBroadcastStaysOutOfCohorts keeps gws's parallel prepared
// fan-out out of the rows that rank serial prepared facilities across libraries
func TestParallelPreparedBroadcastStaysOutOfCohorts(t *testing.T) {
	base := result.Cell{Workload: "broadcast", Size: 16 << 10, Conns: 2000, Rate: 10, BroadcastMethod: result.BroadcastPrepared}
	var summaries []CellSummary
	for _, lib := range []string{"fib", "gorilla", "maws-engine", "gws"} {
		c := base
		c.Lib = lib
		c.BroadcastParallel = lib == "gws"
		summaries = append(summaries, CellSummary{Cell: c})
	}
	gwsWrite := base
	gwsWrite.Lib, gwsWrite.BroadcastMethod = "gws", result.BroadcastWriteMessage
	summaries = append(summaries, CellSummary{Cell: gwsWrite})
	rows, varying := buildRows(summaries)
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want serial prepared, parallel prepared and write-message", len(rows))
	}
	for _, row := range rows {
		libs := map[string]bool{}
		for _, s := range row.byLib {
			libs[s.Cell.Lib] = true
		}
		label := rowLabel(row.cell, varying)
		if row.cell.BroadcastParallel {
			if len(libs) != 1 || !libs["gws"] || !strings.Contains(label, "compress-once plus parallel fan-out") {
				t.Fatalf("parallel row %q pools %v", label, libs)
			}
		} else if row.cell.BroadcastMethod == result.BroadcastPrepared && (libs["gws"] || len(libs) != 3) {
			t.Fatalf("serial prepared row %q holds %v", label, libs)
		}
	}
}

func TestBroadcastMethodSeparatesRowsAndKeepsHistoricalKey(t *testing.T) {
	old := result.Cell{Lib: "fib", Workload: "broadcast", Size: 16 << 10, Conns: 1000}
	key := cellKey(old)
	var results []result.Result
	for _, method := range []string{"", result.BroadcastWriteMessage, result.BroadcastPrepared} {
		c := old
		c.BroadcastMethod = method
		results = append(results, result.Result{Cell: c})
	}
	if strings.Contains(key, "broadcast=") {
		t.Fatalf("historical key changed: %s", key)
	}
	summaries := aggregate(results)
	rows, varying := buildRows(summaries)
	if len(summaries) != 3 || len(rows) != 3 || !varying["broadcast_method"] {
		t.Fatalf("merged broadcast methods: %d summaries, %d rows", len(summaries), len(rows))
	}
	labels := map[string]bool{}
	for _, row := range rows {
		labels[rowLabel(row.cell, varying)] = true
	}
	if len(labels) != 3 {
		t.Fatalf("indistinguishable labels: %v", labels)
	}
	prepared := results[2].Cell
	prepared.BroadcastFacility = "fib websocket.NewPreparedMessage"
	notes := strings.Join(projectFootnotes([]CellSummary{{Cell: prepared}}).Asymmetries, " ")
	if !strings.Contains(notes, "fib prepared broadcast uses fib websocket.NewPreparedMessage") {
		t.Fatalf("footnotes omit the facility: %s", notes)
	}
	if !strings.Contains(methodSuffix(prepared), "broadcast prepared") {
		t.Fatalf("regress suffix %q omits the broadcast method", methodSuffix(prepared))
	}
	path := func(c result.Cell, rate float64) string {
		p := filepath.Join(t.TempDir(), "summary.json")
		s := CellSummary{Cell: c, Metrics: map[string]stat.Summary{"msgs_per_sec": {Median: rate, CILo: rate, CIHi: rate}}}
		if err := writeSummaryJSON(p, []CellSummary{s}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write := results[1].Cell
	if regressed, msg, err := Regress(path(write, 100), path(prepared, 50), 5); err != nil || regressed || !strings.Contains(msg, "no comparable cells") {
		t.Fatalf("write-message and prepared compared: %v %s %v", regressed, msg, err)
	}
}

// TestBroadcastFanoutSeparatesRows keeps serial, parallel and probed broadcast
// cells in their own rows and regress keys, and names the fan-out in labels
func TestBroadcastFanoutSeparatesRows(t *testing.T) {
	base := result.Cell{Lib: "maws-engine", Workload: "broadcast", Size: 256, Conns: 50000, Rate: 1, BroadcastMethod: result.BroadcastWriteMessage}
	var results []result.Result
	for _, variant := range []struct {
		fanout string
		queue  int
		probes int
	}{{"", 0, 0}, {result.BroadcastFanoutSerial, 0, 0}, {"parallel-8", 16, 0}, {"parallel-4", 16, 0}, {"parallel-8", 32, 0}, {"parallel-8", 16, 16}} {
		c := base
		c.BroadcastFanout, c.BroadcastFanoutQueue, c.BroadcastProbes = variant.fanout, variant.queue, variant.probes
		results = append(results, result.Result{Cell: c})
	}
	if strings.Contains(cellKey(base), "fanout=") {
		t.Fatalf("unrecorded fan-out changed the key: %s", cellKey(base))
	}
	summaries := aggregate(results)
	rows, varying := buildRows(summaries)
	if len(summaries) != len(results) || len(rows) != len(results) || !varying["broadcast_method"] {
		t.Fatalf("merged fan-out methods: %d summaries, %d rows", len(summaries), len(rows))
	}
	labels := map[string]bool{}
	for _, row := range rows {
		labels[rowLabel(row.cell, varying)] = true
	}
	if len(labels) != len(results) {
		t.Fatalf("indistinguishable labels: %v", labels)
	}
	parallel := results[2].Cell
	if broadcastProbes(base) != "" || broadcastProbes(results[1].Cell) != "0" {
		t.Fatalf("CSV probes: historical %q, recorded %q", broadcastProbes(base), broadcastProbes(results[1].Cell))
	}
	if m := methodSuffix(parallel); !strings.Contains(m, "parallel-8 (queue 16) application fan-out") {
		t.Fatalf("regress suffix %q omits the fan-out", m)
	}
	notes := strings.Join(projectFootnotes([]CellSummary{{Cell: parallel}}).Asymmetries, " ")
	if !strings.Contains(notes, "parallel-8 application fan-out") || !strings.Contains(notes, "returns after enqueuing") || !strings.Contains(notes, "blocks that loop") {
		t.Fatalf("footnotes omit the fan-out contract: %s", notes)
	}
	path := func(c result.Cell) string {
		p := filepath.Join(t.TempDir(), "summary.json")
		s := CellSummary{Cell: c, Metrics: map[string]stat.Summary{"msgs_per_sec": {Median: 1, CILo: 1, CIHi: 1}}}
		if err := writeSummaryJSON(p, []CellSummary{s}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if regressed, msg, err := Regress(path(results[1].Cell), path(parallel), 5); err != nil || regressed || !strings.Contains(msg, "no comparable cells") {
		t.Fatalf("serial and parallel compared: %v %s %v", regressed, msg, err)
	}
}
