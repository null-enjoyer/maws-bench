package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// ptrF is a small helper for *float64 cell values
func ptrF(v float64) *float64 { return &v }

// fixturePalette stands in for the shipped colors: block of bench/presets.yml (the report
// package holds no palette of its own, it takes one through Options.Colors). A family (base +
// -stream) shares one hex, which the per-panel distinctness assertion below needs
var fixturePalette = map[string]string{
	"maws-engine":    "#ef4444",
	"maws-conn":      "#ef4444",
	"maws-stream":    "#ef4444",
	"gws":            "#3b82f6",
	"nbio":           "#a855f7",
	"gorilla":        "#f59e0b",
	"gorilla-stream": "#f59e0b",
	"coder":          "#14b8a6",
	"coder-stream":   "#14b8a6",
	"gobwas":         "#84cc16",
}

// allTenLibs is a representative ten-provider fixture, including three ungrouped
// -stream variants. Colors come from fixturePalette through libColor, the same
// lookup Project uses, to exercise per-panel color-collision assertions.
var allTenLibs = []LibraryDef{
	{Key: "maws-engine", Label: "maws-engine", Group: groupEpoll, Color: libColor("maws-engine", fixturePalette)},
	{Key: "nbio", Label: "nbio", Group: groupEpoll, Color: libColor("nbio", fixturePalette)},
	{Key: "maws-conn", Label: "maws-conn", Group: groupGPC, Color: libColor("maws-conn", fixturePalette)},
	{Key: "gorilla", Label: "gorilla", Group: groupGPC, Color: libColor("gorilla", fixturePalette)},
	{Key: "coder", Label: "coder", Group: groupGPC, Color: libColor("coder", fixturePalette)},
	{Key: "gws", Label: "gws", Group: groupGPC, Color: libColor("gws", fixturePalette)},
	{Key: "gobwas", Label: "gobwas", Group: groupGPC, Color: libColor("gobwas", fixturePalette)},
	{Key: "maws-stream", Label: "maws-stream", Color: libColor("maws-stream", fixturePalette)},
	{Key: "gorilla-stream", Label: "gorilla-stream", Color: libColor("gorilla-stream", fixturePalette)},
	{Key: "coder-stream", Label: "coder-stream", Color: libColor("coder-stream", fixturePalette)},
}

// allTenCols is the ordered column key list matching allTenLibs
var allTenCols = func() []string {
	c := make([]string, len(allTenLibs))
	for i, l := range allTenLibs {
		c[i] = l.Key
	}
	return c
}()

// smokeModel builds a structurally complete Model over the ten-provider fixture, exercising the
// honesty-critical shapes the HTML shell must handle:
//   - echo headline table: chart-eligible clean cells, a sound-ceiling bound cell with a Plot, non-comparable (Plot == nil) cells
//   - echo supporting table (p99_ns): Plot cells in one group only, exercising per-(table, group) panel suppression
//   - idle: its cells carry Plot (idle charts like any other table)
//   - a cell whose Core and Reason carry a literal "</script>" and a U+2028 separator (adversarial input the embed must not break on)
func smokeModel() Model {
	evilCore := `9.9 </script><script>alert(1)</script>` + " tail"

	// echo headline row 1: every library present and chart-eligible (clean OK)
	row1 := map[string]Cell{}
	for i, l := range allTenLibs {
		v := 9.8 - float64(i)*0.3
		row1[l.Key] = Cell{
			Lib: l.Key, Present: true, Value: ptrF(v), Core: fmtF(v),
			IsBest: l.Key == "maws-engine",
			Plot:   &PlotPoint{Value: v, CILo: v - 0.1, CIHi: v + 0.1},
		}
	}
	// echo headline row 2: a sound-ceiling bound cell (chart-eligible, capped marker),
	// a bimodal cell (no Plot), an adversarial saturated cell (no Plot), the rest clean
	row2 := map[string]Cell{}
	for i, l := range allTenLibs {
		switch l.Key {
		case "maws-engine":
			row2[l.Key] = Cell{Lib: l.Key, Present: true, Value: ptrF(7.1), Core: "7.1 (ceiling)", Bound: "ceiling",
				Plot: &PlotPoint{Value: 7.1, CILo: 7.0, CIHi: 7.2, Bound: "ceiling"}}
		case "gws":
			row2[l.Key] = Cell{Lib: l.Key, Present: true, Core: "hi | lo", Flags: []string{"bimodal"},
				Modes: &Bimodal{HiText: "hi", LoText: "lo", HiVal: 8, LoVal: 6}}
		case "nbio":
			row2[l.Key] = Cell{Lib: l.Key, Present: true, Core: evilCore, Reason: `saturated </script> boom`,
				Status: "server_saturated", Flags: []string{"saturated"}}
		default:
			v := 6.5 - float64(i)*0.2
			row2[l.Key] = Cell{Lib: l.Key, Present: true, Value: ptrF(v), Core: fmtF(v),
				Plot: &PlotPoint{Value: v, CILo: v - 0.1, CIHi: v + 0.1}}
		}
	}
	// echo supporting table (p99_ns): Plot cells for the event-loop members only -
	// the Goroutine group and the ungrouped trailer have no cells here, so this
	// table must emit exactly one panel
	suppRow := map[string]Cell{}
	for i, l := range allTenLibs {
		if l.Group != groupEpoll {
			continue
		}
		v := 120.0 + float64(i)*5
		suppRow[l.Key] = Cell{Lib: l.Key, Present: true, Value: ptrF(v), Core: fmtF(v),
			Plot: &PlotPoint{Value: v, CILo: v - 2, CIHi: v + 2}}
	}
	// idle cells carry Plot -> idle emits chart specs like any other table
	idleRow := map[string]Cell{}
	for i, l := range allTenLibs {
		v := 1.0 + float64(i)*0.05
		idleRow[l.Key] = Cell{Lib: l.Key, Present: true, Value: ptrF(v * 1000), Core: fmtF(v) + "x",
			Plot: &PlotPoint{Value: v, CILo: v - 0.02, CIHi: v + 0.02}}
	}

	return Model{
		Kind:      ModelKind,
		Version:   ModelVersion,
		Env:       EnvBlock{HaveEnv: false},
		Legend:    []LegendEntry{},
		Groups:    []GroupDef{{Label: groupEpoll, Members: []string{"maws-engine", "nbio"}}, {Label: groupGPC, Members: []string{"maws-conn", "gorilla", "coder", "gws", "gobwas"}}},
		Libraries: allTenLibs,
		Glance:    []GlanceRow{},
		Workloads: []WorkloadView{
			{
				Key:      "echo",
				Title:    "Echo throughput",
				Headline: MetricDef{Metric: "throughput_mps", Label: "throughput", Unit: "Mmsg/s"},
				Columns:  allTenCols,
				Tables: []MetricTable{
					{
						Metric: MetricDef{Metric: "throughput_mps", Label: "throughput", Unit: "Mmsg/s"},
						Rows: []TableRow{
							{Label: "64B / 1 conns", Cells: row1},
							{Label: "1KB / 100 conns", Cells: row2},
						},
					},
					{
						Metric: MetricDef{Metric: "p99_ns", Label: "round-trip p99", LowerBetter: true},
						Rows:   []TableRow{{Label: "64B / 1 conns", Cells: suppRow}},
					},
				},
			},
			{
				Key:      "idle",
				Title:    "Idle footprint",
				Headline: MetricDef{Metric: "bytes_per_conn", Label: "bytes/conn", LowerBetter: true},
				Columns:  allTenCols,
				Tables: []MetricTable{
					{
						Metric: MetricDef{Metric: "bytes_per_conn", Label: "bytes/conn", LowerBetter: true},
						Rows:   []TableRow{{Label: "idle", Cells: idleRow}},
					},
				},
			},
		},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}
}

// fmtF is a test-only value formatter (the model normally carries pre-formatted Core
// text). It is fixture setup, not the client.
func fmtF(v float64) string { return fmt.Sprintf("%.1f", v) }

// countTablePlotCells counts the Plot != nil cells in one metric table restricted
// to a concurrency group ("" = the ungrouped trailer) - the exact set that may
// become a bar in that panel
func countTablePlotCells(m Model, wv WorkloadView, tbl MetricTable, grp string) int {
	groupOf := map[string]string{}
	for _, l := range m.Libraries {
		groupOf[l.Key] = l.Group
	}
	n := 0
	for _, tr := range tbl.Rows {
		for _, key := range wv.Columns {
			if groupOf[key] != grp {
				continue
			}
			if c, ok := tr.Cells[key]; ok && c.Plot != nil {
				n++
			}
		}
	}
	return n
}

// wantSpecSet enumerates the (workload, metric, group) triples that must emit a
// chart spec for a model: every table x group with at least one Plot cell
func wantSpecSet(m Model) map[string]bool {
	groups := []string{}
	for _, g := range m.Groups {
		groups = append(groups, g.Label)
	}
	groups = append(groups, "")
	want := map[string]bool{}
	for _, wv := range m.Workloads {
		for _, tbl := range wv.Tables {
			for _, grp := range groups {
				if countTablePlotCells(m, wv, tbl, grp) > 0 {
					want[wv.Key+"|"+tbl.Metric.Metric+"|"+grp] = true
				}
			}
		}
	}
	return want
}

// extractScriptBody returns the text between the open tag matching openPrefix and the
// next "</script>", or "" if not found. Used to pull the embedded model / spec JSON
// blocks back out of the rendered HTML exactly as a browser's parser would.
func extractScriptBody(html, openPrefix string) (string, bool) {
	i := strings.Index(html, openPrefix)
	if i < 0 {
		return "", false
	}
	// advance to the end of the opening tag
	gt := strings.Index(html[i:], ">")
	if gt < 0 {
		return "", false
	}
	start := i + gt + 1
	end := strings.Index(html[start:], "</script>")
	if end < 0 {
		return "", false
	}
	return html[start : start+end], true
}

// TestRenderHTMLModelRoundTrips verifies the embedded model parses back into an equal Model via
// encoding/json, and the self-contained property (all runtimes inlined, no external fetch)
func TestRenderHTMLModelRoundTrips(t *testing.T) {
	m := smokeModel()
	out, err := RenderHTML(m)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	html := string(out)

	body, ok := extractScriptBody(html, `<script type="application/json" id="report-model"`)
	if !ok {
		t.Fatal("no report-model script block found")
	}
	var got Model
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("embedded model does not parse as JSON: %v", err)
	}
	if !reflect.DeepEqual(got, m) {
		t.Errorf("round-tripped model != original.\ngot:  %#v\nwant: %#v", got, m)
	}
}

// TestRenderHTMLRuntimesInLoadOrder verifies the four vendored runtimes are all
// inlined, in dependency order (vega -> vega-lite -> vega-embed -> alpine), and that
// nothing is fetched from the network
func TestRenderHTMLRuntimesInLoadOrder(t *testing.T) {
	out, err := RenderHTML(smokeModel())
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	html := string(out)

	if strings.Contains(runtimeLicenseNotices, "*/") || strings.Contains(strings.ToLower(runtimeLicenseNotices), "</script") {
		t.Fatal("runtime license notices would terminate their script comment")
	}
	if !strings.Contains(html, "/*!\n"+runtimeLicenseNotices+"\n*/") {
		t.Fatal("complete runtime license notices missing from standalone report")
	}
	for _, attribution := range []string{
		"fast-json-patch 3.1.1", "Joachim Wester", "Isaac Z. Schlueter",
		"Michael Bostock", "Evgeny Poberezkin", "James Halliday", "Google LLC",
		"Apache Commons Math", "Ariya Hidayat", "Jason Davies",
	} {
		if !strings.Contains(runtimeLicenseNotices, attribution) {
			t.Errorf("bundled-source attribution missing: %s", attribution)
		}
	}

	// A byte marker unique to each runtime (present in each minified bundle).
	// The chart-spec blocks earlier in the document contain "vega-lite" (the schema
	// URL), so the ordering check scans only the runtime region. "vega-bindings" is
	// unique to the vega core bundle (the first inlined runtime), so the region
	// starts there - everything before it (model + spec blocks) is excluded.
	regionStart := strings.Index(html, "vega-bindings")
	if regionStart < 0 {
		t.Fatal("vega core runtime not inlined (marker vega-bindings missing)")
	}
	region := html[regionStart:]

	markers := []struct{ name, needle string }{
		{"vega", "vega-bindings"},    // present only in the vega core bundle
		{"vega-lite", "vega-lite"},   // first appears in the vega-lite bundle
		{"vega-embed", "vega-embed"}, // first appears in the vega-embed bundle
		{"alpine", "3.17.5"},         // alpine embeds its version literal
	}
	positions := make([]int, len(markers))
	for i, mk := range markers {
		p := strings.Index(region, mk.needle)
		if p < 0 {
			t.Fatalf("runtime %s not inlined (marker %q missing)", mk.name, mk.needle)
		}
		positions[i] = p
	}
	for i := 1; i < len(positions); i++ {
		if positions[i] < positions[i-1] {
			t.Errorf("runtime %s appears before %s; load order violated", markers[i].name, markers[i-1].name)
		}
	}

	// No external fetch: no absolute http(s) src/href in the document
	for _, bad := range []string{`src="http://`, `src="https://`, `href="http://`, `href="https://`} {
		if strings.Contains(html, bad) {
			t.Errorf("external reference found (%q); report must be fully self-contained", bad)
		}
	}
}

// TestRenderHTMLScriptBreakoutIsNeutralized verifies a Core/Reason containing </script> does not
// break the embedded block: after round-trip the value survives intact and the raw "</script>" must
// not appear inside the model block
func TestRenderHTMLScriptBreakoutIsNeutralized(t *testing.T) {
	m := smokeModel()
	out, err := RenderHTML(m)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	html := string(out)

	body, ok := extractScriptBody(html, `<script type="application/json" id="report-model"`)
	if !ok {
		t.Fatal("no report-model script block found")
	}
	// The extracted body ends at the first </script>; if the payload broke out, the
	// body would be truncated and would not parse / not contain the tail marker
	if strings.Contains(body, "</script>") {
		t.Fatal("raw </script> leaked into the model block; embedding is unsafe")
	}
	var got Model
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("model block truncated/corrupted by breakout: %v", err)
	}
	// The adversarial Core must survive verbatim through the round-trip
	gotCore := got.Workloads[0].Tables[0].Rows[1].Cells["nbio"].Core
	wantCore := m.Workloads[0].Tables[0].Rows[1].Cells["nbio"].Core
	if gotCore != wantCore {
		t.Errorf("adversarial Core mangled: got %q want %q", gotCore, wantCore)
	}
	if !strings.Contains(gotCore, "</script>") || !strings.Contains(gotCore, " ") {
		t.Errorf("adversarial Core lost its </script> or U+2028: %q", gotCore)
	}
	// U+2028 / U+2029 must be escaped (not present raw) in the serialized block
	if strings.ContainsRune(body, ' ') || strings.ContainsRune(body, ' ') {
		t.Error("raw U+2028/U+2029 present in embedded JSON; must be escaped")
	}
}

// specAttr extracts a data attribute value from a chart-spec open tag
func specAttr(openTag, attr string) string {
	marker := attr + `="`
	i := strings.Index(openTag, marker)
	if i < 0 {
		return ""
	}
	rest := openTag[i+len(marker):]
	j := strings.Index(rest, `"`)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// TestRenderHTMLSpecPerTableAndGroup verifies exactly one chart spec per (workload, table, group)
// with chart-eligible cells and none without; each spec ships an empty inline "points" dataset,
// an xOffset encoding, the legend params, the shared opacity encoding, the bound-distinct
// fillOpacity, a rule (y/y2) CI layer, and a matching stable chart div
func TestRenderHTMLSpecPerTableAndGroup(t *testing.T) {
	m := smokeModel()
	out, err := RenderHTML(m)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	html := string(out)

	want := wantSpecSet(m)
	if len(want) == 0 {
		t.Fatal("test model has no eligible (table, group); fixture is wrong")
	}
	// Cover idle chart specs and an echo supporting table with one eligible group
	if !want["idle|bytes_per_conn|"+groupEpoll] {
		t.Fatal("fixture invariant broken: idle ratio cells must carry Plot (idle charts)")
	}
	if !want["echo|p99_ns|"+groupEpoll] || want["echo|p99_ns|"+groupGPC] || want["echo|p99_ns|"] {
		t.Fatal("fixture invariant broken: echo p99_ns must be chart-eligible in the event-loop group only")
	}

	// Pull every chart-spec block out of the HTML, keyed workload|metric|cgroup
	gotSpecs := map[string]map[string]any{}
	gotChartIDs := map[string]string{}
	rest := html
	for {
		i := strings.Index(rest, `<script type="application/json" class="chart-spec" `)
		if i < 0 {
			break
		}
		gt := strings.Index(rest[i:], ">")
		if gt < 0 {
			t.Fatal("chart-spec open tag not terminated")
		}
		openTag := rest[i : i+gt+1]
		key := specAttr(openTag, "data-workload") + "|" + specAttr(openTag, "data-metric") + "|" + specAttr(openTag, "data-cgroup")
		body, ok := extractScriptBody(rest[i:], `<script`)
		if !ok {
			t.Fatalf("chart-spec block for %q not terminated", key)
		}
		var spec map[string]any
		if err := json.Unmarshal([]byte(body), &spec); err != nil {
			t.Fatalf("chart spec for %q is not valid JSON: %v", key, err)
		}
		if _, dup := gotSpecs[key]; dup {
			t.Errorf("duplicate chart spec for %q", key)
		}
		gotSpecs[key] = spec
		gotChartIDs[key] = specAttr(openTag, "data-chart")
		rest = rest[i+len("<script"):]
	}

	// Exact set equality: a spec exists iff its (workload, table, group) has a
	// Plot cell
	for key := range want {
		if _, ok := gotSpecs[key]; !ok {
			t.Errorf("missing chart spec for eligible %q", key)
		}
	}
	for key := range gotSpecs {
		if !want[key] {
			t.Errorf("unexpected chart spec %q (no Plot cells there)", key)
		}
	}

	for key, spec := range gotSpecs {
		// The inline dataset is empty: the client pushes live rows after embed
		// (keeps report.html small with per-table specs)
		data, _ := spec["data"].(map[string]any)
		if data == nil {
			t.Errorf("spec %q has no named data block", key)
		} else {
			vals, isArr := data["values"].([]any)
			if !isArr {
				t.Errorf("spec %q data.values must be an ARRAY (empty), got %T", key, data["values"])
			} else if len(vals) != 0 {
				t.Errorf("spec %q inline data must be EMPTY, got %d rows", key, len(vals))
			}
		}

		// A stable chart div paired with the spec
		if id := gotChartIDs[key]; id == "" || !strings.Contains(html, `<div class="chart" id="chart-`+id+`"`) {
			t.Errorf("spec %q has no matching chart div (data-chart=%q)", key, gotChartIDs[key])
		}

		// xOffset encoding present (grouped bars)
		enc, _ := spec["encoding"].(map[string]any)
		if enc == nil || enc["xOffset"] == nil {
			t.Errorf("spec %q missing xOffset encoding (grouped bars): %v", key, spec["encoding"])
		}
		// Interactive-legend params (hoverLib pointerover-highlight +
		// isoLib click-isolate, both bind:"legend") and the shared top-level opacity
		// encoding that dims non-highlighted/non-isolated libraries. These compose
		// with (do not replace) the bound-distinct fillOpacity. Assert their presence
		// on every spec so the local hover/click legend interaction can't silently
		// regress. Selection params live on the bar layer (not spec top-level): in a
		// layered spec, top-level selection params duplicate their signals per layer
		// and Vega throws "Duplicate signal name". Gather from top-level and every
		// layer so the assertion tracks wherever the builder legitimately places them.
		var params []any
		if tp, ok := spec["params"].([]any); ok {
			params = append(params, tp...)
		}
		if layers, ok := spec["layer"].([]any); ok {
			for _, l := range layers {
				lm, _ := l.(map[string]any)
				if lp, ok := lm["params"].([]any); ok {
					params = append(params, lp...)
				}
			}
		}
		haveHover, haveIso := false, false
		for _, p := range params {
			pm, _ := p.(map[string]any)
			if pm == nil {
				continue
			}
			// hoverLib binds the legend with a pointerover stream ({"legend":
			// "pointerover"}); isoLib binds plain ("legend" = click). Accept both
			// shapes when checking the bind targets the legend.
			boundToLegend := false
			switch b := pm["bind"].(type) {
			case string:
				boundToLegend = b == "legend"
			case map[string]any:
				_, boundToLegend = b["legend"]
			}
			if !boundToLegend {
				continue
			}
			sel, _ := pm["select"].(map[string]any)
			switch pm["name"] {
			case "hoverLib":
				haveHover = sel != nil && sel["on"] == "pointerover" && sel["clear"] == "pointerout"
			case "isoLib":
				// plain-click toggle ("true"): every click toggles membership, no
				// shift needed (and none of the shift text-selection fallout)
				haveIso = sel != nil && sel["type"] == "point" && sel["toggle"] == "true"
			}
		}
		if !haveHover {
			t.Errorf("spec %q missing legend-bound hoverLib pointerover/pointerout param: %v", key, params)
		}
		if !haveIso {
			t.Errorf("spec %q missing legend-bound isoLib click-isolate param: %v", key, params)
		}
		if enc != nil {
			op, _ := enc["opacity"].(map[string]any)
			if op == nil || op["condition"] == nil {
				t.Errorf("spec %q missing shared top-level opacity encoding with param conditions: %v", key, enc["opacity"])
			}
			// fillOpacity must key on datum.bound independently of the shared opacity
			fo, _ := enc["fillOpacity"].(map[string]any)
			if fo == nil {
				// fillOpacity lives on the bar layer encoding, not top-level; check there
				if !layerHasBoundFillOpacity(spec) {
					t.Errorf("spec %q lost the bound-distinct fillOpacity (datum.bound) - opacity must compose with it, not replace it", key)
				}
			}
		}
		// A rule layer with y and y2 present (CI as a ranged mark, not errorbar)
		layers, _ := spec["layer"].([]any)
		foundRule := false
		for _, l := range layers {
			lm, _ := l.(map[string]any)
			if lm == nil {
				continue
			}
			mark := lm["mark"]
			isRule := false
			switch mv := mark.(type) {
			case string:
				isRule = mv == "rule"
			case map[string]any:
				isRule = mv["type"] == "rule"
			}
			if !isRule {
				continue
			}
			le, _ := lm["encoding"].(map[string]any)
			if le != nil && le["y"] != nil && le["y2"] != nil {
				foundRule = true
			}
		}
		if !foundRule {
			t.Errorf("spec %q missing a rule layer with y and y2 (CI error bars)", key)
		}
	}
}

// TestRenderHTMLSizeUnderTripwire checks the emitted file against an upper size bound
func TestRenderHTMLSizeUnderTripwire(t *testing.T) {
	out, err := RenderHTML(smokeModel())
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	if len(out) > htmlSizeTripwire {
		t.Errorf("report.html is %d bytes, over the %d-byte tripwire", len(out), htmlSizeTripwire)
	}
	if len(out) == 0 {
		t.Fatal("RenderHTML produced an empty file")
	}
}

// TestChartForEmptyTable pins the no-eligible-cells arm: a table with no Plot
// cells (or no rows at all) yields ok=false, so no spec and no chart div exist
func TestChartForEmptyTable(t *testing.T) {
	// A table with rows but no Plot cells yields ok=false (no chart div)
	wv := WorkloadView{
		Key:     "idle",
		Columns: []string{"a"},
		Tables: []MetricTable{{Rows: []TableRow{{Label: "r", Cells: map[string]Cell{
			"a": {Lib: "a", Present: true, Core: "x"}, // no Plot
		}}}}},
	}
	if _, ok := chartFor(wv, wv.Tables[0], "", nil, nil, false); ok {
		t.Error("chartFor on a Plot-free table must return ok=false")
	}
	// An empty table (degenerate model) also yields ok=false
	if _, ok := chartFor(WorkloadView{Key: "empty"}, MetricTable{}, "", nil, nil, false); ok {
		t.Error("chartFor on an empty table must return ok=false")
	}
}

// layerHasBoundFillOpacity reports whether a layer encodes fillOpacity from datum.bound
func layerHasBoundFillOpacity(spec map[string]any) bool {
	layers, _ := spec["layer"].([]any)
	for _, l := range layers {
		lm, _ := l.(map[string]any)
		if lm == nil {
			continue
		}
		le, _ := lm["encoding"].(map[string]any)
		if le == nil {
			continue
		}
		fo, _ := le["fillOpacity"].(map[string]any)
		if fo == nil {
			continue
		}
		cond, _ := fo["condition"].(map[string]any)
		if cond == nil {
			continue
		}
		if test, _ := cond["test"].(string); strings.Contains(test, "datum.bound") {
			return true
		}
	}
	return false
}

// TestMarshalModelForScriptStable checks the marshaled model is valid JSON, round-
// trips equal, and carries no raw U+2028/U+2029 (json.Marshal escapes them by default)
func TestMarshalModelForScriptStable(t *testing.T) {
	m := smokeModel()
	a, err := marshalModelForScript(m)
	if err != nil {
		t.Fatal(err)
	}
	// Feed it back: must be valid JSON and equal
	var back Model
	if err := json.Unmarshal(a, &back); err != nil {
		t.Fatalf("marshalModelForScript output not valid JSON: %v", err)
	}
	if !reflect.DeepEqual(back, m) {
		t.Error("marshalModelForScript round-trip changed the model")
	}
	// No raw separators remain
	if bytes.ContainsRune(a, ' ') || bytes.ContainsRune(a, ' ') {
		t.Error("marshalModelForScript left raw U+2028/U+2029")
	}
}

// libColorsFromModel returns the model palette used by chartFor
func libColorsFromModel(m Model) map[string]string {
	c := make(map[string]string, len(m.Libraries))
	for _, l := range m.Libraries {
		c[l.Key] = l.Color
	}
	return c
}

// TestChartColorScaleNoCollision verifies the family palette: family members share one color
// (maws == maws-engine == maws-stream, gorilla == gorilla-stream, coder == coder-stream), no present
// library is gray, and per-panel distinctness holds (no duplicate hex in a spec's color.scale.range).
// Global distinctness is not required (charts split per group, no panel holds two of one family)
func TestChartColorScaleNoCollision(t *testing.T) {
	m := smokeModel()

	// (a) the model palette: every present library has a non-empty, non-gray hex,
	// and each family (libFamily, the same key the model carries) shares exactly
	// one color
	colorOf := map[string]string{}
	famColor := map[string]string{}
	famMember := map[string]string{}
	for _, l := range m.Libraries {
		if l.Color == "" {
			t.Errorf("library %q has no Color", l.Key)
		}
		if l.Color == defaultLibColor {
			t.Errorf("configured library %q uses the gray unconfigured-key fallback", l.Key)
		}
		colorOf[l.Key] = l.Color
		fam := libFamily(l.Key)
		if prev, ok := famColor[fam]; ok && prev != l.Color {
			t.Errorf("family %s: %q wears %s but %q wears %s; a family shares ONE color",
				fam, l.Key, l.Color, famMember[fam], prev)
		}
		famColor[fam], famMember[fam] = l.Color, l.Key
	}

	// (b) per-panel distinctness: every generated (workload, table, group) spec's
	// color.scale.range must equal the model colors of its domain libraries, in
	// order, with no duplicate hex within the panel
	libColors := libColorsFromModel(m)
	libGroups := map[string]string{}
	for _, l := range m.Libraries {
		libGroups[l.Key] = l.Group
	}
	groups := []string{}
	for _, g := range m.Groups {
		groups = append(groups, g.Label)
	}
	groups = append(groups, "")
	checked := 0
	for _, wv := range m.Workloads {
		for _, tbl := range wv.Tables {
			for _, grp := range groups {
				spec, ok := chartFor(wv, tbl, grp, libGroups, libColors, false)
				if !ok {
					continue
				}
				checked++
				where := wv.Key + "/" + tbl.Metric.Metric + "/" + grp
				if spec.Encoding.Color == nil || spec.Encoding.Color.Scale == nil {
					t.Fatalf("%s: chart spec has no color.scale", where)
				}
				domain := spec.Encoding.Color.Scale.Domain
				rng := spec.Encoding.Color.Scale.Range
				if len(domain) != len(rng) {
					t.Fatalf("%s: domain/range length mismatch %d vs %d", where, len(domain), len(rng))
				}
				// The domain is display labels, so map a
				// label back to its model color the same way the renderer does
				colorByLabel := map[string]string{}
				for k, c := range libColors {
					colorByLabel[libLabel(k)] = c
				}
				rseen := map[string]string{}
				for i, label := range domain {
					if rng[i] != colorByLabel[label] {
						t.Errorf("%s lib %q: scale range %s != model color %s", where, label, rng[i], colorByLabel[label])
					}
					if prev, dup := rseen[rng[i]]; dup {
						t.Errorf("%s: in-panel hex collision %s (%q and %q)", where, rng[i], prev, label)
					}
					rseen[rng[i]] = label
				}
				if len(domain) < 2 {
					t.Errorf("%s: expected a multi-library panel domain, got %d", where, len(domain))
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no chart-eligible panel in the fixture; nothing was checked")
	}
}

// TestChartOpacityHasNoMAWSExemption verifies maws dims/isolates like every other library: the
// shared opacity condition list has no datum.lib test naming maws, only the datum-independent
// isoLib/hoverLib selection-signal arms
func TestChartOpacityHasNoMAWSExemption(t *testing.T) {
	m := smokeModel()
	libColors := libColorsFromModel(m)
	checked := 0
	for _, wv := range m.Workloads {
		for _, tbl := range wv.Tables {
			spec, ok := chartFor(wv, tbl, "", nil, libColors, false)
			if !ok {
				continue
			}
			checked++
			where := wv.Key + "/" + tbl.Metric.Metric
			op := spec.Encoding.Opacity
			if op == nil || len(op.Condition) == 0 {
				t.Fatalf("%s: chart spec has no shared opacity condition list", where)
			}
			for _, cond := range op.Condition {
				if strings.Contains(cond.Test, "datum.lib") {
					t.Errorf("%s: opacity condition tests datum.lib (%q); maws must dim like any other library, no per-lib exemption", where, cond.Test)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no chart-eligible table in the fixture; nothing was checked")
	}
}

// TestChartBoundCellRendersDistinctly verifies that bound cells use distinct
// fill opacity and a cap-tick layer filtered by datum.bound
func TestChartBoundCellRendersDistinctly(t *testing.T) {
	m := smokeModel()
	libColors := libColorsFromModel(m)

	// The echo workload's row-2 has a ceiling bound cell carrying a Plot, so its spec
	// must encode the bound-distinct rendering
	var echo WorkloadView
	for _, wv := range m.Workloads {
		if wv.Key == "echo" {
			echo = wv
		}
	}
	// sanity: the fixture actually has a bound Plot cell
	hasBoundPlot := false
	for _, tr := range echo.Tables[0].Rows {
		for _, c := range tr.Cells {
			if c.Plot != nil && c.Plot.Bound != "" {
				hasBoundPlot = true
			}
		}
	}
	if !hasBoundPlot {
		t.Fatal("fixture invariant broken: echo must have a bound Plot cell")
	}

	spec, ok := chartFor(echo, echo.Tables[0], "", nil, libColors, false)
	if !ok {
		t.Fatal("echo headline table must produce a chart spec")
	}

	// Marshal to JSON and assert the string "bound" (via datum.bound) appears in an
	// encoding/transform channel - the client-independent structural distinctness
	blob, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	js := string(blob)
	if !strings.Contains(js, "datum.bound") {
		t.Error("spec does not reference datum.bound; bound cells not visually distinct")
	}

	// Structurally: the bar layer must carry a fillOpacity condition keyed on bound,
	// and a tick layer filtered on bound (the cap marker)
	var barHasBoundCond, tickFilteredOnBound bool
	for _, layer := range spec.Layer {
		if layer.Encoding.FillOpacity != nil &&
			strings.Contains(layer.Encoding.FillOpacity.Condition.Test, "bound") {
			barHasBoundCond = true
		}
		for _, tf := range layer.Transform {
			if strings.Contains(tf.Filter, "bound") {
				tickFilteredOnBound = true
			}
		}
	}
	if !barHasBoundCond {
		t.Error("bar layer has no fillOpacity condition keyed on datum.bound")
	}
	if !tickFilteredOnBound {
		t.Error("no cap-tick layer filtered on datum.bound")
	}

	// And a clean cell (no bound) and a bound cell must render via a different channel:
	// the clean bar renders at fillOpacity Value (1.0 default) while the bound bar hits
	// the Condition (0.45). Assert the two encoded opacities differ.
	for _, layer := range spec.Layer {
		if layer.Encoding.FillOpacity == nil {
			continue
		}
		clean := layer.Encoding.FillOpacity.Value
		bound := layer.Encoding.FillOpacity.Condition.Value
		if fmt.Sprint(clean) == fmt.Sprint(bound) {
			t.Errorf("bound and clean fillOpacity are identical (%v); not distinct", clean)
		}
	}
}

// TestMarshalModelForScriptEscapesSeparators checks that U+2028 is escaped
// when model strings are serialized for an inline script
func TestMarshalModelForScriptEscapesSeparators(t *testing.T) {
	m := smokeModel()
	// smokeModel's evilCore already contains a real U+2028; confirm it is present raw
	// in the model but escaped in the serialized bytes
	core := m.Workloads[0].Tables[0].Rows[1].Cells["nbio"].Core
	if !strings.ContainsRune(core, '\u2028') {
		t.Fatal("fixture invariant broken: evil Core must contain a raw U+2028")
	}
	blob, err := marshalModelForScript(m)
	if err != nil {
		t.Fatal(err)
	}
	// The literal 6-byte escape \u2028 must be present, and no raw U+2028 byte
	if !bytes.Contains(blob, []byte(`\u2028`)) {
		t.Error("serialized model does not contain the literal escape \u2028")
	}
	if bytes.ContainsRune(blob, '\u2028') || bytes.ContainsRune(blob, '\u2029') {
		t.Error("serialized model contains a RAW U+2028/U+2029 (must be escaped)")
	}
	// Also lock the direct-string guarantee independent of the model shape
	direct, err := json.Marshal("a\u2028b\u2029c")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(direct, []byte(`\u2028`)) || !bytes.Contains(direct, []byte(`\u2029`)) {
		t.Errorf("json.Marshal did not escape U+2028/U+2029: %s", direct)
	}
}

// TestRenderHTMLEmbedsClientApp checks assets, scaffold and client-after-Alpine order
func TestRenderHTMLEmbedsClientApp(t *testing.T) {
	out, err := RenderHTML(smokeModel())
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	html := string(out)

	// report.css inlined in <head> (distinctive selectors from the file)
	if !strings.Contains(html, ".libchip") || !strings.Contains(html, "col-hidden") {
		t.Error("report.css not inlined (missing .libchip / col-hidden rules)")
	}
	// report.js inlined (distinctive tokens from the client)
	for _, needle := range []string{"__reportModel", "chartRowsFor", `Alpine.store("report"`} {
		if !strings.Contains(html, needle) {
			t.Errorf("report.js not inlined (missing %q)", needle)
		}
	}
	// The render scaffold the client targets
	for _, needle := range []string{`id="report-main"`, `id="toolbar"`} {
		if !strings.Contains(html, needle) {
			t.Errorf("client render scaffold missing %q", needle)
		}
	}
	// report.js must appear after the alpine runtime (load order)
	alpinePos := strings.Index(html, "3.17.5") // alpine version literal
	clientPos := strings.Index(html, "__reportModel")
	if alpinePos < 0 || clientPos < 0 {
		t.Fatal("alpine runtime or client not both present")
	}
	if clientPos < alpinePos {
		t.Error("report.js must be inlined after the Alpine runtime")
	}
	// The complete report must remain self-contained
	for _, bad := range []string{`src="http://`, `src="https://`, `href="http`} {
		if strings.Contains(html, bad) {
			t.Errorf("external reference %q found; report must stay self-contained", bad)
		}
	}
}

// facetRow builds a chart-eligible TableRow with structured size/conns so the chart
// builder can decide whether to facet
func facetRow(size, conns int, cols []string) TableRow {
	cells := make(map[string]Cell, len(cols))
	for i, lib := range cols {
		v := float64(100 + i*10 + conns)
		cells[lib] = Cell{Lib: lib, Present: true, Plot: &PlotPoint{Value: v, CILo: v * 0.95, CIHi: v * 1.05}}
	}
	return TableRow{Label: sizeLabel(size), Size: size, SizeLabel: sizeLabel(size), Conns: conns, Cells: cells}
}

// TestChartFacetsBySizeWhenSizeAndConnsVary pins that a panel varying both payload size and conns
// becomes a size-faceted spec: conns on the inner x-axis, the wrap count at the top level (Vega
// ignores facet.columns), and size facets ordered by byte size, not lexically
func TestChartFacetsBySizeWhenSizeAndConnsVary(t *testing.T) {
	cols := []string{"maws-engine", "gws"}
	wv := WorkloadView{Key: "echo", Title: "Echo throughput", Columns: cols,
		Tables: []MetricTable{{
			Metric: MetricDef{Metric: "mb_per_sec", Label: "throughput MB/s", Unit: "MB/s"},
			Rows: []TableRow{
				facetRow(1024, 100, cols), facetRow(1024, 1000, cols),
				facetRow(16384, 100, cols), facetRow(16384, 1000, cols),
			},
		}}}
	libColors := map[string]string{"maws-engine": "#ef4444", "gws": "#3b82f6"}

	spec, ok := chartFor(wv, wv.Tables[0], "", nil, libColors, false)
	if !ok {
		t.Fatal("expected a chart spec")
	}
	if spec.Facet == nil {
		t.Fatal("size and conns both vary: expected a faceted spec")
	}
	if spec.Encoding != nil || spec.Layer != nil {
		t.Error("a faceted spec must not carry a top-level encoding/layer")
	}
	if spec.Columns == 0 {
		t.Error("wrap count must be the top-level Columns (Vega ignores facet.columns)")
	}
	if spec.Spec == nil || spec.Spec.Encoding.X == nil || spec.Spec.Encoding.X.Field != "conns" {
		t.Fatalf("inner x-axis must be conns, got %+v", spec.Spec)
	}
	want := []string{sizeLabel(1024), sizeLabel(16384)} // 1KiB, 16KiB - byte order, not lexical
	if got := spec.Facet.Sort; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("facet sort = %v, want %v (byte order)", got, want)
	}
}

// TestChartDoesNotFacetWhenSizeConstant pins that a panel that varies only one axis
// stays a single plain chart (top-level encoding + layer, no facet)
func TestChartDoesNotFacetWhenSizeConstant(t *testing.T) {
	cols := []string{"maws-engine", "gws"}
	wv := WorkloadView{Key: "broadcast", Title: "Broadcast fan-out", Columns: cols,
		Tables: []MetricTable{{
			Metric: MetricDef{Metric: "msgs_per_sec", Label: "deliveries/s", Unit: "deliveries/s"},
			Rows:   []TableRow{facetRow(1024, 100, cols), facetRow(1024, 1000, cols)},
		}}}
	spec, ok := chartFor(wv, wv.Tables[0], "", nil, map[string]string{"maws-engine": "#ef4444", "gws": "#3b82f6"}, false)
	if !ok {
		t.Fatal("expected a chart spec")
	}
	if spec.Facet != nil {
		t.Error("only conns varies: must not facet")
	}
	if spec.Encoding == nil || spec.Layer == nil {
		t.Error("a plain spec must carry a top-level encoding and layer")
	}
}

// TestUngroupedTrailerIsNotAGroupName pins the name both surfaces give the columns that
// belong to no group. Every shipped provider is in a group, so the trailer is reachable only
// from an archived results dir carrying a library the catalog no longer knows - and there it
// renders beside the real groups, as an Overview bullet and as a chart panel title. A trailer
// wearing a group's own label would put that library inside a cohort it was never ranked in.
func TestUngroupedTrailerIsNotAGroupName(t *testing.T) {
	trailer := groupChartLabel("")
	if trailer == "" {
		t.Fatal("the ungrouped trailer has no name, so its bullet and its panel title render bare")
	}
	for _, grp := range comparisonGroups {
		if trailer == grp.label {
			t.Errorf("the ungrouped columns are labelled %q, which is a real comparison group", trailer)
		}
		if got := groupChartLabel(grp.label); got != grp.label {
			t.Errorf("groupChartLabel(%q) = %q, want the group's own label", grp.label, got)
		}
	}

	// Both consumers really carry it, so the assertion above is not about a dead string
	m := ungroupedModel()
	if md := string(RenderMarkdown(m)); !strings.Contains(md, "- **"+trailer+"** (no baseline):") {
		t.Errorf("the Overview must name the ungrouped columns %q:\n%s", trailer, md)
	}
	title := chartTitle(m.Workloads[0].Key, m.Workloads[0].Tables[0].Metric.Label, "", false)
	if !strings.HasSuffix(title, trailer) {
		t.Errorf("chart title %q must end in the ungrouped trailer %q", title, trailer)
	}
}
