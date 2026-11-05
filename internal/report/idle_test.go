package report

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestIdleTransportSeparatesHistoricalMeasurements(t *testing.T) {
	legacy := result.Result{Cell: result.Cell{Lib: "maws-engine", Workload: "idle", Conns: 100},
		Status: result.OK, BytesPerConn: 400}
	current := legacy
	current.IdleTCPKeepAlive = result.IdleTCPKeepAliveDisabled
	current.BytesPerConn = 800
	summaries := aggregate([]result.Result{legacy, current})
	if len(summaries) != 2 || summaries[0].Reps != 1 || summaries[1].Reps != 1 {
		t.Fatalf("different transport policies pooled: %+v", summaries)
	}
	rows, varying := buildRows(summaries)
	if len(rows) != 2 || !varying["idle_tcp_keepalive"] {
		t.Fatalf("transport policies share a comparison row: %+v", rows)
	}
	if !strings.Contains(rowLabel(rows[0].cell, varying), "unspecified") ||
		!strings.Contains(rowLabel(rows[1].cell, varying), "off on client and server") {
		t.Fatal("mixed comparison does not disclose both transport policies")
	}
	currentRows, fixed := buildRows(summaries[1:])
	if !strings.Contains(fixedParamsCaption(currentRows, fixed), "off on client and server") {
		t.Fatal("current-only report omits transport policy")
	}
	footnotes := projectFootnotes(summaries[1:])
	if !strings.Contains(strings.Join(footnotes.Asymmetries, "\n"), "off on client and server") {
		t.Fatal("single-row report omits transport disclosure")
	}
	path := filepath.Join(t.TempDir(), "summary.csv")
	if err := writeSummaryCSV(path, summaries); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	records, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	column := -1
	for i, key := range records[0] {
		if key == "idle_tcp_keepalive" {
			column = i
		}
	}
	if column < 0 {
		t.Fatal("CSV omits transport policy")
	}
	policies := map[string]bool{}
	for _, record := range records[1:] {
		policies[record[column]] = true
	}
	if !policies[""] || !policies[result.IdleTCPKeepAliveDisabled] {
		t.Fatalf("CSV lost policy identity: %v", policies)
	}
}

func TestIdleOverviewDoesNotPoolTransportPolicies(t *testing.T) {
	var samples []result.Result
	for _, policy := range []string{"", result.IdleTCPKeepAliveDisabled} {
		for _, conns := range []int{100, 1000} {
			value := 400.0
			if policy != "" {
				value = 800
			}
			samples = append(samples, result.Result{
				Cell:   result.Cell{Lib: "maws-engine", Workload: "idle", Conns: conns, IdleTCPKeepAlive: policy},
				Status: result.OK, BytesPerConn: value, IdleConns: conns,
			})
		}
	}
	summaries := aggregate(samples)
	wv := projectWorkload("idle", summaries)
	groups := map[string]string{"maws-engine": groupEpoll}
	for _, relative := range []bool{false, true} {
		if _, _, ok := summaryChartFor(wv, groupEpoll, groups, nil, relative); ok {
			t.Fatal("overview mixes different idle transport policies")
		}
	}
	single := projectWorkload("idle", aggregate(samples[2:]))
	if _, _, ok := summaryChartFor(single, groupEpoll, groups, nil, false); !ok {
		t.Fatal("uniform idle policy lost its overview")
	}
	m := Project(summaries, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
	runClientAsserts(t, m, `
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads.find(w => w.key === "idle");
  for (const relative of [false, true]) {
    eq(T.summaryRowsFor(wv, "conns", new Set(), "event loop", relative, "maws-engine"), [],
       "the client must not collapse different transport policies into one point");
  }
  eq(T.chartRowsFor(wv, "bytes_per_conn", new Set(), "event loop", false, "").length, 4,
     "detail bars retain all four separately labeled measurements");
  const csv = T.buildCSV({ hidden: new Set(), sort: {}, rowFilter: "", baselines: MODEL.baselines, absolute: true });
  eq(csv.includes("idle_tcp_keepalive"), true, "HTML CSV declares the transport column");
  eq(csv.includes("disabled-both-endpoints"), true, "HTML CSV preserves the current transport policy");
};
`)
	runClientAsserts(t, Project(aggregate(samples[2:3]), Env{}, false, "", Options{BaseEpoll: "maws-engine"}), `
module.exports = function (T, MODEL, eq) {
  const csv = T.buildCSV({ hidden: new Set(), sort: {}, rowFilter: "", baselines: MODEL.baselines, absolute: true });
  eq(csv.includes("disabled-both-endpoints"), true, "single-row HTML CSV preserves the fixed transport policy");
};
`)
	runClientAsserts(t, Project(aggregate(samples[:1]), Env{}, false, "", Options{BaseEpoll: "maws-engine"}), `
module.exports = function (T, MODEL, eq) {
  const csv = T.buildCSV({ hidden: new Set(), sort: {}, rowFilter: "", baselines: MODEL.baselines, absolute: true });
  const lines = csv.split("\n");
  eq(lines[0].split(",")[3], "idle_tcp_keepalive", "unspecified idle CSV keeps the metadata column");
  eq(lines[1].split(",")[3], "", "unspecified idle CSV does not invent a transport policy");
};
`)
}
