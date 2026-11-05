package report

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// The client carries decisions no Go test can reach: which notation a panel is drawn in,
// what a relative bar divides by, and what stays out of the divisor. This file drives the
// real assets/report.js through node over a minimal DOM shim, so those decisions are
// covered by the module's own gate rather than by opening a browser. node is not a
// dependency of the module: the test skips when it is absent, and the shim is written to
// a temp dir, never to the repository.

// clientHarness is the DOM shim report.js needs to run: the model script it parses, the
// page chrome it queries (the per-panel spec scripts and chart divs, taken from real
// RenderHTML output), an Alpine stand-in, and enough of the element surface that the client
// boots and renders the whole document as it does in a browser. Elements are a real tree
// with textContent, a class list and a tiny selector engine, so an assertion reads back the
// exact string a renderer put in a node rather than a stand-in, and the boot path
// (renderStatic, renderWorkloadShells, renderFootnotes, the reactive re-render) is covered
// as itself. It then runs one assertion script against window.__reportTest and the tree.
const clientHarness = `
const fs = require('fs');
const MODEL = JSON.parse(fs.readFileSync(process.argv[2], 'utf8'));
const CHROME = JSON.parse(fs.readFileSync(process.argv[5], 'utf8'));
global.window = global;

const byId = {};
function hasClass(n, c) { return String(n.className || "").split(/\s+/).indexOf(c) >= 0; }
// parseSel/matches/findAll cover exactly the selector shapes report.js uses: a tag, a
// class, and an attribute with or without a value (CSS-escaped, as cssEscape writes it)
function parseSel(sel) {
  const out = { tag: "", cls: [], attrs: [] };
  const re = /([a-zA-Z][\w-]*)|\.([\w-]+)|\[([\w-]+)(?:="((?:[^"\\]|\\.)*)")?\]/g;
  let m;
  while ((m = re.exec(sel))) {
    if (m[1]) out.tag = m[1];
    else if (m[2]) out.cls.push(m[2]);
    else out.attrs.push([m[3], m[4] === undefined ? null : m[4].replace(/\\(.)/g, "$1")]);
  }
  return out;
}
function matches(n, s) {
  if (s.tag && n.tag !== s.tag) return false;
  for (const c of s.cls) if (!hasClass(n, c)) return false;
  for (const [k, v] of s.attrs) {
    if (!(k in n.attrs)) return false;
    if (v !== null && String(n.attrs[k]) !== v) return false;
  }
  return true;
}
function findAll(root, sel) {
  const s = parseSel(sel), out = [];
  (function walk(n) {
    (n.children || []).forEach(function (c) { if (matches(c, s)) out.push(c); walk(c); });
  })(root);
  return out;
}
function node(tag) {
  const n = {
    tag: tag, children: [], attrs: {}, className: "", style: {}, _text: "",
    parentElement: null, _on: {},
    appendChild(c) {
      if (c.parentElement) {
        const ix = c.parentElement.children.indexOf(c);
        if (ix >= 0) c.parentElement.children.splice(ix, 1);
      }
      c.parentElement = this; this.children.push(c); return c;
    },
    setAttribute(k, v) {
      this.attrs[k] = v;
      if (k === "id") byId[v] = this;
      if (k === "open") this.open = true;
    },
    getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
    removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(t, fn) { (this._on[t] || (this._on[t] = [])).push(fn); },
    dispatch(t) { (this._on[t] || []).forEach(function (f) { f(); }); },
    getBoundingClientRect() { return { width: 0 }; },
    querySelector(sel) { return findAll(this, sel)[0] || null; },
    querySelectorAll(sel) { return findAll(this, sel); },
    closest(sel) {
      const s = parseSel(sel);
      for (let p = this; p; p = p.parentElement) if (matches(p, s)) return p;
      return null;
    },
    contains(o) { for (let p = o; p; p = p.parentElement) if (p === this) return true; return false; },
  };
  n.classList = {
    add(c) { if (!hasClass(n, c)) n.className = (n.className + " " + c).trim(); },
    remove(c) { n.className = String(n.className).split(/\s+/).filter(function (x) { return x && x !== c; }).join(" "); },
    contains(c) { return hasClass(n, c); },
    toggle(c, on) { const want = on === undefined ? !hasClass(n, c) : !!on; if (want) this.add(c); else this.remove(c); },
  };
  Object.defineProperty(n, 'textContent', {
    get() { return this._text + this.children.map(c => c.textContent).join(""); },
    set(v) { this._text = v == null ? "" : String(v); this.children = []; },
  });
  return n;
}
// The page the Go template emits, in its order: the toolbar, one spec script pair plus a
// chart div per panel, then the render target
const ROOT = node("#document");
function chrome(tag, id, cls) {
  const n = node(tag);
  if (cls) n.className = cls;
  if (id) n.setAttribute("id", id);
  return ROOT.appendChild(n);
}
chrome("div", "toolbar", "toolbar");
CHROME.forEach(function (d) {
  const n = node(d.tag);
  if (d.class) n.className = d.class;
  Object.keys(d.attrs || {}).forEach(function (k) { n.setAttribute(k, d.attrs[k]); });
  if (d.text) n.textContent = d.text;
  ROOT.appendChild(n);
});
chrome("main", "report-main");
const BODY = chrome("body", null, null);

global.document = {
  documentElement: node("html"),
  body: BODY,
  getElementById: (id) => id === "report-model" ? { textContent: JSON.stringify(MODEL) } : (byId[id] || null),
  querySelectorAll: (sel) => findAll(ROOT, sel),
  querySelector: (sel) => findAll(ROOT, sel)[0] || null,
  addEventListener: () => {},
  createElement: node,
  createTextNode: (s) => { const n = node("#text"); n.textContent = s; return n; },
};
global.getComputedStyle = () => ({ getPropertyValue: () => "" });
global.requestAnimationFrame = () => {};
// vegaEmbed stand-in. report.js only wants a view to push rows into, but without one it
// returns from embedChart before it writes a single word: the per-panel chart note is
// written around this call, so a note that silently never rendered would look exactly like
// a passing test. The thenable resolves synchronously so
// the writes have happened by the time the assertions run.
const EMBEDS = [];
global.vegaEmbed = function (div, spec) {
  const view = {
    rows: [], spec: spec,
    data(_, rows) { this.rows = rows; return this; },
    run() { return this; },
    width() { return this; },
    finalize() {},
  };
  EMBEDS.push({ div: div, spec: spec, view: view });
  return { then(f) { f({ view: view }); return { catch() {} }; } };
};

// Alpine stand-in: a store registry and effects that run once on registration, with a
// re-run hook so an assertion can change state and read the re-rendered document
global.Alpine = {
  _stores: {}, _effects: [],
  store(name, obj) {
    if (arguments.length > 1) { this._stores[name] = obj; return obj; }
    return this._stores[name];
  },
  effect(fn) { this._effects.push(fn); fn(); },
  run() { this._effects.forEach(function (f) { f(); }); },
};

eval(fs.readFileSync(process.argv[3], 'utf8'));
const T = window.__reportTest;
const out = [];
function eq(got, want, what) {
  const g = JSON.stringify(got), w = JSON.stringify(want);
  out.push((g === w ? "PASS " : "FAIL ") + what + (g === w ? "" : ": got " + g + " want " + w));
}
// cellsOf reads a rendered <table>'s body back as rows of plain strings
function cellsOf(tableWrap) {
  const table = tableWrap.children[0];
  const tbody = table.children[table.children.length - 1];
  return tbody.children.map(tr => tr.children.map(td => td.textContent));
}
// page is the booted document: the node tree, the store, a selector query, and the panels
// the vegaEmbed stand-in received
const page = {
  byId: byId, Alpine: global.Alpine, embeds: EMBEDS,
  store: () => global.Alpine.store("report"),
  q: (sel) => findAll(ROOT, sel),
};
require(process.argv[4])(T, MODEL, eq, cellsOf, page);
console.log(out.join("\n"));
`

// requireClientEnv makes an absent node a failure instead of a skip, so a machine that
// cannot run the client gate can be told to report that rather than pass quietly. CI sets
// it (and installs node) on the bench job, so a green pipeline means these assertions ran.
const requireClientEnv = "BENCH_REQUIRE_CLIENT_TESTS"

// runClientAsserts writes the shim, the model and an assertion module to a temp dir, runs
// node, and reports every failing assertion. It skips when node is unavailable, unless
// BENCH_REQUIRE_CLIENT_TESTS is set.
func runClientAsserts(t *testing.T, m Model, asserts string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv(requireClientEnv) != "" {
			t.Fatalf("node not installed and %s is set: the client half of the report is untested", requireClientEnv)
		}
		t.Skipf("node not installed: the client assertions need a JS runtime (set %s to make this a failure)", requireClientEnv)
	}
	dir := t.TempDir()
	blob, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal model: %v", err)
	}
	src, err := assetsFS.ReadFile("assets/report.js")
	if err != nil {
		t.Fatalf("read report.js: %v", err)
	}
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		return p
	}
	harness := write("harness.js", clientHarness)
	modelPath := write("model.json", string(blob))
	clientPath := write("report.js", string(src))
	assertPath := write("asserts.js", asserts)
	chromePath := write("chrome.json", string(pageChrome(t, m)))

	out, err := exec.Command(node, harness, modelPath, clientPath, assertPath, chromePath).CombinedOutput()
	if err != nil {
		t.Fatalf("node run failed: %v\n%s", err, out)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.HasPrefix(line, "FAIL ") {
			t.Error("client: " + strings.TrimPrefix(line, "FAIL "))
		}
	}
	if !strings.Contains(string(out), "PASS") {
		t.Fatalf("no client assertion ran:\n%s", out)
	}
}

// chromeNode describes one page-chrome element for the harness to materialise
type chromeNode struct {
	Tag   string            `json:"tag"`
	Class string            `json:"class,omitempty"`
	Attrs map[string]string `json:"attrs,omitempty"`
	Text  string            `json:"text,omitempty"`
}

// The two chrome shapes the client queries at load: a panel's spec script (either notation)
// and the chart div Vega owns. Read out of real RenderHTML output rather than hand-built, so
// the template's side of the contract - the class the client selects on, the data-chart key
// it pairs the two notations by - is part of what the client tests cover.
var (
	chromeRE = regexp.MustCompile(`(?s)<script type="application/json" class="(chart-spec(?:-rel)?)"([^>]*)>(.*?)</script>|<div class="chart" id="([^"]+)"></div>`)
	attrRE   = regexp.MustCompile(`([\w-]+)="([^"]*)"`)
)

// pageChrome renders the model to report.html and returns its chart chrome as a JSON node
// list in document order
func pageChrome(t *testing.T, m Model) []byte {
	t.Helper()
	html, err := RenderHTML(m)
	if err != nil {
		t.Fatalf("render html: %v", err)
	}
	nodes := []chromeNode{}
	for _, mm := range chromeRE.FindAllStringSubmatch(string(html), -1) {
		if mm[4] != "" {
			nodes = append(nodes, chromeNode{Tag: "div", Class: "chart", Attrs: map[string]string{"id": mm[4]}})
			continue
		}
		attrs := map[string]string{}
		for _, a := range attrRE.FindAllStringSubmatch(mm[2], -1) {
			attrs[a[1]] = a[2]
		}
		nodes = append(nodes, chromeNode{Tag: "script", Class: mm[1], Attrs: attrs, Text: mm[3]})
	}
	blob, err := json.Marshal(nodes)
	if err != nil {
		t.Fatalf("marshal page chrome: %v", err)
	}
	return blob
}

// clientModel is a two-group model with the shapes the client has to get right: a row the
// baseline anchors, a row where it is only a one-sided bound, and an ungrouped column
// that no baseline can normalise
func clientModel() Model {
	cell := func(lib string, v float64, core string, rel map[string]string, bound string) Cell {
		val := v
		c := Cell{Lib: lib, Present: true, Value: &val, Core: core, Rel: rel}
		if v > 0 {
			c.Plot = &PlotPoint{Value: v, CILo: v * 0.9, CIHi: v * 1.1, Bound: bound}
			c.Bound = bound
		}
		return c
	}
	return Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines: map[string]string{groupEpoll: "maws-engine"},
		Legend:    []LegendEntry{},
		Groups:    []GroupDef{{Label: groupEpoll, Members: []string{"maws-engine", "nbio"}}},
		Libraries: []LibraryDef{
			{Key: "maws-engine", Label: "maws-engine", Group: groupEpoll, Color: "#f00"},
			{Key: "nbio", Label: "nbio", Group: groupEpoll, Color: "#00f"},
			{Key: ungroupedLib, Label: ungroupedLib, Color: "#f00"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: MetricDef{Metric: "mb_per_sec", Label: "throughput"},
			Columns: []string{"maws-engine", "nbio", ungroupedLib},
			Tables: []MetricTable{{
				Metric:    MetricDef{Metric: "mb_per_sec", Label: "throughput"},
				Ungrouped: true,
				Anchors:   map[string]TableAnchor{"maws-engine": {Anchored: true}},
				Rows: []TableRow{
					{Label: "1KiB", SizeLabel: "1KiB", Conns: 100, Cells: map[string]Cell{
						"maws-engine": cell("maws-engine", 1000, "1000.0 MB/s", map[string]string{"maws-engine": "x1.00"}, ""),
						"nbio":         cell("nbio", 500, "500.0 MB/s", map[string]string{"maws-engine": "x0.50"}, ""),
						ungroupedLib:   cell(ungroupedLib, 800, "800.0 MB/s", nil, ""),
					}},
					{Label: "64KiB", SizeLabel: "64KiB", Conns: 100, Cells: map[string]Cell{
						// the baseline is only a one-sided bound here: it anchors nothing
						"maws-engine": cell("maws-engine", 900, "900.0 MB/s (floor)", nil, "floor"),
						"nbio":         cell("nbio", 300, "300.0 MB/s", nil, ""),
						ungroupedLib:   cell(ungroupedLib, 400, "400.0 MB/s", nil, ""),
					}},
				},
			}},
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}
}

// TestClientNotationSelection pins what the client picks per cell and per panel: the
// model's own multiple when one exists, the absolute otherwise, and an ungrouped panel
// staying absolute instead of rendering empty because it has nothing to divide by
func TestClientNotationSelection(t *testing.T) {
	runClientAsserts(t, clientModel(), `
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0], rows = wv.tables[0].rows;
  const rel = { absolute: false, baselines: MODEL.baselines, hidden: new Set() };
  const abs = { absolute: true, baselines: MODEL.baselines, hidden: new Set() };

  eq(T.cellCore(rows[0].cells["nbio"], "maws-engine", false), "x0.50", "a cell shows the model multiple in the default view");
  eq(T.cellCore(rows[0].cells["nbio"], "maws-engine", true), "500.0 MB/s", "--values absolute shows the raw figure");
  eq(T.cellCore(rows[1].cells["nbio"], "maws-engine", false), "300.0 MB/s", "a cell with no multiple keeps its absolute");
  eq(T.cellCore(rows[0].cells["unknown-lib"], "", false), "800.0 MB/s", "an ungrouped column has no baseline, so it stays absolute");

  const detail = { workload: "echo", metric: "mb_per_sec", cgroup: "event loop" };
  eq(T.panelRelative(detail, rel), true, "a grouped panel is relative in the default view");
  eq(T.panelRelative({ workload: "echo", metric: "mb_per_sec", cgroup: "" }, rel), false,
     "an ungrouped panel cannot be relative: no baseline exists for it");
  eq(T.panelRelative(detail, abs), false, "--values absolute makes every panel absolute");

  const ungrouped = T.chartRowsFor(wv, "mb_per_sec", new Set(), "", false, "");
  eq(ungrouped.map(r => [r.lib, r.value]), [["unknown-lib", 800], ["unknown-lib", 400]],
     "an ungrouped panel plots its absolutes rather than rendering empty");
};
`)
}

// TestClientRelativeArithmetic checks chart normalization against a valid row baseline.
// Hidden libraries do not change the divisor. Rows with a bound or missing
// baseline are excluded.
func TestClientRelativeArithmetic(t *testing.T) {
	runClientAsserts(t, clientModel(), `
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0];
  const rows = T.chartRowsFor(wv, "mb_per_sec", new Set(), "event loop", true, "maws-engine");
  eq(rows.map(r => [r.lib, r.value, r.ciLo, r.ciHi]),
     [["maws-engine", 1, 0.9, 1.1], ["nbio", 0.5, 0.45, 0.55]],
     "a relative bar and its whiskers divide by the row baseline");
  eq(rows.length, 2, "the row whose baseline is only a bound is left out, not mixed in");

  const hidden = T.chartRowsFor(wv, "mb_per_sec", new Set(["maws-engine"]), "event loop", true, "maws-engine");
  eq(hidden.map(r => [r.lib, r.value]), [["maws-engine", 1], ["nbio", 0.5]],
     "hiding the baseline moves neither the divisor nor the 1.00 reference bar");

  const absolute = T.chartRowsFor(wv, "mb_per_sec", new Set(), "event loop", false, "");
  eq(absolute.map(r => r.value), [1000, 500, 900, 300], "the absolute view plots every eligible cell unchanged");
};
`)
}

// TestClientSummaryNormalisation pins the summary panel: medians collapsed per sweep
// value, the baseline's line landing exactly on 1.00 even where it mixes a bound with
// measured cells, and its line surviving a hide
func TestClientSummaryNormalisation(t *testing.T) {
	runClientAsserts(t, clientModel(), `
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0];
  const rows = T.summaryRowsFor(wv, "size", new Set(), "event loop", true, "maws-engine");
  const byLib = {};
  rows.forEach(r => { (byLib[r.lib] || (byLib[r.lib] = {}))[r.sizeLabel] = r.value; });
  eq(byLib["maws-engine"], { "1KiB": 1 }, "the baseline line sits exactly on 1.00, with its bound-only sweep value left out");
  eq(byLib["nbio"], { "1KiB": 0.5 }, "a sibling divides by the baseline median at the same sweep value");

  const hidden = T.summaryRowsFor(wv, "size", new Set(["maws-engine"]), "event loop", true, "maws-engine");
  eq(hidden.some(r => r.lib === "maws-engine"), true, "the anchor's own line stays drawn when hidden: it is the reference");
};
`)
}

// mixedAnchorSummaryModel is a headline table whose sweep axis is payload size and whose
// collapsed axis is connection count, with one row per (size, conns) pair. At 16KiB the
// baseline anchors the 10k row and is only a one-sided bound at 50k, where the rival's own
// figure is much larger - the shape that separates a median of per-row multiples from the
// ratio of two medians collapsed over sets the two libraries do not share.
func mixedAnchorSummaryModel(t *testing.T) Model {
	t.Helper()
	const mb = "mb_per_sec"
	cols := []string{"maws-conn", "gws"}
	ok := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: {N: 5, Median: v, CILo: v * 0.99, CIHi: v * 1.01}}}
	}
	bound := func(v float64) CellSummary {
		return CellSummary{Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{mb: {N: 5, Median: v}}}
	}
	rows := []rowEntry{
		{cell: result.Cell{Size: 16384, Conns: 10000}, byLib: map[string]CellSummary{"maws-conn": ok(300), "gws": ok(294)}},
		{cell: result.Cell{Size: 16384, Conns: 50000}, byLib: map[string]CellSummary{"maws-conn": bound(360), "gws": ok(500)}},
	}
	tbl := projectTable(MetricDef{Metric: mb, Label: "throughput"}, cols, rows, map[string]bool{"conns": true})
	return Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines: map[string]string{groupGPC: "maws-conn"},
		Legend:    []LegendEntry{},
		Groups:    []GroupDef{{Label: groupGPC, Members: cols}},
		Libraries: []LibraryDef{
			{Key: "maws-conn", Label: "maws-conn", Group: groupGPC, Color: "#f00"},
			{Key: "gws", Label: "gws", Group: groupGPC, Color: "#00f"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: tbl.Metric, Columns: cols, Tables: []MetricTable{tbl},
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}
}

// TestClientSummaryPointIsAMedianOfTheTableMultiples pins a relative summary point to the
// table under it: it is the median of that library's per-row multiples, so every point is a
// median of like-for-like ratios. Collapsing each library over whatever cells it happens to
// have and dividing the two medians afterwards compares sets the baseline and the rival do
// not share - here it would draw gws 32% ahead of the baseline while the only row either
// section can compare puts it 2% behind, with the table's own multiple and the absolute
// panel both on the other side of 1.00.
func TestClientSummaryPointIsAMedianOfTheTableMultiples(t *testing.T) {
	m := mixedAnchorSummaryModel(t)
	tbl := m.Workloads[0].Tables[0]

	// What the table prints for the rival, and the multiples behind those strings: a row is
	// in multiples exactly where the baseline's own cell reads x1.00
	var multiples []float64
	var shown []string
	for _, tr := range tbl.Rows {
		b, c := tr.Cells["maws-conn"], tr.Cells["gws"]
		shown = append(shown, mdCell(c, "maws-conn", false))
		if _, ok := b.Rel["maws-conn"]; ok && b.Value != nil && c.Value != nil {
			multiples = append(multiples, *c.Value / *b.Value)
		}
	}
	if len(multiples) != 1 || shown[0] != "x0.98" {
		t.Fatalf("fixture invariant broken: want exactly one anchored row printing x0.98, got %v / %v", shown, multiples)
	}
	// A ratio of medians crosses 1.00 for this fixture
	if ratioOfMedians := ((500 + 294) / 2.0) / 300; ratioOfMedians <= 1 {
		t.Fatalf("fixture invariant broken: the ratio-of-medians formula must cross 1.00 here, got %v", ratioOfMedians)
	}
	// The note the panel carries has to describe the arithmetic it does
	if !strings.Contains(summaryRelativeNote, "each cell by the baseline's cell in the same row") ||
		!strings.Contains(summaryRelativeNote, "median of those multiples") {
		t.Errorf("the summary panel's caveat does not state per-row division: %q", summaryRelativeNote)
	}
	blob, err := json.Marshal(multiples[0])
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0];
  const rel = T.summaryRowsFor(wv, "size", new Set(), "goroutine per conn", true, "maws-conn");
  const byLib = {};
  rel.forEach(r => { byLib[r.lib] = r.value; });
  eq(byLib["gws"], want, "a relative summary point is the median of the multiples the table prints");
  eq(byLib["maws-conn"], 1, "the anchor's own line sits exactly on 1.00");
  eq(byLib["gws"] < 1, true, "and it stays on the same side of 1.00 as every row of its table");

  // The absolute panel uses the median of raw values
  const abs = T.summaryRowsFor(wv, "size", new Set(), "goroutine per conn", false, "");
  const absBy = {};
  abs.forEach(r => { absBy[r.lib] = r.value; });
  eq(absBy["gws"], 397, "the absolute panel plots the median of the raw values");
  eq(absBy["maws-conn"], 330, "including the baseline's own");
};
`)
}

// TestClientChartSpecFollowsTheNotation pins the one decision that picks which Go-built spec
// a panel draws. Each panel ships two spec scripts keyed by the same data-chart id, and
// chartSpecOf pairs them; if that pairing broke, every relative panel would draw multiples
// under an absolute unit label and every axis title would name a unit the bars are not in.
// The chrome here is real RenderHTML output, so the template's half of the keying is covered.
func TestClientChartSpecFollowsTheNotation(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)
	runClientAsserts(t, m, `
module.exports = function (T, MODEL, eq) {
  const charts = T.charts();
  eq(charts.length > 0, true, "the page carries panels at all (" + charts.length + ")");
  let paired = 0, relLabelled = 0, absLabelled = 0;
  charts.forEach(function (c) {
    const rel = T.chartSpecOf(c, true), abs = T.chartSpecOf(c, false);
    if (c.specRel) {
      paired++;
      if (rel !== c.specRel || abs !== c.spec) return;
      if (JSON.stringify(rel).indexOf("x baseline") >= 0) relLabelled++;
      if (JSON.stringify(abs).indexOf("x baseline") < 0) absLabelled++;
    }
  });
  eq(paired, charts.length, "every panel found its relative spec by its data-chart id");
  eq(relLabelled, charts.length, "the relative notation draws the spec whose axis is a multiple");
  eq(absLabelled, charts.length, "and the absolute notation one that never says 'x baseline'");
};
`)
}

// TestClientCSVStaysAbsolute pins the data export against the view: a reader who exports
// from a relative page gets the measured figures, in the order the page shows them. The
// display column has to be the model's own absolute text - comparing it against that string
// is what fails if the export ever starts going through the notation-aware cell text - while
// the row order has to follow the displayed multiple, which is the one thing about the export
// that does depend on the notation.
func TestClientCSVStaysAbsolute(t *testing.T) {
	m := sortModel()
	tbl := m.Workloads[0].Tables[0]
	// The absolute text of every cell, and the row order the relative view displays
	want := map[string][]string{}
	for _, tr := range tbl.Rows {
		for _, lib := range m.Workloads[0].Columns {
			c := tr.Cells[lib]
			if c.Rel["maws-engine"] == "" {
				continue
			}
			want["absolute_text"] = append(want["absolute_text"], c.Core+c.Suffix)
			want["multiple"] = append(want["multiple"], c.Rel["maws-engine"])
		}
	}
	if len(want["absolute_text"]) < 4 {
		t.Fatalf("fixture invariant broken: want several cells carrying both notations, got %v", want)
	}
	// The order sorting on nbio descending shows in the relative view (from
	// TestClientSortsByWhatItDisplays: x3.00, x2.00, x0.50, then the fallback absolutes,
	// ordered among themselves)
	want["order"] = []string{"4KiB", "256B", "1KiB", "64KiB", "16KiB", "256KiB"}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  const state = {
    hidden: new Set(), filteredCols: null, rowFilter: "",
    sort: { "echo::allocs_per_op": { lib: "nbio", dir: "desc" } },
    baselines: MODEL.baselines, absolute: false,
  };
  const csv = T.buildCSV(state);
  const lines = csv.split("\n");
  // Row order: the CSV is exported from a relative page, so it follows what that page shows
  eq(lines.slice(1).map(function (l) { return l.split(",")[2]; }), want.order,
     "the export keeps the row order the page displays");
  // Every cell's display text is the model's absolute string, never its multiple
  want.absolute_text.forEach(function (txt, i) {
    eq(csv.indexOf("(" + txt + ")") >= 0, true, "the export carries the absolute text " + txt);
    eq(csv.indexOf(want.multiple[i]) < 0, true, "and never the multiple " + want.multiple[i]);
  });

  // ... and the export reflects the view it was taken from: a library hidden from the
  // legend is a column the page does not show, so it is a column the export does not carry
  const shown = lines[0].split(",");
  const csvHidden = T.buildCSV(Object.assign({}, state, { hidden: new Set(["nbio"]) }));
  const hiddenLines = csvHidden.split("\n");
  const after = hiddenLines[0].split(",");
  eq(shown.indexOf("nbio") >= 0, true, "the fixture really exports the column that is about to be hidden");
  eq(after.indexOf("nbio") < 0, true, "hiding a library drops its column from the export");
  eq(after.length, shown.length - 1, "and drops exactly that one: " + after.join(","));
  eq(hiddenLines.every(function (l) { return l.split(",").length === after.length; }), true,
     "every exported row lost that column too, not just the header");
};
`)
}

// TestClientValuesCaptionMatchesMarkdown pins the two surfaces to one sentence. Both fold
// the same model anchors, but each assembles its own prose, so this compares the strings
// directly: a wording that drifts in one renderer fails here rather than in a reader's
// browser.
func TestClientValuesCaptionMatchesMarkdown(t *testing.T) {
	m := clientModel()
	// A second group, so the caption's plural forms ("A and B are noisy") are compared as
	// well as its singular ones
	m.Groups = append(m.Groups, GroupDef{Label: groupGPC, Members: []string{"maws-conn"}})
	m.Libraries = append(m.Libraries, LibraryDef{Key: "maws-conn", Label: "maws-conn", Group: groupGPC, Color: "#0f0"})
	m.Baselines[groupGPC] = "maws-conn"
	m.Workloads[0].Columns = append(m.Workloads[0].Columns, "maws-conn")

	// Add a table where nothing anchors, so the comparison covers the fallback prose too
	wv := &m.Workloads[0]
	both := func(epoll, gpc int) map[string]int { return map[string]int{groupEpoll: epoll, groupGPC: gpc} }
	wv.Tables = append(wv.Tables, MetricTable{
		Metric:              MetricDef{Metric: "allocs_per_op", Label: "allocs/op", LowerBetter: true},
		Ungrouped:           true,
		UngroupedFigureRows: 1,
		FigureRows:          both(1, 1),
		Anchors:             map[string]TableAnchor{"maws-engine": {Reason: "measures 0, which cannot anchor a ratio"}},
		Rows:                []TableRow{{Label: "1KiB", Cells: map[string]Cell{}}},
	})
	// ... a table that anchors only itself, and a mixed one where some rows fell back:
	// both carry prose the two renderers could drift on
	wv.Tables = append(wv.Tables, MetricTable{
		Metric:     MetricDef{Metric: "b_per_op", Label: "B/op", LowerBetter: true},
		FigureRows: both(1, 1),
		Anchors:    map[string]TableAnchor{"maws-engine": {SoleBase: true}},
		Rows:       []TableRow{{Label: "1KiB", Cells: map[string]Cell{}}},
	})
	wv.Tables = append(wv.Tables, MetricTable{
		Metric:     MetricDef{Metric: "mean_ns", Label: "round-trip", LowerBetter: true},
		FigureRows: both(2, 3),
		Anchors: map[string]TableAnchor{
			"maws-engine": {Anchored: true, Fallback: 1, FallbackReason: "is load-limited, and a one-sided bound anchors nothing"},
			"maws-conn":   {Anchored: true, Fallback: 2, FallbackReason: "is below the measurement floor", AnchorRows: 1, NoisyRows: 1},
		},
		Rows: []TableRow{{Label: "1KiB", Cells: map[string]Cell{}}, {Label: "64KiB", Cells: map[string]Cell{}}},
	})
	// ... one where both anchors are noisy, one in every row it anchors and one in some of
	// them, which are the two forms the noise sentence takes ...
	wv.Tables = append(wv.Tables, MetricTable{
		Metric:     MetricDef{Metric: "p99_ns", Label: "p99", LowerBetter: true},
		FigureRows: both(3, 3),
		Anchors: map[string]TableAnchor{
			"maws-engine": {Anchored: true, AnchorRows: 3, NoisyRows: 3},
			"maws-conn":   {Anchored: true, AnchorRows: 3, NoisyRows: 1},
		},
		Rows: []TableRow{{Label: "1KiB", Cells: map[string]Cell{}}},
	})
	// ... one whose goroutine-per-conn columns print no figure at all, so neither
	// surface may name that group as absolute: there is nothing there to point at ...
	wv.Tables = append(wv.Tables, MetricTable{
		Metric:     MetricDef{Metric: "p999_ns", Label: "p999", LowerBetter: true},
		FigureRows: both(1, 0),
		Anchors:    map[string]TableAnchor{"maws-engine": {Anchored: true, AnchorRows: 1}},
		Rows:       []TableRow{{Label: "1KiB", Cells: map[string]Cell{}}},
	})
	// ... one where one group's columns really compare while the other's baseline could
	// only anchor itself, which is the pair of clauses the absolute caption has to state
	// together ...
	wv.Tables = append(wv.Tables, MetricTable{
		Metric:     MetricDef{Metric: "p50_ns", Label: "p50", LowerBetter: true},
		FigureRows: both(2, 2),
		Anchors: map[string]TableAnchor{
			"maws-engine": {Anchored: true, AnchorRows: 2},
			"maws-conn":   {SoleBase: true},
		},
		Rows: []TableRow{{Label: "1KiB", Cells: map[string]Cell{}}},
	})
	// ... and one where one group falls back in some rows while the other keeps absolutes
	// throughout for want of a baseline value at all. Two optional clauses in one caption is
	// what pins their order: each on its own is the same string wherever it sits.
	wv.Tables = append(wv.Tables, MetricTable{
		Metric:     MetricDef{Metric: "p95_ns", Label: "p95", LowerBetter: true},
		FigureRows: both(3, 2),
		Anchors: map[string]TableAnchor{
			"maws-engine": {Anchored: true, AnchorRows: 2, Fallback: 1,
				FallbackReason: "is load-limited, and a one-sided bound anchors nothing"},
		},
		Rows: []TableRow{{Label: "1KiB", Cells: map[string]Cell{}}},
	})

	// Both notations: the absolute caption is the one pair a relative-only comparison
	// never sees, and it carries its own pointer back to the other notation
	want := map[string][]string{}
	for _, mode := range []struct {
		key      string
		absolute bool
	}{{"relative", false}, {"absolute", true}} {
		view := mdView{baselines: m.Baselines, absolute: mode.absolute}
		for _, tbl := range wv.Tables {
			var b strings.Builder
			b.WriteString(mdValuesCaption(wv.Columns, tbl, view))
			want[mode.key] = append(want[mode.key], normaliseCaption(b.String()))
		}
	}
	// The absolute caption has a branch per anchor shape, and it is the branch that promises
	// the other notation - so the fixture has to reach all of them or the comparison is only
	// about the shapes it happens to contain. Each clause here is one branch of absoluteParts.
	for _, clause := range []string{
		"divides each group by its baseline where one could anchor", // some columns really are divided
		"in either notation", // columns absolute whichever it is
	} {
		if !strings.Contains(strings.Join(want["absolute"], " "), clause) {
			t.Fatalf("fixture invariant broken: no table reaches the absolute caption branch %q, so "+
				"the surfaces are not compared on it", clause)
		}
	}
	// Each caption is one sentence with an optional trailing clause, so the place the two
	// renderers could still order things differently is a caption that carries both the
	// anchored groups and the orphaned ones. Both notations are checked for one such caption.
	for _, pair := range []struct{ mode, first, second string }{
		{"relative", "Multiples of each group's baseline where one could anchor", ", absolutes in "},
		{"absolute", "divides each group by its baseline where one could anchor", ", and keeps absolutes in "},
	} {
		carried := false
		for _, s := range want[pair.mode] {
			carried = carried || (strings.Contains(s, pair.first) && strings.Contains(s, pair.second))
		}
		if !carried {
			t.Fatalf("fixture invariant broken: no %s caption carries both %q and %q, so the order the "+
				"two renderers put them in is not compared", pair.mode, pair.first, pair.second)
		}
	}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf, page) {
  const wv = MODEL.workloads[0];
  [["relative", false], ["absolute", true]].forEach(function (mode) {
    const state = { absolute: mode[1], baselines: MODEL.baselines };
    wv.tables.forEach(function (tbl, i) {
      eq(T.valuesCaption(wv, tbl, state), want[mode[0]][i],
         "table " + i + " " + mode[0] + " caption matches the Markdown renderer");
    });
    // ... and the sentence a reader actually sees: the paragraph renderTable puts above
    // the table it describes. A caption that is only ever a return value tells nobody
    // which notation the cells beneath it are in.
    page.store().setAbsolute(mode[1]);
    page.Alpine.run();
    wv.tables.forEach(function (tbl, i) {
      const c = page.q('[data-table="' + wv.key + '::' + tbl.metric.metric + '"]')[0];
      const notes = c ? c.querySelectorAll("p.note.small") : [];
      eq(notes.map(n => n.textContent), want[mode[0]][i] ? [want[mode[0]][i]] : [],
         "table " + i + " carries its " + mode[0] + " caption in the document");
    });
  });
};
`)

	// A model with no baseline at all - the degraded projection an unresolved baseline
	// produces - says nothing about the notation on either surface. A client that still
	// printed the pointer to the other notation would be claiming this table is in one.
	bare := clientModel()
	bare.Baselines = map[string]string{}
	bare.Workloads[0].Tables[0].Ungrouped = false
	bare.Workloads[0].Columns = []string{"maws-engine", "nbio"}
	for _, absolute := range []bool{false, true} {
		var bb strings.Builder
		bb.WriteString(mdValuesCaption(bare.Workloads[0].Columns, bare.Workloads[0].Tables[0],
			mdView{baselines: bare.Baselines, absolute: absolute}))
		if got := bb.String(); got != "" {
			t.Fatalf("fixture invariant broken: want a table the Markdown caption says nothing about in "+
				"either notation, got %q at absolute=%v", got, absolute)
		}
	}
	runClientAsserts(t, bare, `
module.exports = function (T, MODEL, eq, cellsOf, page) {
  const wv = MODEL.workloads[0];
  [false, true].forEach(function (absolute) {
    eq(T.valuesCaption(wv, wv.tables[0], { absolute: absolute, baselines: MODEL.baselines }), "",
       "a table no baseline reaches says nothing at absolute=" + absolute + ", as report.md says nothing");
  });
  // ... and the switch itself says what it can do on such a page rather than offering a
  // notation nothing here is in
  eq(page.byId["values-mode-chip"].getAttribute("title"),
     "both positions show the same raw figures: the baselines selected here divide nothing in this report",
     "the values switch promises no multiple on a page that has none");
};
`)
}

// normaliseCaption strips what is medium rather than sentence from a Markdown values
// caption: the italic wrapper, the backtick chrome, and the flag name the HTML states as
// its own switch. What is left is the wording both surfaces must agree on. A flag name is
// lowercase wherever it stands; the prose that replaces it is a sentence's worth of words,
// so its case is decided by where it sits - which is a property of the position and not of
// the flag, since either flag can open a caption's last sentence or sit inside one. Reading
// the position here rather than pairing a case to each flag is what makes a caption that
// moves one fail this comparison instead of passing on a silently recased sentence.
func normaliseCaption(md string) string {
	txt := strings.Trim(strings.TrimSpace(md), "_")
	for _, flag := range []string{"`--values absolute`", "`--values relative`"} {
		for {
			i := strings.Index(txt, flag)
			if i < 0 {
				break
			}
			prose := "the values switch above"
			if i == 0 || strings.HasSuffix(txt[:i], ". ") {
				prose = "The values switch above"
			}
			txt = txt[:i] + prose + txt[i+len(flag):]
		}
	}
	return strings.TrimSpace(strings.ReplaceAll(txt, "`", ""))
}

// glanceClientModel is a projected model whose Results rows carry every shape the two
// renderers have to agree on: a stated gap, a load-limited baseline, a baseline that
// skipped, a sole entrant, and - the shape a client-side fallback gets wrong - a group
// whose present member is not the configured baseline, so that group's cell never ran
func glanceClientModel() Model {
	const mb, bc = "mb_per_sec", "msgs_per_sec"
	cb := mkSummary("maws-engine", "broadcast", "client_bound", nil)
	cb.BoundMetrics = map[string]stat.Summary{bc: {N: 5, Median: 120000}}
	skipped := mkSummary("maws-conn", "idle", "skip", nil)
	skipped.Reason = "no TLS"
	subs := []CellSummary{
		mkSummary("maws-engine", "echo", "ok", map[string]stat.Summary{mb: {N: 5, Median: 1000}}),
		mkSummary("nbio", "echo", "ok", map[string]stat.Summary{mb: {N: 5, Median: 800}}),
		mkSummary("maws-conn", "echo", "ok", map[string]stat.Summary{mb: {N: 5, Median: 500}}),
		mkSummary("gorilla", "echo", "ok", map[string]stat.Summary{mb: {N: 5, Median: 400}}),
		// broadcast: the goroutine group ran gws only, so its configured baseline
		// (maws-conn) has no cell in this row at all
		cb,
		mkSummary("gws", "broadcast", "ok", map[string]stat.Summary{bc: {N: 5, Median: 72000}}),
		// idle: a sole event-loop entrant, and a goroutine baseline that skipped
		mkSummary("maws-engine", "idle", "ok", map[string]stat.Summary{"bytes_per_conn": {N: 5, Median: 1200}}),
		skipped,
	}
	return Project(subs, Env{}, false, "", Options{BaseEpoll: "maws-engine", BaseGPC: "maws-conn"})
}

// TestClientGlanceMatchesMarkdown pins the Results table across the Go/JS boundary: for
// the same model and the same baselines, every cell the browser renders must read exactly
// what report.md prints. The fixture includes a group whose baseline never ran the row,
// which is where a client-side "load-limited" fallback would assert a load-generator
// failure the run never saw - and disagree with the "-" beside it in report.md.
func TestClientGlanceMatchesMarkdown(t *testing.T) {
	m := glanceClientModel()

	sawDidNotRun := false
	want := make([][]string, 0, len(m.Glance))
	for _, gr := range m.Glance {
		row := []string{gr.Title, gr.Params}
		for _, g := range m.Groups {
			gc := gr.Cells[g.Label]
			cell := mdGlanceCell(gc.Cell(m.Baselines[g.Label]))
			if cell == "-" {
				sawDidNotRun = true
			}
			row = append(row, cell)
		}
		want = append(want, row)
	}
	if !sawDidNotRun {
		t.Fatal("fixture invariant broken: no group whose baseline did not run the row, so the fallback is untested")
	}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf) {
  eq(cellsOf(T.glanceTable(MODEL.glance, MODEL.baselines)), want,
     "every Results cell reads exactly what report.md prints");
};
`)
}

// TestClientMatchesMarkdownOnTheReviewedFixture runs the fixture the Markdown golden is
// reviewed from through the client and compares both surfaces where they render the same
// decisions: the Results cells and every table's values caption. The synthetic fixtures
// above pin one shape each; this one pins the artifact a reader actually reviews.
func TestClientMatchesMarkdownOnTheReviewedFixture(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)

	glance := make([][]string, 0, len(m.Glance))
	for _, gr := range m.Glance {
		row := []string{gr.Title, gr.Params}
		for _, g := range m.Groups {
			gc := gr.Cells[g.Label]
			row = append(row, mdGlanceCell(gc.Cell(m.Baselines[g.Label])))
		}
		glance = append(glance, row)
	}
	view := mdView{baselines: m.Baselines}
	var captions []string
	for _, wv := range m.Workloads {
		for _, tbl := range wv.Tables {
			var b strings.Builder
			b.WriteString(mdValuesCaption(wv.Columns, tbl, view))
			captions = append(captions, normaliseCaption(b.String()))
		}
	}
	// Every table cell of the reviewed fixture, in the notation the report ships in: the
	// synthetic fixtures pin one annotation shape each, this pins the whole artifact
	var cells [][]string
	for _, wv := range m.Workloads {
		for _, tbl := range wv.Tables {
			for _, tr := range tbl.Rows {
				row := make([]string, 0, len(wv.Columns))
				for _, lib := range wv.Columns {
					row = append(row, plainCellText(tr.Cells[lib], view.baseOf(lib), false))
				}
				cells = append(cells, row)
			}
		}
	}
	blob, err := json.Marshal(map[string]any{"glance": glance, "captions": captions, "cells": cells})
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf) {
  eq(cellsOf(T.glanceTable(MODEL.glance, MODEL.baselines)), want.glance,
     "every Results cell of the reviewed fixture matches report.md");
  const state = { absolute: false, baselines: MODEL.baselines };
  const got = [], cells = [];
  MODEL.workloads.forEach(function (wv) {
    (wv.tables || []).forEach(function (tbl) {
      got.push(T.valuesCaption(wv, tbl, state));
      (tbl.rows || []).forEach(function (tr) {
        cells.push(wv.columns.map(function (lib) {
          const td = document.createElement("td");
          const base = (MODEL.baselines || {})[(MODEL.libraries.filter(function (l) { return l.key === lib; })[0] || {}).group] || "";
          T.renderCellInto(td, tr.cells[lib], base, false);
          return td.textContent;
        }));
      });
    });
  });
  eq(got, want.captions, "every values caption of the reviewed fixture matches report.md");
  eq(cells, want.cells, "every table cell of the reviewed fixture matches report.md");
};
`)
}

// plainMD strips the inline Markdown chrome the model carries and the client renders as
// nodes: what is left is the text both surfaces show
func plainMD(s string) string {
	s = strings.ReplaceAll(s, "\\|", "|")
	s = strings.ReplaceAll(s, "**", "")
	return strings.ReplaceAll(s, "`", "")
}

// mdTableRows parses the body rows of the first Markdown table in md into cell slices, so a
// test can compare a rendered table against the client's without a third copy of its shape
func mdTableRows(md string) [][]string {
	var out [][]string
	for _, line := range strings.Split(md, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") || strings.HasPrefix(line, "|---") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		out = append(out, cells)
	}
	return out
}

// TestClientBootRendersWhatMarkdownDoes compares the environment, legend, Results
// caption and methodology with Markdown, both at boot and after a baseline change
func TestClientBootRendersWhatMarkdownDoes(t *testing.T) {
	env := fullEnv()
	env.Executable = Executable{Dirty: true, LocalSources: map[string]Source{mawsModule: {Revision: "library-source", Dirty: true, SHA256: strings.Repeat("ab", 32)}}}
	m := Project(cmpProofSummaries(), env, true, "preset: full\n", cmpProofOptions)

	var envB strings.Builder
	mdEnvHeader(&envB, m.Env)
	envRows := mdTableRows(envB.String())
	if len(envRows) < 10 || envRows[0][0] != "field" {
		t.Fatalf("fixture invariant broken: want a full env manifest to compare, got %v", envRows)
	}
	envRows = envRows[1:] // drop the header row: the client's <thead> is separate

	legend := make([][]string, 0, len(m.Legend))
	for _, le := range m.Legend {
		legend = append(legend, []string{plainMD(le.Notation), plainMD(le.Meaning)})
	}

	// The Results caption and the caveats, as report.md prints them
	var footB strings.Builder
	mdFootnotes(&footB, m.Footnotes)
	caveats := make([]string, 0, len(m.Footnotes.Caveats))
	for _, line := range strings.Split(footB.String(), "\n") {
		if s := strings.TrimPrefix(line, "- "); s != line {
			caveats = append(caveats, plainMD(s))
		}
	}
	if len(caveats) < len(m.Footnotes.Caveats) {
		t.Fatalf("report.md dropped a model caveat: %d bullets for %d caveats", len(caveats), len(m.Footnotes.Caveats))
	}
	caveats = caveats[:len(m.Footnotes.Caveats)]

	// A baseline the fixture ran, other than the configured one: switching to it must
	// re-render the Results column from the model's own cell for that baseline
	const altBase = "nbio"
	altGlance := make([]string, 0, len(m.Glance))
	for _, gr := range m.Glance {
		altGlance = append(altGlance, mdGlanceCell(gr.Cells[groupEpoll].Cell(altBase)))
	}

	blob, err := json.Marshal(map[string]any{
		"env": envRows, "legend": legend, "caption": plainMD(m.GlanceCaption),
		"caveats": caveats, "alt_glance": altGlance,
	})
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf, page) {
  // The boot really ran: the store exists and the render target has sections in it
  eq(!!page.store(), true, "the client booted and registered its store");
  eq(page.q("details.sec").length > 0, true, "the boot rendered the document sections");

  const rowsOf = (t) => t.children[t.children.length - 1].children
    .map(tr => tr.children.map(td => td.textContent));
  eq(rowsOf(page.q("table.env-table")[0]), want.env,
     "the environment manifest reads exactly what report.md prints, in the same order");
  eq(rowsOf(page.q("table.legend-table")[0]), want.legend,
     "the reading legend reads exactly what report.md prints");

  // The Results caption: without it a cell's "+18% (gws)" names no quantity
  const resSec = page.q("details.sec").filter(d => d.children[0].textContent === "Results")[0];
  eq(!!resSec, true, "the Results section exists");
  eq(resSec.children[1].textContent, want.caption,
     "the Results caption is the same sentence report.md carries");

  // Footnotes: one caveat list, folded from the model on both surfaces
  const foot = page.q("div.footnotes")[0];
  eq(foot.children[0].children.slice(0, want.caveats.length).map(li => li.textContent), want.caveats,
     "the methodology caveats read exactly what report.md prints");

  // Every workload section got its captions and its table container
  eq(page.q("[data-table]").length, MODEL.workloads.reduce((n, w) => n + (w.tables || []).length, 0),
     "every metric table has a container the effect refills");
  eq(page.q("p.note.small").length > MODEL.workloads.length, true, "the captions rendered");

  // The values controls: the mode switch plus one baseline selector per present group
  eq(!!page.byId["values-mode"], true, "the values notation switch is in the toolbar");
  MODEL.groups.forEach(function (g) {
    const id = "baseline-" + g.label.toLowerCase().replace(/[^a-z0-9]+/g, "-");
    eq(page.byId[id] ? page.byId[id].value : "", MODEL.baselines[g.label],
       "the " + g.label + " baseline selector opens on the model's baseline");
  });

  // Switching a baseline re-renders the Results column from the model's cell for it
  const before = cellsOf(page.byId["glance-container"].children[0]);
  page.store().setBaseline("event loop", "nbio");
  page.Alpine.run();
  const after = cellsOf(page.byId["glance-container"].children[0]);
  eq(after.map(r => r[2]), want.alt_glance,
     "switching the baseline re-renders the Results column as report.md would print it");
  eq(before.map(r => r[2]).join("|") !== after.map(r => r[2]).join("|"), true,
     "and the two baselines really do render differently, or the switch proves nothing");
};
`)
}

// plainCellText is a table cell's rendered text with the Markdown-only markup removed:
// the bold wrapper and the escaped bimodal separator, which the client draws as a styled
// span instead. What is left is the string both surfaces must show.
func plainCellText(c Cell, base string, absolute bool) string {
	s := strings.ReplaceAll(mdCell(c, base, absolute), "**", "")
	return strings.ReplaceAll(s, " \\| ", "|")
}

// TestClientTableCellsMatchMarkdown pins the table cells across the boundary in both
// notations, over the shapes that carry an honesty annotation: a multiple, an absolute
// with no ratio, a bound tag, a bimodal mode pair, a floored cell, and one that did not
// run
func TestClientTableCellsMatchMarkdown(t *testing.T) {
	const m = "allocs_per_op"
	cols := []string{"maws-engine", "nbio"}
	rows := []rowEntry{
		{cell: result.Cell{Size: 256}, byLib: map[string]CellSummary{
			"maws-engine": okCellCI(m, 4, 3.9, 4.1, false),
			"nbio":         okCellCI(m, 8, 7.9, 8.1, true),
		}},
		{cell: result.Cell{Size: 1024}, byLib: map[string]CellSummary{
			"maws-engine": okCellCI(m, 4, 3.9, 4.1, false),
			"nbio": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {
				N: 5, Median: 3000, Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3,
			}}},
		}},
		// The baseline is below the measurement floor here: the whole row falls back
		{cell: result.Cell{Size: 4096}, byLib: map[string]CellSummary{
			"maws-engine": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{
				"ops": {Median: 1e6}, m: {N: 5, Median: 0.0001},
			}},
		}},
		// A client-bound bimodal cell: a mode pair carrying a bound tag. It is the only
		// shape that reaches the client's own boundText, which nothing else drives.
		{cell: result.Cell{Size: 16384}, byLib: map[string]CellSummary{
			"maws-engine": okCellCI(m, 4, 3.9, 4.1, false),
			"nbio": {Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{m: {
				N: 5, Median: 3000, Bimodal: true, ModeLo: 1000, ModeHi: 5000, ModeLoN: 2, ModeHiN: 3,
			}}},
		}},
	}
	tbl := projectTable(MetricDef{Metric: m, LowerBetter: true}, cols, rows, map[string]bool{"size": true})
	// A second table on a higher-is-better metric, so the mode pair's bound tag is a floor
	// here and a ceiling above: the client renders that tag itself, and one direction of it
	// is not the rule
	const mb = "mb_per_sec"
	mbRows := []rowEntry{{cell: result.Cell{Size: 256}, byLib: map[string]CellSummary{
		"maws-engine": okCellCI(mb, 1000, 990, 1010, false),
		"nbio": {Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{mb: {
			N: 5, Median: 700, Bimodal: true, ModeLo: 400, ModeHi: 900, ModeLoN: 2, ModeHiN: 3,
		}}},
	}}}
	mbTbl := projectTable(MetricDef{Metric: mb, Label: "throughput"}, cols, mbRows, map[string]bool{"size": true})
	tables := []MetricTable{tbl, mbTbl}
	model := Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines: map[string]string{groupEpoll: "maws-engine"},
		Legend:    []LegendEntry{},
		Groups:    []GroupDef{{Label: groupEpoll, Members: []string{"maws-engine", "nbio"}}},
		Libraries: []LibraryDef{
			{Key: "maws-engine", Label: "maws-engine", Group: groupEpoll, Color: "#f00"},
			{Key: "nbio", Label: "nbio", Group: groupEpoll, Color: "#00f"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: tbl.Metric, Columns: cols, Tables: tables,
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}

	want := map[string][][]string{}
	for _, mode := range []struct {
		key      string
		absolute bool
	}{{"relative", false}, {"absolute", true}} {
		for _, t2 := range tables {
			for _, tr := range t2.Rows {
				row := make([]string, 0, len(cols))
				for _, lib := range cols {
					row = append(row, plainCellText(tr.Cells[lib], "maws-engine", mode.absolute))
				}
				want[mode.key] = append(want[mode.key], row)
			}
		}
	}
	if want["relative"][0][1] != "x2.00 ±1% (range) ⚠noisy" {
		t.Fatalf("fixture invariant broken: want a multiple with annotations, got %q", want["relative"][0][1])
	}
	if !strings.Contains(want["relative"][1][1], "|") || !strings.Contains(want["relative"][2][0], "≈0") {
		t.Fatalf("fixture invariant broken: want a bimodal pair and a floored cell, got %v", want["relative"])
	}
	// Both directions of the bound tag: the client writes " (floor)" and " (ceiling)" itself,
	// and only a bound mode pair reaches that code at all
	if !strings.Contains(want["relative"][3][1], "(ceiling)") || !strings.Contains(want["relative"][4][1], "(floor)") {
		t.Fatalf("fixture invariant broken: want a bound mode pair in each direction, got %q and %q",
			want["relative"][3][1], want["relative"][4][1])
	}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, model, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  ["relative", "absolute"].forEach(function (mode) {
    const got = [];
    MODEL.workloads[0].tables.forEach(function (tbl) {
      tbl.rows.forEach(function (tr) {
        got.push(MODEL.workloads[0].columns.map(function (lib) {
          const td = document.createElement("td");
          T.renderCellInto(td, tr.cells[lib], "maws-engine", mode === "absolute");
          return td.textContent;
        }));
      });
    });
    eq(got, want[mode], "the " + mode + " table cells read exactly what report.md prints");
  });
};
`)
}

// tooltipModel projects one latency row per size for direct Results/tooltip comparison.
// Pairs cover both gap directions, sub-half-percent rounding, noise and interval ties.
func tooltipModel() Model {
	const p99 = "p99_ns"
	cell := func(lib string, size int, med, lo, hi float64, noisy bool) CellSummary {
		return CellSummary{
			Cell:   result.Cell{Lib: lib, Workload: "latency", Size: size, Conns: 1},
			Status: "ok", Reps: 5,
			Metrics: map[string]stat.Summary{p99: {
				N: 5, Median: med, CILo: lo, CIHi: hi, CIKind: stat.CIKindOrderStat, Noisy: noisy,
			}},
		}
	}
	return Project([]CellSummary{
		// separated, baseline ahead
		cell("maws-engine", 1024, 100, 99, 101, false),
		cell("nbio", 1024, 166, 164, 168, false),
		// separated, baseline behind, and both sides noisy on the baseline's own cell
		cell("maws-engine", 4096, 100, 98, 102, true),
		cell("nbio", 4096, 150, 148, 152, false),
		// separated, baseline behind by more than the scale's midpoint
		cell("maws-engine", 65536, 400, 396, 404, false),
		cell("nbio", 65536, 200, 198, 202, false),
		// separated by under half a percent
		cell("maws-engine", 131072, 70.66430, 70.66, 70.67, false),
		cell("nbio", 131072, 70.48853, 70.48, 70.49, false),
		// the same pair with intervals that overlap: a statistical tie
		cell("maws-engine", 262144, 70.66430, 63.6, 77.7, false),
		cell("nbio", 262144, 70.48853, 63.4, 77.5, false),
	}, Env{}, false, "", Options{BaseEpoll: "maws-engine"})
}

// glanceVerdict is the Results cell's whole statement about a pair, with none of the
// chrome that is only the table's: the gap or ~tie, plus the noise marker where the cell
// carries one. It is read off the projected cell rather than recomputed, so a test cannot
// agree with the client while both disagree with report.md.
func glanceVerdict(c Cell) string {
	if strings.Contains(c.Suffix, "⚠") {
		return c.Core + "⚠"
	}
	return c.Core
}

// TestClientTooltipGapMatchesResults pins the chart tooltip to the Results verdict: one
// gap, one magnitude, one sign convention, one rounding, and one decision about whether a
// gap may be stated at all. Every expectation here is the Results cell of the same pair at
// the same sweep value, so the two surfaces are compared rather than each compared to a
// restatement of the rule, which is what lets a tooltip state a firm percent for a pair the
// Results table of the same report calls a tie, or drop the noise marker that cell carries.
// The summary panel draws no interval, so an unqualified percent there is the only thing a
// reader has to go on.
func TestClientTooltipGapMatchesResults(t *testing.T) {
	m := tooltipModel()
	wv := m.Workloads[0]
	tbl := wv.Tables[0]
	if len(m.Glance) != len(tbl.Rows) {
		t.Fatalf("fixture invariant broken: %d Results rows over %d table rows",
			len(m.Glance), len(tbl.Rows))
	}
	// Sorted pairs, not a map: the comparison is over one canonical order on both sides
	var want [][]string
	seen := map[string]bool{}
	for i, tr := range tbl.Rows {
		if len(tr.Cells) != 2 {
			t.Fatalf("fixture invariant broken: row %q is not a single pair", tr.Label)
		}
		for _, lib := range wv.Columns {
			rival := "nbio"
			if lib == rival {
				rival = "maws-engine"
			}
			c := m.Glance[i].Cells[groupEpoll].Cell(lib)
			// Each sweep value is one row, so the cell's rival is the other member and the
			// two surfaces divide the same pair of figures
			if !strings.Contains(c.Suffix, "("+libLabel(rival)+")") {
				t.Fatalf("Results cell for %s at %s does not state its gap against %s: %q%q",
					lib, tr.SizeLabel, rival, c.Core, c.Suffix)
			}
			seen[glanceVerdict(c)] = true
			want = append(want, []string{lib + "|" + tr.SizeLabel, libLabel(rival) + " " + glanceVerdict(c)})
		}
	}
	sort.Slice(want, func(i, j int) bool { return want[i][0] < want[j][0] })
	// The fixture has to hold every verdict the two surfaces could disagree about, or the
	// comparison is about nothing: a tie a percent would overclaim, a noise marker a tooltip
	// can drop, the sub-half-percent gap an integer rounding would print as a dead heat, and
	// a plain gap in each direction
	for _, verdict := range []string{"~tie", "+50%⚠", "-0.2%", "+66%", "-100%"} {
		if !seen[verdict] {
			t.Fatalf("fixture invariant broken: no Results cell states %q, so the tooltip "+
				"cannot diverge from one; got %v", verdict, want)
		}
	}
	// The Go half: the title over that figure states the two decisions the client makes
	// beside it, because a panel that draws no interval gives a reader nothing else to read
	// a ~tie or a ⚠ against
	for _, phrase := range []string{"~tie", "intervals overlap", "⚠", "noisy"} {
		if !strings.Contains(summaryGapTitle, phrase) {
			t.Errorf("the summary tooltip title does not state %q: %q", phrase, summaryGapTitle)
		}
	}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0];
  [true, false].forEach(function (relative) {
    const rows = T.summaryRowsFor(wv, "size", new Set(), "event loop", relative, "maws-engine");
    const got = rows.map(function (r) { return [r.lib + "|" + r.sizeLabel, r.cmp]; });
    got.sort(function (a, b) { return a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0; });
    eq(got, want, "the tooltip gap states the Results verdict (relative=" + relative + ")");
  });
};
`)
}

// TestClientChartNotesNameTheNotation pins what a panel says about its own notation: a
// normalised panel carries the caveat for its shape, and a panel that cannot be
// normalised while the page is in multiples says why it is absolute instead of sitting
// unmarked among relative ones.
func TestClientChartNotesNameTheNotation(t *testing.T) {
	m := clientModel()
	if m.ChartNote == "" || m.SummaryChartNote == "" || m.UngroupedChartNote == "" {
		m.ChartNote, m.SummaryChartNote = chartRelativeNote, summaryRelativeNote
		m.UngroupedChartNote = ungroupedChartNote
	}
	runClientAsserts(t, m, `
module.exports = function (T, MODEL, eq) {
  const rel = { absolute: false, baselines: MODEL.baselines };
  const abs = { absolute: true, baselines: MODEL.baselines };
  const detail = { workload: "echo", cgroup: "event loop", summary: false, metric: "mb_per_sec" };
  const summary = { workload: "echo", cgroup: "event loop", summary: true, metric: "mb_per_sec" };
  const ungrouped = { workload: "echo", cgroup: "", summary: false, metric: "mb_per_sec" };

  eq(T.chartNoteFor(detail, true, rel), MODEL.chart_note, "a normalised detail panel carries the whisker caveat");
  eq(T.chartNoteFor(summary, true, rel), MODEL.summary_chart_note, "a normalised summary panel carries its own caveat");
  eq(T.chartNoteFor(ungrouped, false, rel), MODEL.ungrouped_chart_note,
     "a panel that cannot be normalised says so while the page is in multiples");
  eq(T.chartNoteFor(ungrouped, false, abs) + T.chartNoteFor(detail, false, abs), "",
     "in the absolute view the whole page is absolute, so no panel repeats it");

};
`)
}

// TestClientPctTextMatchesGo compares Go and JS gap formatting across rounding
// boundaries, including small positive and negative percentages.
func TestClientPctTextMatchesGo(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	corpus := []float64{0, 0.02, -0.02, 0.2495, -0.2495, 0.5, -0.5, 0.51, -0.51,
		0.6, -0.6, 1.5, -1.5, 2.5, -2.5, 66.4, -66.4, 99.5, -99.5, 1e6, 2.7e8}
	for k := 0; k < 400; k++ {
		mag := math.Pow(10, float64(rng.Intn(9))-3) * rng.Float64()
		if k%2 == 0 {
			mag = -mag
		}
		corpus = append(corpus, mag)
	}
	want := make([]string, len(corpus))
	for i, pct := range corpus {
		want[i] = pctText(pct)
	}
	in, err := json.Marshal(corpus)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, clientModel(), `
const corpus = `+string(in)+`, want = `+string(out)+`;
module.exports = function (T, MODEL, eq) {
  eq(corpus.map(T.pctText), want, "every gap prints the same string in the browser as in report.md");
};
`)
}

// sortModel is a table whose per-row baselines differ enough that the absolute order of a
// column and its relative order are different orders, plus a row the baseline cannot
// anchor (which shows an absolute among multiples)
func sortModel() Model {
	const m = "allocs_per_op"
	cols := []string{"maws-engine", "nbio"}
	ok := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{m: {N: 5, Median: v}}}
	}
	bound := func(v float64) CellSummary {
		return CellSummary{Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{m: {N: 5, Median: v}}}
	}
	rows := []rowEntry{
		{cell: result.Cell{Size: 256}, byLib: map[string]CellSummary{"maws-engine": ok(10), "nbio": ok(20)}},
		{cell: result.Cell{Size: 1024}, byLib: map[string]CellSummary{"maws-engine": ok(100), "nbio": ok(50)}},
		{cell: result.Cell{Size: 4096}, byLib: map[string]CellSummary{"maws-engine": ok(4), "nbio": ok(12)}},
		// The baseline is a one-sided bound in these three, so they keep absolutes - and the
		// absolutes are out of order in model order, which is the only way to see whether the
		// sort ordered them or merely pushed them to the end
		{cell: result.Cell{Size: 16384}, byLib: map[string]CellSummary{"maws-engine": bound(10), "nbio": ok(30)}},
		{cell: result.Cell{Size: 65536}, byLib: map[string]CellSummary{"maws-engine": bound(10), "nbio": ok(45)}},
		{cell: result.Cell{Size: 262144}, byLib: map[string]CellSummary{"maws-engine": bound(10), "nbio": ok(15)}},
	}
	tbl := projectTable(MetricDef{Metric: m, Label: "allocs/op", LowerBetter: true}, cols, rows, map[string]bool{"size": true})
	return Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines: map[string]string{groupEpoll: "maws-engine"},
		Legend:    []LegendEntry{},
		Groups:    []GroupDef{{Label: groupEpoll, Members: cols}},
		Libraries: []LibraryDef{
			{Key: "maws-engine", Label: "maws-engine", Group: groupEpoll, Color: "#f00"},
			{Key: "nbio", Label: "nbio", Group: groupEpoll, Color: "#00f"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: tbl.Metric, Columns: cols, Tables: []MetricTable{tbl},
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}
}

// TestClientSortsByWhatItDisplays pins that clicking a column header orders the column a
// reader can see. In the relative view each cell is a multiple of its own row's baseline,
// and the divisor differs per row, so keying the sort on the raw value leaves the sorted
// column visibly unordered - the one thing sorting it is for. A row whose baseline anchored
// nothing shows an absolute, which is not comparable with a multiple: those sort after every
// multiple, and among themselves, because they are all one unit. Leaving them in model order
// under a rendered sort arrow orders nothing for the reader who clicked it.
func TestClientSortsByWhatItDisplays(t *testing.T) {
	m := sortModel()
	// The two notations sort the column into two different orders, so keying the sort on the
	// raw value cannot satisfy both
	wantRel := []string{"4KiB", "256B", "1KiB", "64KiB", "16KiB", "256KiB"} // x3.00, x2.00, x0.50, then 45, 30, 15
	wantAbs := []string{"1KiB", "64KiB", "16KiB", "256B", "256KiB", "4KiB"} // 50, 45, 30, 20, 15, 12
	if wantRel[0] == wantAbs[0] {
		t.Fatal("fixture invariant broken: the two notations must sort the column differently")
	}
	// The fallback block has to be out of order in model order, or "the absolutes are sorted"
	// and "the absolutes were left alone" look the same
	fallback := []string{"16KiB", "64KiB", "256KiB"}
	inModelOrder := true
	for i, label := range wantRel[len(wantRel)-len(fallback):] {
		if label != fallback[i] {
			inModelOrder = false
		}
	}
	if inModelOrder {
		t.Fatal("fixture invariant broken: the expected fallback order is the model order, so an " +
			"unsorted absolute block would pass")
	}
	blob, err := json.Marshal(map[string][]string{"relative": wantRel, "absolute": wantAbs})
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0], tbl = wv.tables[0];
  [["relative", false], ["absolute", true]].forEach(function (mode) {
    const state = {
      hidden: new Set(), highlight: null, rowFilter: "", filteredCols: null,
      sort: { "echo::allocs_per_op": { lib: "nbio", dir: "desc" } },
      baselines: MODEL.baselines, absolute: mode[1],
      onSort: function () {}, onHighlight: function () {},
    };
    const container = document.createElement("div");
    T.renderTable(container, wv, tbl, state);
    const wrap = container.children[container.children.length - 1];
    const table = wrap.children[0];
    const rows = table.children[table.children.length - 1].children
      .map(function (tr) { return tr.children.map(function (td) { return td.textContent; }); });
    eq(rows.map(function (r) { return r[0]; }), want[mode[0]],
       "the " + mode[0] + " view sorts rows by what the sorted column displays");
    // ... and the displayed column really is monotone, not merely in the expected order.
    // The figures are read out of the cells in the notation each is printed in - a multiple
    // starts with x, an absolute does not - so this arm has teeth in both views.
    const shown = rows.map(function (r) { return r[2]; });
    const relView = !mode[1];
    const figs = shown.map(function (s) {
      const mm = /^(x?)([0-9]+(?:\.[0-9]+)?)$/.exec(s.trim());
      return mm ? { mult: mm[1] === "x", v: +mm[2] } : null;
    });
    eq(figs.every(function (f) { return f != null; }), true,
       "every cell of the sorted " + mode[0] + " column is a figure: " + JSON.stringify(shown));
    // Consecutive runs of one notation. A relative column here holds two - the multiples,
    // then the absolutes its baseline could not divide - and an absolute column one. Exactly
    // that many runs is what says the two never interleave; each run being monotone is what
    // says the sort ordered all of the column and not just its first block.
    const blocks = [];
    figs.forEach(function (f) {
      const last = blocks[blocks.length - 1];
      if (last && last.mult === f.mult) last.vs.push(f.v); else blocks.push({ mult: f.mult, vs: [f.v] });
    });
    eq(blocks.length, relView ? 2 : 1,
       "the " + mode[0] + " column holds one run per notation: " + JSON.stringify(shown));
    eq(blocks[0].mult, relView, "the column's own notation sorts first: " + JSON.stringify(shown));
    blocks.forEach(function (bl, bi) {
      eq(bl.vs.length >= 3, true,
         "run " + bi + " of the " + mode[0] + " column has figures to check: " + JSON.stringify(shown));
      for (var i = 1; i < bl.vs.length; i++) {
        eq(bl.vs[i - 1] >= bl.vs[i], true,
           "run " + bi + " of the " + mode[0] + " column is ordered as displayed: " + JSON.stringify(shown));
      }
    });
  });
};
`)
}

// TestClientDenominatorMatchesTheMarkdownOne pins the divisor across the boundary. The
// projection refuses to divide by a value the report will only print as 0; a chart that
// re-derives the rule instead of reading that decision divides anyway, and draws bars in
// a notation the table beneath it is not in. The panel then has to stay absolute and say
// so, rather than render empty beside a fully populated table.
func TestClientDenominatorMatchesTheMarkdownOne(t *testing.T) {
	cols, rows := printAsZeroRows()
	tbl := projectTable(MetricDef{Metric: "allocs_per_op", Label: "allocs/op", LowerBetter: true}, cols, rows, map[string]bool{})
	if tbl.Rows[0].Cells["maws-conn"].Plot == nil {
		t.Fatal("fixture invariant broken: the refused baseline must still carry a Plot, or the client has nothing to refuse")
	}
	// A second table the same baseline does anchor: the note under the refused panel ends
	// "while the rest of the page is in multiples", so the page has to have something in
	// multiples for it to be printed at all
	anchored := projectTable(MetricDef{Metric: "mb_per_sec", Label: "throughput"}, cols, []rowEntry{{
		cell: result.Cell{Size: 4096, Conns: 100},
		byLib: map[string]CellSummary{
			"maws-conn": okCellCI("mb_per_sec", 1000, 980, 1020, false),
			"gorilla":    okCellCI("mb_per_sec", 800, 780, 820, false),
		},
	}}, map[string]bool{})
	if !anchored.Anchors["maws-conn"].Anchored {
		t.Fatal("fixture invariant broken: the second table must be one the baseline anchors")
	}
	m := Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines:           map[string]string{groupGPC: "maws-conn"},
		Legend:              []LegendEntry{},
		Groups:              []GroupDef{{Label: groupGPC, Members: cols}},
		UngroupedChartNote:  ungroupedChartNote,
		UnanchoredChartNote: unanchoredChartNote,
		Libraries: []LibraryDef{
			{Key: "maws-conn", Label: "maws-conn", Group: groupGPC, Color: "#f00"},
			{Key: "gorilla", Label: "gorilla", Group: groupGPC, Color: "#00f"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: tbl.Metric, Columns: cols,
			Tables: []MetricTable{tbl, anchored},
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}

	runClientAsserts(t, m, `
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0];
  const rel = { absolute: false, baselines: MODEL.baselines, hidden: new Set() };
  const panel = { workload: "echo", metric: "allocs_per_op", cgroup: "goroutine per conn", summary: false };

  eq(T.chartRowsFor(wv, "allocs_per_op", new Set(), "goroutine per conn", true, "maws-conn"), [],
     "a baseline report.md refuses as a denominator anchors no chart row either");
  eq(T.panelRelative(panel, rel), false,
     "a panel whose baseline anchored nothing is drawn absolute, not empty");
  eq(T.chartNoteFor(panel, false, rel), MODEL.unanchored_chart_note,
     "and it says why it is absolute while the rest of the page is in multiples");
  eq(T.chartNoteFor(panel, false, rel) === MODEL.ungrouped_chart_note, false,
     "its columns do have a baseline, so it must not claim they belong to no group");
  // ... and the claim it does make is true of this page: another panel really is in multiples
  eq(T.charts().filter(c => T.panelRelative(c, rel)).length > 0, true,
     "some panel is in multiples, or the note's own closing clause would be false");

  const absolute = T.chartRowsFor(wv, "allocs_per_op", new Set(), "goroutine per conn", false, "");
  eq(absolute.length, 2, "the absolute panel still plots both cells");
};
`)
}

// TestClientSoleAnchorPanelIsRelative pins the other arm of the same decision: a table where
// only the baseline itself could anchor is still in multiples, and its panel has to follow -
// its column reads x1.00 in report.md, and a panel that fell back to absolutes beside it
// would put a raw unit under a table of ones. panelAnchored reads the projection's answer,
// which distinguishes "nothing anchored" from "only the anchor did"; ignoring the second
// collapses the two
func TestClientSoleAnchorPanelIsRelative(t *testing.T) {
	const mb = "mb_per_sec"
	cols := []string{"maws-conn", "gorilla"}
	rows := []rowEntry{{cell: result.Cell{Conns: 1000}, byLib: map[string]CellSummary{
		"maws-conn": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: {N: 5, Median: 900, CILo: 890, CIHi: 910}}},
		// bimodal: a mixture median anchors nothing, so no multiple is read against the base
		"gorilla": {Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: {
			N: 5, Median: 500, Bimodal: true, ModeLo: 200, ModeHi: 800, ModeLoN: 2, ModeHiN: 3,
		}}},
	}}}
	tbl := projectTable(MetricDef{Metric: mb, Label: "throughput"}, cols, rows, map[string]bool{})
	a := tbl.Anchors["maws-conn"]
	if !a.SoleBase || a.Anchored {
		t.Fatalf("fixture invariant broken: want a sole-base anchor, got %+v", a)
	}
	m := Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines:           map[string]string{groupGPC: "maws-conn"},
		Legend:              []LegendEntry{},
		Groups:              []GroupDef{{Label: groupGPC, Members: cols}},
		UngroupedChartNote:  ungroupedChartNote,
		UnanchoredChartNote: unanchoredChartNote,
		ChartNote:           chartRelativeNote,
		Libraries: []LibraryDef{
			{Key: "maws-conn", Label: "maws-conn", Group: groupGPC, Color: "#f00"},
			{Key: "gorilla", Label: "gorilla", Group: groupGPC, Color: "#00f"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: tbl.Metric, Columns: cols, Tables: []MetricTable{tbl},
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}

	runClientAsserts(t, m, `
module.exports = function (T, MODEL, eq) {
  const rel = { absolute: false, baselines: MODEL.baselines, hidden: new Set() };
  const panel = { workload: "echo", metric: "mb_per_sec", cgroup: "goroutine per conn", summary: false };
  eq(T.panelRelative(panel, rel), true,
     "a table only its own baseline could anchor is still in multiples, so its panel is too");
  eq(T.chartNoteFor(panel, true, rel), MODEL.chart_note,
     "and it carries the relative caveat, not the absolute-panel one");
  const rows = T.chartRowsFor(MODEL.workloads[0], "mb_per_sec", new Set(), "goroutine per conn", true, "maws-conn");
  eq(rows.map(r => [r.lib, r.value]), [["maws-conn", 1]],
     "the anchor plots at 1.00 and the cell that anchors nothing plots nothing");
};
`)
}

// collapsedGapModel separates paired-row ratios from ratios of collapsed medians.
// The non-baseline pair shares two rows its baseline cannot anchor: a bound and a
// sub-resolution value. Six eligible rows for that pair and four against the baseline
// exercise even-count medians. All paired intervals are disjoint.
func collapsedGapModel(t *testing.T) Model {
	t.Helper()
	const mb = "mb_per_sec"
	cols := []string{"maws-conn", "gorilla", "coder"}
	ok := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: {N: 5, Median: v, CILo: v * 0.99, CIHi: v * 1.01}}}
	}
	bound := func(v float64) CellSummary {
		return CellSummary{Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{mb: {N: 5, Median: v}}}
	}
	rows := []rowEntry{
		{cell: result.Cell{Size: 256, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": ok(10), "gorilla": ok(11), "coder": ok(12)}},
		{cell: result.Cell{Size: 1024, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": ok(100), "gorilla": ok(200), "coder": ok(300)}},
		{cell: result.Cell{Size: 4096, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": ok(50), "gorilla": ok(52), "coder": ok(60)}},
		{cell: result.Cell{Size: 16384, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": bound(20), "gorilla": ok(80), "coder": ok(160)}},
		{cell: result.Cell{Size: 65536, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": ok(0.04), "gorilla": ok(0.08), "coder": ok(0.16)}},
		{cell: result.Cell{Size: 262144, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": ok(7), "gorilla": ok(9), "coder": ok(11)}},
	}
	tbl := projectTable(MetricDef{Metric: mb, Label: "throughput"}, cols, rows, map[string]bool{"size": true})
	return Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines: map[string]string{groupGPC: "maws-conn"},
		Legend:    []LegendEntry{},
		Groups:    []GroupDef{{Label: groupGPC, Members: cols}},
		Libraries: []LibraryDef{
			{Key: "maws-conn", Label: "maws-conn", Group: groupGPC, Color: "#f00"},
			{Key: "gorilla", Label: "gorilla", Group: groupGPC, Color: "#00f"},
			{Key: "coder", Label: "coder", Group: groupGPC, Color: "#0f0"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: tbl.Metric, Columns: cols, Tables: []MetricTable{tbl},
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}
}

// geoMid is the middle of a set of ratios the way geoMedian in report.js is: the middle
// element, or the geometric mean of the two middle ones at an even count - the only average
// of a ratio that reads the same size from either side of the pair
func geoMid(rs []float64) float64 {
	s := append([]float64{}, rs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return math.Sqrt(s[n/2-1] * s[n/2])
}

// TestClientSummaryTooltipGapIsOneNumber checks gap invariance across notation,
// baseline selection and hover direction. Expectations use eligible shared rows,
// including rows omitted from the plotted panel, and verify the Go tooltip title.
func TestClientSummaryTooltipGapIsOneNumber(t *testing.T) {
	m := collapsedGapModel(t)
	tbl := m.Workloads[0].Tables[0]

	// The gap the table's own rows support, for a pair that does not contain the baseline:
	// the middle of the per-row ratios over every row both libraries measured, including the
	// ones a relative panel drops because the baseline could not anchor them
	ratios := func(a, b string, keep func(x, y Cell) bool) []float64 {
		var out []float64
		for _, tr := range tbl.Rows {
			x, y := tr.Cells[a], tr.Cells[b]
			if x.Value == nil || y.Value == nil {
				t.Fatalf("fixture invariant broken: %s and %s must both produce a figure in every row", a, b)
			}
			if keep(x, y) {
				out = append(out, *x.Value / *y.Value)
			}
		}
		return out
	}
	every := func(Cell, Cell) bool { return true }
	divides := func(x, y Cell) bool {
		return x.Plot != nil && y.Plot != nil && x.Bound == "" && y.Bound == "" &&
			!x.Plot.NoRatio && !y.Plot.NoRatio
	}
	var plotted []float64
	for _, tr := range tbl.Rows {
		if _, ok := tr.Cells["maws-conn"].Rel["maws-conn"]; ok {
			plotted = append(plotted, *tr.Cells["gorilla"].Value / *tr.Cells["coder"].Value)
		}
	}
	pair := ratios("gorilla", "coder", every)
	mid := geoMid(pair)
	pct, ok := marginPct(mid, 1, false)
	if !ok {
		t.Fatal("fixture invariant broken: the per-row gap must be statable")
	}
	// pct is gorilla's standing against coder, so it is gorilla's own tooltip entry; coder's
	// states the same gap with the sign flipped
	want := map[string]string{"pair": "coder " + pctText(pct), "flip": "gorilla " + pctText(-pct)}

	// The gap against the baseline itself is the other half: it is taken over the rows that
	// leave two figures this report divides, so the bound row and the one that rounds to
	// nothing at its column's ordinary precision are out of it
	base := ratios("maws-conn", "gorilla", divides)
	basePct, ok := marginPct(geoMid(base), 1, false)
	if !ok {
		t.Fatal("fixture invariant broken: the baseline's own gap must be statable")
	}
	want["base"] = "gorilla " + pctText(basePct)

	// The fixture has to carry every shape the two properties fail on, or the assertions
	// below are about nothing: rows a relative panel drops whose omission from the pair's
	// gap would move it, and, on the baseline's own gap, a bound row and a rounds-to-nothing
	// row whose inclusion would move it
	if len(plotted) >= len(pair) {
		t.Fatal("fixture invariant broken: some row the pair's gap keeps must be one the baseline cannot anchor")
	}
	if over := geoMid(plotted); math.Abs(over-mid) < 0.05 {
		t.Fatalf("fixture invariant broken: dropping the unanchored rows must move the pair's gap, got %v and %v", over, mid)
	}
	for _, fold := range []struct {
		what string
		keep func(x, y Cell) bool
	}{
		{"load-limited", func(x, y Cell) bool { return divides(x, y) || x.Bound != "" || y.Bound != "" }},
		{"rounds to nothing", func(x, y Cell) bool {
			return divides(x, y) || (x.Bound == "" && y.Bound == "" && x.Plot != nil && y.Plot != nil)
		}},
	} {
		with := ratios("maws-conn", "gorilla", fold.keep)
		if len(with) <= len(base) {
			t.Fatalf("fixture invariant broken: no %s row stands between the baseline and a gap", fold.what)
		}
		if math.Abs(geoMid(with)-geoMid(base)) < 0.05 {
			t.Fatalf("fixture invariant broken: folding the %s row in must move the gap, got %v and %v",
				fold.what, geoMid(with), geoMid(base))
		}
	}
	// The title the Go renderer writes over that figure states the same scope, both halves
	for _, phrase := range []string{"median per-row gap", "over the rows both measured", "load-limited rows excluded"} {
		if !strings.Contains(summaryGapTitle, phrase) {
			t.Errorf("the summary tooltip title does not state %q: %q", phrase, summaryGapTitle)
		}
	}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0];
  const got = {}, plotted = {};
  [["relative", true], ["absolute", false]].forEach(function (mode) {
    const rows = T.summaryRowsFor(wv, "conns", new Set(), "goroutine per conn", mode[1], "maws-conn");
    const by = {};
    rows.forEach(function (r) { by[r.lib] = r.cmp; });
    got[mode[0]] = by;
    plotted[mode[0]] = rows.map(function (r) { return r.value; });
    eq(by["gorilla"].split(" · ")[1], want.pair,
       "a pair without the baseline states the per-row gap over its own rows (" + mode[0] + ")");
    eq(by["coder"].split(" · ")[1], want.flip,
       "and the other side states the same gap with the sign flipped (" + mode[0] + ")");
    eq(by["maws-conn"].split(" · ")[0], want.base,
       "the baseline's own gap leaves out the rows no ratio can be stated from (" + mode[0] + ")");
  });
  eq(got.relative, got.absolute, "one pair, one gap, whichever notation the page is in");
  // ... and the two notations really do collapse different row sets here, so the equality
  // above is a property of the gap and not of a fixture both arms happen to agree on
  eq(plotted.relative[0] === plotted.absolute[0], false,
     "the fixture's two notations plot different rows");
};
`)
}

// loadLimitedGapModel is a headline table swept by connection count whose collapsed axis
// holds load-limited rows, in the two arrangements a sibling gap has to answer differently.
// At 100 conns one row is a one-sided bound while measured rows survive beside it, so a gap
// is still stated and folding the bound row in would move it. At 200 conns every row a pair
// shares is bound on at least one side, so there is no gap to state at all - and the group's
// baseline is measured in both of those rows, which keeps that sweep value plotted in the
// relative notation too, so the refusal is reachable from either side of the values switch.
//
// bounded=false is the same table with every bound figure measured outright: the panel then
// has no bound cell anywhere, which is what the spec's own disclosure has to be off for.
func loadLimitedGapModel(t *testing.T, bounded bool) Model {
	t.Helper()
	const mb = "mb_per_sec"
	cols := []string{"maws-conn", "gorilla", "coder"}
	ok := func(v float64) CellSummary {
		return CellSummary{Status: "ok", Reps: 5, Metrics: map[string]stat.Summary{mb: {N: 5, Median: v, CILo: v * 0.99, CIHi: v * 1.01}}}
	}
	bound := func(v float64) CellSummary {
		if !bounded {
			return ok(v)
		}
		return CellSummary{Status: "client_bound", Reps: 5, BoundMetrics: map[string]stat.Summary{mb: {N: 5, Median: v}}}
	}
	rows := []rowEntry{
		{cell: result.Cell{Size: 256, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": ok(10), "gorilla": ok(11), "coder": ok(12)}},
		{cell: result.Cell{Size: 1024, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": ok(100), "gorilla": ok(200), "coder": ok(300)}},
		{cell: result.Cell{Size: 4096, Conns: 100}, byLib: map[string]CellSummary{
			"maws-conn": bound(20), "gorilla": bound(80), "coder": ok(90)}},
		{cell: result.Cell{Size: 256, Conns: 200}, byLib: map[string]CellSummary{
			"maws-conn": ok(50), "gorilla": bound(10), "coder": bound(20)}},
		{cell: result.Cell{Size: 1024, Conns: 200}, byLib: map[string]CellSummary{
			"maws-conn": ok(60), "gorilla": bound(30), "coder": bound(40)}},
	}
	tbl := projectTable(MetricDef{Metric: mb, Label: "throughput"}, cols, rows,
		map[string]bool{"size": true, "conns": true})
	return Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines: map[string]string{groupGPC: "maws-conn"},
		Legend:    []LegendEntry{},
		Groups:    []GroupDef{{Label: groupGPC, Members: cols}},
		Libraries: []LibraryDef{
			{Key: "maws-conn", Label: "maws-conn", Group: groupGPC, Color: "#f00"},
			{Key: "gorilla", Label: "gorilla", Group: groupGPC, Color: "#00f"},
			{Key: "coder", Label: "coder", Group: groupGPC, Color: "#0f0"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: tbl.Metric, Columns: cols, Tables: []MetricTable{tbl},
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}
}

// TestSummaryGapRefusesALoadLimitedRow checks bound rows are excluded from gaps
// but remain disclosed in collapsed points. Verifies the client calculation and
// the Go-built tooltip fields and bound marker together.
func TestSummaryGapRefusesALoadLimitedRow(t *testing.T) {
	m := loadLimitedGapModel(t, true)
	tbl := m.Workloads[0].Tables[0]

	// The gap the table's own rows support at 100 conns, over the rows both libraries
	// measured outright, and the one that folding the bound row back in would state
	ratios := func(a, b string, conns int, withBound bool) []float64 {
		var out []float64
		for _, tr := range tbl.Rows {
			if tr.Conns != conns {
				continue
			}
			ca, cb := tr.Cells[a], tr.Cells[b]
			if ca.Value == nil || cb.Value == nil {
				continue
			}
			if !withBound && (ca.Bound != "" || cb.Bound != "") {
				continue
			}
			out = append(out, *ca.Value / *cb.Value)
		}
		return out
	}
	measured := ratios("maws-conn", "gorilla", 100, false)
	shared := ratios("maws-conn", "gorilla", 100, true)
	if len(measured) < 2 || len(shared) <= len(measured) {
		t.Fatalf("fixture invariant broken: want a bound row beside surviving measured ones, got %v of %v",
			len(measured), len(shared))
	}
	pct, ok := marginPct(geoMid(measured), 1, false)
	if !ok {
		t.Fatal("fixture invariant broken: the measured rows must state a gap")
	}
	stale, ok := marginPct(geoMid(shared), 1, false)
	if !ok || pctText(pct) == pctText(stale) {
		t.Fatalf("fixture invariant broken: the bound row must move the gap, got %q either way", pctText(pct))
	}
	// At 200 conns every row the pair share is bound on at least one side, and the baseline
	// is measured in both, so the sweep value is plotted in both notations with no gap to state
	if len(ratios("maws-conn", "gorilla", 200, false)) != 0 || len(ratios("maws-conn", "gorilla", 200, true)) != 2 {
		t.Fatal("fixture invariant broken: the second sweep value must share only load-limited rows")
	}
	want := map[string]string{"gap": "gorilla " + pctText(pct), "stale": "gorilla " + pctText(stale)}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	// Go half: the title states the exclusion, and a panel holding a bound cell declares
	// both the cap tick that marks one and the count that says how much of a median is one
	if !strings.Contains(summaryGapTitle, "load-limited rows excluded") {
		t.Errorf("summary gap title = %q, want it to name the rows it leaves out", summaryGapTitle)
	}
	for _, relative := range []bool{false, true} {
		spec, _, ok := summaryChartFor(m.Workloads[0], groupGPC, libGroupsOf(m), nil, relative)
		if !ok {
			t.Fatalf("no summary panel (relative=%v)", relative)
		}
		if !hasBoundCapTick(spec) {
			t.Errorf("summary spec (relative=%v) draws a bound point like a measured one: no %q layer",
				relative, boundTest)
		}
		if !hasTooltipField(spec.Layer[0], boundRowsField) {
			t.Errorf("summary spec (relative=%v) hovers a collapsed median without saying how many of "+
				"its rows were load-limited", relative)
		}
	}
	// ... and a panel with no bound cell at all declares neither, so an ordinary run carries
	// no chrome about a condition it does not have
	plain, _, ok := summaryChartFor(loadLimitedGapModel(t, false).Workloads[0], groupGPC,
		libGroupsOf(m), nil, false)
	if !ok {
		t.Fatal("no summary panel for the all-measured fixture")
	}
	if hasBoundCapTick(plain) || hasTooltipField(plain.Layer[0], boundRowsField) {
		t.Error("a panel with no bound cell still declares the bound layer or tooltip field")
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0];
  [["relative", true], ["absolute", false]].forEach(function (mode) {
    const rows = T.summaryRowsFor(wv, "conns", new Set(), "goroutine per conn", mode[1], "maws-conn");
    const at = {};
    rows.forEach(function (r) { at[r.conns + "/" + r.lib] = r; });
    // the bound row is left out of the ratio, not folded into it
    const cmp = at["100/maws-conn"].cmp.split(" · ")[0];
    eq(cmp, want.gap, "the gap leaves the load-limited row out (" + mode[0] + ")");
    eq(cmp === want.stale, false, "and is not the figure that row would have made (" + mode[0] + ")");
    // where the pair share nothing else, the report's own word stands in for a percent
    eq(at["200/maws-conn"].cmp, "gorilla load-limited · coder load-limited",
       "a pair sharing only load-limited rows states no percent (" + mode[0] + ")");
    eq(at["200/gorilla"].cmp.indexOf("coder load-limited") >= 0, true,
       "including between two libraries the load generator limited (" + mode[0] + ")");
  });
  // the point a bound row still belongs to is drawn as the bound it is, and says how much
  // of itself is one
  const abs = {};
  T.summaryRowsFor(wv, "conns", new Set(), "goroutine per conn", false, "maws-conn")
    .forEach(function (r) { abs[r.conns + "/" + r.lib] = r; });
  eq([abs["100/maws-conn"].bound, abs["100/maws-conn"].boundRows], ["floor", "1 of 3 (floor)"],
     "a median over one bound row of three is a floor, and says so");
  eq([abs["100/coder"].bound, abs["100/coder"].boundRows], ["", "none"],
     "and a median over none of them is not");
  eq([abs["200/gorilla"].bound, abs["200/gorilla"].boundRows], ["floor", "2 of 2 (floor)"],
     "a median over nothing but bounds is a floor end to end");
};
`)
}

// hasBoundCapTick reports whether a spec carries the layer that marks a bound figure at the
// value it was measured at - the same filter the detail bars use
func hasBoundCapTick(spec vlSpec) bool {
	for _, l := range spec.Layer {
		for _, tr := range l.Transform {
			if tr.Filter == boundTest {
				return true
			}
		}
	}
	return false
}

// hasTooltipField reports whether a layer's tooltip states one named field
func hasTooltipField(l vlLayer, field string) bool {
	for _, tf := range l.Encoding.Tooltip {
		if tf.Field == field {
			return true
		}
	}
	return false
}

// TestClientStaticCaptionsMatchMarkdown holds the sentences each surface assembles for
// itself against the other's: the Results header, the group caption, the headline and
// supporting metric captions, the fixed-params sentence, and the footnote list including its
// same-reason collapse. Nothing folds these from one model string, so each is free to drift.
func TestClientStaticCaptionsMatchMarkdown(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)
	// A family of exactly three sharing one reason, and one of exactly two sharing another:
	// three is where both surfaces collapse a family into a count line, so a fixture whose
	// families are all comfortably above or below it compares the two renderers everywhere
	// except at the decision. With these, moving either threshold - in either direction -
	// makes one surface print a count line where the other prints the members.
	m.Footnotes.Asymmetries = []string{
		"broadcast/gws - no per-message deflate control",
		"churn/coder - no per-message deflate control",
		"echo/coder 1KiB - reader API differs: buffered reads",
		"echo/gorilla 1KiB - reader API differs: buffered reads",
		"echo/gws 1KiB - reader API differs: buffered reads",
	}
	families := map[string]int{}
	for _, a := range m.Footnotes.Asymmetries {
		families[a[strings.LastIndex(a, " - ")+3:]]++
	}
	sizes := map[int]int{}
	for _, n := range families {
		sizes[n]++
	}
	if sizes[3] == 0 || sizes[2] == 0 {
		t.Fatalf("fixture invariant broken: want a family of exactly 3 (the collapse threshold) and one "+
			"of exactly 2 (the arm below it), got %v", families)
	}

	// The Results header row, as report.md prints it
	var glanceB strings.Builder
	mdAtAGlance(&glanceB, m.Glance, m.Groups, m.GlanceCaption, m.GlanceNote)
	head := mdTableRows(glanceB.String())[0]

	captions := map[string][]string{}
	for _, wv := range m.Workloads {
		var gb strings.Builder
		mdGroupCaption(&gb, wv.Columns, wv.Caption)
		captions["group"] = append(captions["group"], plainMD(strings.Trim(strings.TrimSpace(gb.String()), "_")))
		dir := "higher is better"
		if wv.Headline.LowerBetter {
			dir = "lower is better"
		}
		metric := []string{wv.Headline.Label + " (" + dir + ")"}
		for _, tbl := range wv.Tables[1:] {
			metric = append(metric, normaliseSentence(mdSupportingCaption(tbl.Metric)))
		}
		captions["metric"+wv.Key] = metric
	}

	// The fixed-params sentence and the env-manifest note: two sentences each surface assembles
	// around a model field of its own, which is exactly the shape that drifts silently. In
	var envB strings.Builder
	mdEnvHeader(&envB, m.Env)
	envNote := plainMD(strings.Trim(strings.TrimSpace(envB.String()), "_"))
	if m.Env.HaveEnv || !strings.Contains(envNote, "env.json") {
		t.Fatalf("fixture invariant broken: want the no-manifest note, got %q", envNote)
	}

	var footB strings.Builder
	mdFootnotes(&footB, m.Footnotes)
	var bullets []string
	for _, line := range strings.Split(footB.String(), "\n") {
		if s := strings.TrimPrefix(line, "- "); s != line {
			bullets = append(bullets, plainMD(s))
		}
	}
	if len(bullets) != len(m.Footnotes.Caveats)+3 {
		t.Fatalf("fixture invariant broken: want the caveats plus one collapse line for the family of "+
			"three and two verbatim lines for the family of two, got %v", bullets)
	}

	blob, err := json.Marshal(map[string]any{
		"head": head, "captions": captions, "footnotes": bullets,
		"envNote": envNote,
		"workloads": func() []string {
			var ks []string
			for _, wv := range m.Workloads {
				ks = append(ks, wv.Key)
			}
			return ks
		}(),
	})
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf, page) {
  // The Results header: the group labels are the column headers, with no "best " prefix
  const gt = page.byId["glance-container"].children[0].children[0];
  eq(gt.children[0].children[0].children.map(th => th.textContent), want.head,
     "the Results header reads exactly what report.md prints");

  want.workloads.forEach(function (key, wi) {
    const sec = page.q('details[data-workload="' + key + '"]')[0];
    eq(!!sec, true, "the " + key + " section exists");
    // The group caption is the section's first note paragraph, as report.md's is its
    // first line under the heading
    eq(sec.querySelectorAll("p.note.small")[0].textContent, want.captions.group[wi],
       "the " + key + " group caption reads exactly what report.md prints");
    // One metric node per table, its summary line the caption report.md writes above it
    eq(sec.querySelectorAll("details.metric").map(d => d.children[0].textContent),
       want.captions["metric" + key],
       "the " + key + " metric captions read exactly what report.md prints");
    // The fixed parameters ride on that same line on both surfaces, so no section prints a
    // sentence of its own for them
    eq(sec.querySelectorAll("p.note.small").map(p => p.textContent)
         .filter(n => n.indexOf("All cells") === 0), [],
       "the " + key + " fixed parameters ride on the group caption, as report.md prints them");
  });

  // The footnotes, collapse line included
  const items = page.q("div.footnotes")[0].children[0].children.map(li => li.textContent);
  eq(items, want.footnotes, "the footnote list reads exactly what report.md prints");

  // A run with no env.json says so in the same words on both surfaces
  eq(page.q("p.note").map(p => p.textContent).filter(t => t.indexOf("env.json") >= 0), [want.envNote],
     "the missing-manifest note reads exactly what report.md prints");
};
`)
}

// TestClientOwnLabelsDescribeWhatTheyControl covers the three reader-visible strings the
// browser has and report.md does not, so no cross-surface comparison can reach them: the
// per-workload summary panel's caption, the baseline selector's own label, and the title a
// baseline library's legend chip carries. Each is asserted against the model it describes
// rather than against a copy of its wording, so a reworded string still passes and a string
// describing the wrong thing does not.
func TestClientOwnLabelsDescribeWhatTheyControl(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)
	// The direction word each workload's own headline carries, so the panel caption is
	// compared against its metric rather than against a restated phrase
	want := map[string]any{}
	dirs, labels := map[string]string{}, map[string]string{}
	for _, wv := range m.Workloads {
		dirs[wv.Key] = "higher is better"
		if wv.Headline.LowerBetter {
			dirs[wv.Key] = "lower is better"
		}
		labels[wv.Key] = wv.Headline.Label
	}
	want["dirs"], want["labels"] = dirs, labels
	want["groups"] = func() []string {
		var out []string
		for _, g := range m.Groups {
			out = append(out, g.Label)
		}
		return out
	}()
	want["baselines"] = m.Baselines
	if len(m.Groups) < 2 || len(m.Baselines) < 2 {
		t.Fatalf("fixture invariant broken: want two anchored groups, got %v", m.Baselines)
	}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf, page) {
  const slug = function (s) { return s.toLowerCase().replace(/[^a-z0-9]+/g, "-"); };

  // The summary panel's caption: the workload's own headline metric, its direction, and
  // which axis is swept while the other is collapsed to a median
  MODEL.workloads.forEach(function (wv) {
    const sec = page.q('details[data-workload="' + wv.key + '"]')[0];
    const cap = sec.querySelectorAll("p.note.small").map(p => p.textContent)
      .filter(function (t) { return t.indexOf("Summary: ") === 0; })[0];
    const panel = T.charts().filter(function (c) { return c.summary && c.workload === wv.key; })[0];
    if (!panel) { eq(cap, undefined, wv.key + " has no summary panel, so no caption stands over one"); return; }
    eq(!!cap, true, wv.key + " has a summary panel and a caption over it");
    eq(cap.indexOf(want.labels[wv.key]) > 0, true, "the caption names the panel's own metric: " + cap);
    eq(cap.indexOf(want.dirs[wv.key]) > 0, true, "and which direction is better: " + cap);
    // The collapsed axis is the one the panel does not sweep, and the caption has to say
    // that a point is a median over it - the panel draws one point per swept value
    eq(cap.indexOf("median") > 0, panel.sweep !== "conns",
       "the caption says a point is a median exactly where the panel collapses an axis: " + cap);
  });

  // The baseline selector says which group it re-anchors, in that group's own label
  want.groups.forEach(function (label) {
    const chip = page.byId["baseline-" + slug(label)].parentElement;
    eq(chip.children[0].textContent, "baseline " + label, "the selector is labelled with its own group");
    eq(chip.attrs.title.indexOf(label) > 0, true, "and its title names the group it reads against: " + chip.attrs.title);
  });

  // The baseline library's own legend chip says what hiding it does, and only while the
  // page is in the notation where that is true
  const chipOf = function (lib) { return page.q('.libchip[data-lib="' + lib + '"]')[0]; };
  want.groups.forEach(function (label) {
    const chip = chipOf(want.baselines[label]);
    eq(chip.classList.contains("baseline-lib"), true, want.baselines[label] + " is marked as its group's baseline");
    eq((chip.attrs.title || "").indexOf(label) > 0, true, "and its title names that group: " + chip.attrs.title);
    eq((chip.attrs.title || "").indexOf("1.00") > 0, true, "and what its series still draws when hidden");
  });
  page.store().setAbsolute(true);
  page.Alpine.run();
  want.groups.forEach(function (label) {
    const chip = chipOf(want.baselines[label]);
    eq(chip.classList.contains("baseline-lib"), false, "in absolutes no library is a reference point");
    eq(chip.attrs.title === undefined || chip.attrs.title === null, true,
       "so the chip makes no claim about a 1.00 line: " + chip.attrs.title);
  });
};
`)

	// Every panel above sweeps connection count, so the caption's other arm - a panel that
	// sweeps payload size and collapses connections into each point - needs a run that has
	// one, or the median clause is asserted in one direction only
	sized := collapsedGapModel(t)
	runClientAsserts(t, sized, `
module.exports = function (T, MODEL, eq, cellsOf, page) {
  const wv = MODEL.workloads[0];
  const panel = T.charts().filter(function (c) { return c.summary && c.workload === wv.key; })[0];
  eq(!!panel && panel.sweep, "size", "the fixture's summary panel sweeps payload size");
  const sec = page.q('details[data-workload="' + wv.key + '"]')[0];
  const cap = sec.querySelectorAll("p.note.small").map(p => p.textContent)
    .filter(function (t) { return t.indexOf("Summary: ") === 0; })[0];
  eq(cap.indexOf(wv.headline.label) > 0, true, "the caption names the panel's own metric: " + cap);
  eq(cap.indexOf("median") > 0, true, "and says a point is a median over the axis it collapses: " + cap);
};
`)
}

// normaliseSentence strips what is medium rather than sentence from a Markdown caption:
// the italic wrapper, the bold/backtick chrome, and the trailing period that ends a
// sentence in prose and would be noise on a browser summary line
func normaliseSentence(md string) string {
	return strings.TrimSuffix(plainMD(strings.Trim(strings.TrimSpace(md), "_")), ".")
}

// TestClientChartPanelsWriteTheirNotes drives the embed path itself. setChartNote and
// is the only writer of the line that tells a reader what a panel's bars are in, and it
// sits inside embedChart - which returns before it when no chart runtime is present. A note
// that silently never rendered would have looked exactly like a passing test.
func TestClientChartPanelsWriteTheirNotes(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)
	runClientAsserts(t, m, `
module.exports = function (T, MODEL, eq, cellsOf, page) {
  // Detail panels embed lazily on their metric node's first open, so open them: a gate that
  // only ever saw the eagerly-embedded summary panels never reached the status line at all
  page.q("details.metric").forEach(function (d) { d.open = true; d.dispatch("toggle"); });
  eq(page.embeds.length > 0, true, "panels really embedded (" + page.embeds.length + ")");
  const charts = T.charts();
  const state = { absolute: false, baselines: MODEL.baselines, hidden: new Set() };

  let notes = 0;
  charts.forEach(function (c) {
    if (!c.embedded) return;
    const n = page.byId["chart-note-" + c.id];
    if (!n) return;
    eq(n.textContent, T.chartNoteFor(c, T.panelRelative(c, state), state),
       "panel " + c.id + " wrote the note its own notation calls for");
    if (n.textContent) notes++;
  });
  eq(notes > 0, true, "at least one panel wrote a non-empty note, or the assertion is vacuous");

  // Flipping to absolutes must clear every panel note: the toolbar says it once for the
  // whole page, so no panel repeats it
  page.store().setAbsolute(true);
  page.Alpine.run();
  let leftover = [];
  charts.forEach(function (c) {
    const n = page.byId["chart-note-" + c.id];
    if (c.embedded && n && n.textContent) leftover.push(c.id);
  });
  eq(leftover, [], "the absolute view leaves no panel claiming a notation caveat");
};
`)
}

// ungroupedModel is a run whose every column belongs to no group, so no group has a
// summary column and no baseline anchors anything. Every shipped provider is in a group, so
// the only shape that reaches this is an archived run of providers the catalog does not know
func ungroupedModel() Model {
	const mb = "mb_per_sec"
	sum := func(med float64) map[string]stat.Summary {
		return map[string]stat.Summary{mb: {N: 5, Median: med, CILo: med * 0.98, CIHi: med * 1.02,
			CIKind: stat.CIKindOrderStat}}
	}
	return Project([]CellSummary{
		mkSummary(ungroupedLib, "echo", "ok", sum(2000)),
		mkSummary(ungroupedLib+"-2", "echo", "ok", sum(1600)),
		mkSummary(ungroupedLib+"-3", "echo", "ok", sum(1400)),
	}, Env{}, false, "", Options{})
}

// TestUngroupedRunStatesNoResultsOnEitherSurface pins what a run with no grouped library
// says where the Results section would be. Every cell of that section names a group's
// baseline, so with no group there is nothing to state and the alternative is a heading and a
// caption about cells, gaps, ties and rivals over a table of two columns. Both surfaces have
// to drop the section and carry the same one sentence in its place, or one artifact of a run
// says something the other does not.
func TestUngroupedRunStatesNoResultsOnEitherSurface(t *testing.T) {
	m := ungroupedModel()
	if len(m.Groups) != 0 || len(m.Glance) == 0 {
		t.Fatalf("fixture invariant broken: want rows the section would have covered and no group, got %d groups / %d rows",
			len(m.Groups), len(m.Glance))
	}
	if m.GlanceCaption != "" {
		t.Errorf("GlanceCaption = %q, want nothing to caption a table that is not rendered", m.GlanceCaption)
	}
	if m.GlanceNote == "" {
		t.Fatal("GlanceNote is empty: a reader is left with no Results section and no reason for its absence")
	}
	md := string(RenderMarkdown(m))
	if strings.Contains(md, "## Results") {
		t.Errorf("report.md carries a Results heading for a run with no group:\n%s", md)
	}
	// Results-caption fragments must also be absent
	for _, forbidden := range []string{"The metric each row states", "picked by the ranking that decides that bold",
		"`-` when it did not run that row"} {
		if strings.Contains(md, forbidden) {
			t.Errorf("report.md still carries the Results caption fragment %q with no Results table", forbidden)
		}
	}
	if !strings.Contains(md, "_"+m.GlanceNote+"_") {
		t.Errorf("report.md must carry the note in place of the section, got:\n%s", md)
	}
	// Every table really is absolute in both notations, which is what the note claims
	for _, wv := range m.Workloads {
		for _, tbl := range wv.Tables {
			for _, tr := range tbl.Rows {
				for lib, c := range tr.Cells {
					if len(c.Rel) != 0 {
						t.Errorf("%s/%s %s carries multiples (%v) in a run the note calls absolute",
							wv.Key, tbl.Metric.Metric, lib, c.Rel)
					}
				}
			}
		}
	}

	runClientAsserts(t, m, `
module.exports = function (T, MODEL, eq, cellsOf, page) {
  eq(page.q("details.sec").filter(d => d.children[0].textContent === "Results").length, 0,
     "no Results section is rendered for a run with no grouped library");
  eq(!!page.byId["glance-container"], false, "no Results table container is built either");
  eq(page.q("p.note").map(p => p.textContent).indexOf(MODEL.glance_note) >= 0, true,
     "the note stands where the section would be, the same sentence report.md carries");

  // No panel claims the rest of the page is in multiples: nothing on this page is
  const charts = T.charts();
  eq(charts.length > 0, true, "the fixture has panels, or the note assertion below is vacuous");
  const state = { absolute: false, baselines: MODEL.baselines, hidden: new Set() };
  eq(charts.filter(c => T.panelRelative(c, state)).length, 0, "no panel can be normalised here");
  eq(charts.map(c => T.chartNoteFor(c, false, state)).filter(n => n), [],
     "a page with nothing in multiples prints no panel caveat about multiples");
};
`)
}

// TestRelativeTooltipStatesTheTableCellsOwnMultiple pins the hovered figure to the table cell
// across the Go/JS boundary. A bar is one cell, so the tooltip carries that cell's precomputed
// multiple: Go encodes the text field, the client pushes the model's string into it, and a
// change to either half alone fails here. A d3 format in its place states a fourth
// significant digit the table's own rule forbids - x0.60 hovers as 0.5958, x3.21e+05 as
// 320,700 - and no d3 format can express that rule, so the text field is the only fix.
func TestRelativeTooltipStatesTheTableCellsOwnMultiple(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)

	// Go half: the relative bar tooltip hovers the text field, the absolute one a number
	wv := m.Workloads[0]
	rel, ok := chartFor(wv, wv.Tables[0], groupGPC, libGroupsOf(m), nil, true)
	if !ok {
		t.Fatal("no relative panel for the goroutine-per-conn group of the headline table")
	}
	tip := rel.Layer[0].Encoding.Tooltip
	if last := tip[len(tip)-1]; last.Field != relTextField || last.Format != "" {
		t.Errorf("relative bar tooltip = %+v, want the cell's own %q with no format", last, relTextField)
	}
	abs, _ := chartFor(wv, wv.Tables[0], groupGPC, libGroupsOf(m), nil, false)
	atip := abs.Layer[0].Encoding.Tooltip
	if last := atip[len(atip)-1]; last.Field == relTextField {
		t.Errorf("absolute bar tooltip = %+v, want the plotted number, not a multiple", last)
	}
	// A summary point is a client-collapsed median with no cell to echo, so it keeps a format -
	// at no more significant digits than a stated multiple carries
	srel, _, ok := summaryChartFor(wv, groupGPC, libGroupsOf(m), nil, true)
	if !ok {
		t.Fatal("no relative summary panel")
	}
	value := vlTooltipField{}
	for _, tf := range srel.Layer[0].Encoding.Tooltip {
		if tf.Type == "quantitative" {
			value = tf
		}
	}
	if value.Format != relativeSummaryFormat {
		t.Errorf("relative summary tooltip value = %+v, want the %q format", value, relativeSummaryFormat)
	}
	// ... and that format has to claim no more than relFormat does outside its two-decimal
	// window, the notation's own coarsest reading. Comparing it against its own constant says
	// nothing: the digit budget is the claim, and it is read off relFormat rather than restated
	// here, so lifting one without the other fails.
	digits := regexp.MustCompile(`^,\.(\d+)~r$`).FindStringSubmatch(relativeSummaryFormat)
	if digits == nil {
		t.Fatalf("relativeSummaryFormat = %q, want a d3 significant-digit format (\",.N~r\"): a point "+
			"that is a median of multiples may not be stated to a fixed number of decimals",
			relativeSummaryFormat)
	}
	n, err := strconv.Atoi(digits[1])
	if err != nil {
		t.Fatal(err)
	}
	// relFormat's own ceiling: what a multiple outside the x0.10..x100 window is printed to
	ceiling := significantDigits(relFormat(320700))
	if ceiling < 2 {
		t.Fatalf("fixture invariant broken: relFormat states %d significant digits outside its window, "+
			"so this comparison has no budget to check", ceiling)
	}
	if n > ceiling {
		t.Errorf("the relative summary tooltip states %d significant digits where relFormat states %d "+
			"outside its two-decimal window (%q), so a hovered point reads sharper than the coarsest "+
			"multiple the notation prints", n, ceiling, relFormat(320700))
	}

	// The strings themselves: what the table prints for every cell of that panel, sorted so
	// the comparison is about the strings and not about either side's iteration order
	var wants [][]string
	for _, tr := range wv.Tables[0].Rows {
		for _, lib := range wv.Columns {
			c, present := tr.Cells[lib]
			if !present || c.Rel[m.Baselines[groupGPC]] == "" {
				continue
			}
			wants = append(wants, []string{tr.Label + "|" + libLabel(lib), c.Rel[m.Baselines[groupGPC]]})
		}
	}
	if len(wants) < 3 {
		t.Fatalf("fixture invariant broken: %d multiples in the panel, want a panel with several", len(wants))
	}
	sort.Slice(wants, func(i, j int) bool { return wants[i][0] < wants[j][0] })
	blob, err := json.Marshal(wants)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0];
  const rows = T.chartRowsFor(wv, wv.tables[0].metric.metric, new Set(), "goroutine per conn", true,
                              MODEL.baselines["goroutine per conn"]);
  const got = rows.map(function (r) { return [r.grp + "|" + r.lib, r.relText]; });
  got.sort(function (a, b) { return a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0; });
  eq(got, want, "every relative bar hovers the multiple its own table cell prints");
  // The absolute notation pushes no multiple: there is no cell text to echo there
  const abs = T.chartRowsFor(wv, wv.tables[0].metric.metric, new Set(), "goroutine per conn", false, "");
  eq(abs.filter(r => r.relText).length, 0, "an absolute bar carries no multiple to hover");
};
`)
}

// libGroupsOf is the key -> group map RenderHTML builds for the chart panels
func libGroupsOf(m Model) map[string]string {
	out := make(map[string]string, len(m.Libraries))
	for _, ld := range m.Libraries {
		out[ld.Key] = ld.Group
	}
	return out
}

// TestClientTableReadsEachColumnAgainstItsOwnGroupsBaseline verifies that each
// rendered column uses its own group's baseline in a two-group table
func TestClientTableReadsEachColumnAgainstItsOwnGroupsBaseline(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)
	wv := m.Workloads[0]
	tbl := wv.Tables[0]
	view := mdView{baselines: m.Baselines}

	// The fixture must be one where reading a column against the other group's baseline shows
	// up: both baselines anchor this table, on different figures
	epoll, gpc := m.Baselines[groupEpoll], m.Baselines[groupGPC]
	if !tbl.Anchors[epoll].Anchored || !tbl.Anchors[gpc].Anchored {
		t.Fatalf("fixture invariant broken: want both baselines anchoring the table, got %+v", tbl.Anchors)
	}
	crossed := 0
	var want [][]string
	for _, tr := range tbl.Rows {
		row := make([]string, 0, len(wv.Columns))
		for _, lib := range wv.Columns {
			row = append(row, plainCellText(tr.Cells[lib], view.baseOf(lib), false))
			// how many cells the mutation would visibly change
			if grp, ok := groupOf(lib); ok && grp.label == groupGPC {
				own := plainCellText(tr.Cells[lib], gpc, false)
				if plainCellText(tr.Cells[lib], epoll, false) != own {
					crossed++
				}
			}
		}
		want = append(want, row)
	}
	if crossed == 0 {
		t.Fatal("fixture invariant broken: no goroutine-per-conn cell reads differently against the " +
			"event-loop baseline, so a cross-group normalisation would be invisible here")
	}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq) {
  const wv = MODEL.workloads[0], tbl = wv.tables[0];
  const state = {
    hidden: new Set(), highlight: null, rowFilter: "", filteredCols: null, sort: {},
    baselines: MODEL.baselines, absolute: false,
    onSort: function () {}, onHighlight: function () {},
  };
  const container = document.createElement("div");
  T.renderTable(container, wv, tbl, state);
  const table = container.children[container.children.length - 1].children[0];
  const rows = table.children[table.children.length - 1].children
    .map(function (tr) { return tr.children.slice(1).map(function (td) { return td.textContent; }); });
  eq(rows, want, "every column is read against its own group's baseline, as report.md reads it");
};
`)
}

// TestClientValuesControlsDriveTheWholeDocument exercises notation and baseline
// selectors through their change events. Each group's selection updates all views
// without changing another group's baseline.
func TestClientValuesControlsDriveTheWholeDocument(t *testing.T) {
	m := Project(cmpProofSummaries(), Env{}, false, "", cmpProofOptions)
	wv := m.Workloads[0]
	tbl := wv.Tables[0]

	// What report.md renders for the same table under a given selection: the model's own
	// baselines, any one group re-anchored, or absolutes
	rowsFor := func(baselines map[string]string, absolute bool) [][]string {
		view := mdView{baselines: baselines, absolute: absolute}
		var out [][]string
		for _, tr := range tbl.Rows {
			row := make([]string, 0, len(wv.Columns))
			for _, lib := range wv.Columns {
				row = append(row, plainCellText(tr.Cells[lib], view.baseOf(lib), absolute))
			}
			out = append(out, row)
		}
		return out
	}
	// The Results row is re-read by the same selector, so it is compared under every selection
	glance := func(baselines map[string]string) [][]string {
		var out [][]string
		for _, gr := range m.Glance {
			row := []string{gr.Title, gr.Params}
			for _, g := range m.Groups {
				row = append(row, mdGlanceCell(gr.Cells[g.Label].Cell(baselines[g.Label])))
			}
			out = append(out, row)
		}
		return out
	}
	// ... and the option list of each selector: its own group's present members, in model
	// order. A list that offered a library from another group would let a reader pick a
	// baseline no cell in the group has a ratio against.
	opts := map[string][]string{}
	for _, g := range m.Groups {
		var present []string
		for _, ld := range m.Libraries {
			if ld.Group == g.Label {
				present = append(present, ld.Key)
			}
		}
		opts[g.Label] = present
	}

	want := map[string]any{
		"rows":     rowsFor(m.Baselines, false),
		"absolute": rowsFor(m.Baselines, true),
		"glance":   glance(m.Baselines),
		"options":  opts,
	}

	// One case per group: that group re-anchored on another of its present members, every
	// other group left on the model's baseline
	type switchCase struct {
		Group  string     `json:"group"`
		Alt    string     `json:"alt"`
		Rows   [][]string `json:"rows"`
		Glance [][]string `json:"glance"`
		Panel  bool       `json:"panel"` // this group has a summary panel in this workload
	}
	sameAs := func(a, b [][]string) bool { return fmt.Sprint(a) == fmt.Sprint(b) }
	var cases []switchCase
	for _, g := range m.Groups {
		alt := ""
		for _, lib := range opts[g.Label] {
			if lib != m.Baselines[g.Label] {
				alt = lib
				break
			}
		}
		if alt == "" {
			t.Fatalf("fixture invariant broken: the %s group has no second selectable baseline (%v), so "+
				"its selector cannot be moved", g.Label, opts[g.Label])
		}
		switched := map[string]string{}
		for grp, base := range m.Baselines {
			switched[grp] = base
		}
		switched[g.Label] = alt
		// A summary panel needs an axis to sweep, which not every group of this fixture has.
		// The table and the Results row are asserted for every group either way; the panel
		// assertion runs where there is a panel, and the count below keeps it from
		// evaporating for all of them at once.
		_, _, hasPanel := summaryChartFor(wv, g.Label, libGroupsOf(m), nil, true)
		c := switchCase{Group: g.Label, Alt: alt, Rows: rowsFor(switched, false),
			Glance: glance(switched), Panel: hasPanel}
		// Each assertion below has to be able to fail: re-anchoring this group has to move
		// this table and this Results row, or a selector wired to nothing passes on it
		if sameAs(c.Rows, want["rows"].([][]string)) {
			t.Fatalf("fixture invariant broken: re-anchoring %s on %s changes no cell of the headline "+
				"table, so a dead selector would be invisible there", g.Label, alt)
		}
		if sameAs(c.Glance, want["glance"].([][]string)) {
			t.Fatalf("fixture invariant broken: re-anchoring %s on %s reads the same Results row, so a "+
				"selector that did not reach it would be invisible", g.Label, alt)
		}
		cases = append(cases, c)
	}
	if len(cases) != len(comparisonGroups) {
		t.Fatalf("fixture invariant broken: %d group(s) driven, want every group the catalog holds (%d)",
			len(cases), len(comparisonGroups))
	}
	panels := 0
	for _, c := range cases {
		if c.Panel {
			panels++
		}
	}
	if panels == 0 {
		t.Fatal("fixture invariant broken: no group has a summary panel, so nothing checks that a " +
			"chart follows the selector")
	}
	want["cases"] = cases

	// The notations must disagree about this table too, or a switch that never left relative
	// would be invisible
	if sameAs(want["rows"].([][]string), want["absolute"].([][]string)) {
		t.Fatal("fixture invariant broken: the two notations render this table alike, so a values " +
			"switch that never left relative would be invisible")
	}
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf, page) {
  const wv = MODEL.workloads[0], tbl = wv.tables[0];
  const slug = function (s) { return s.toLowerCase().replace(/[^a-z0-9]+/g, "-"); };
  // What the document shows now: the rendered body of the headline table, and the Results row
  const shown = function () {
    const c = page.q('[data-table="' + wv.key + '::' + tbl.metric.metric + '"]')[0];
    return cellsOf(c.querySelectorAll("div.tbl-wrap")[0]).map(function (r) { return r.slice(1); });
  };
  const results = function () { return cellsOf(page.byId["glance-container"].children[0]); };
  // Every control is driven the way a reader drives it: set the value, fire change. The
  // store is read back, never written.
  const fire = function (id, value) { const s = page.byId[id]; s.value = value; s.dispatch("change"); page.Alpine.run(); };
  // The libraries a summary panel draws at 1.00: its active baseline, and nothing else
  const anchorLines = function (chart) {
    const es = page.embeds.filter(function (e) { return e.div.attrs.id === "chart-" + chart.id; });
    return es[es.length - 1].view.rows.filter(function (r) { return r.value === 1; })
      .map(function (r) { return r.lib; }).filter(function (v, i, a) { return a.indexOf(v) === i; });
  };

  MODEL.groups.forEach(function (g) {
    const sel = page.byId["baseline-" + slug(g.label)];
    eq(!!sel, true, "the " + g.label + " group has a baseline selector");
    eq(sel.children.map(function (o) { return o.attrs.value; }), want.options[g.label],
       "the " + g.label + " selector offers its own group's present members and no others");
  });

  eq(shown(), want.rows, "the table opens on the model's baselines");
  eq(results(), want.glance, "and so does the Results row");

  // Re-anchor each group in turn. Its columns follow, every other group's do not, and the
  // Results row and the charts follow the same selection.
  want.cases.forEach(function (c) {
    const panel = T.charts().filter(function (ch) {
      return ch.summary && ch.cgroup === c.group && ch.workload === wv.key;
    })[0];
    eq(!!panel, c.panel, "the " + c.group + " group has the summary panel report.html builds for it");
    if (panel) {
      eq(anchorLines(panel), [MODEL.baselines[c.group]], "the " + c.group + " panel's 1.00 line is its active baseline's");
    }

    fire("baseline-" + slug(c.group), c.alt);
    eq(page.store().baselines[c.group], c.alt, "the " + c.group + " selector re-anchors its own group");
    MODEL.groups.forEach(function (g) {
      if (g.label === c.group) return;
      eq(page.store().baselines[g.label], MODEL.baselines[g.label],
         "and leaves the " + g.label + " baseline alone: one document, one baseline per group");
    });
    eq(shown(), c.rows, "every column is re-read against the new baseline of its own group (" + c.group + ")");
    eq(results(), c.glance, "the Results row is re-read by the same selection (" + c.group + ")");
    if (panel) {
      eq(anchorLines(panel), [c.alt], "the " + c.group + " panel's 1.00 line moves to the new baseline");
    }

    fire("baseline-" + slug(c.group), MODEL.baselines[c.group]);
    eq(shown(), want.rows, "and back: " + c.group + " returns to the model's baseline");
    eq(results(), want.glance, "with the Results row back with it");
  });

  // ... and the values switch really switches: both directions, through its own event
  fire("values-mode", "absolute");
  eq(page.store().absolute, true, "the values switch reaches the absolute notation");
  eq(shown(), want.absolute, "and the whole table is re-read in it");
  fire("values-mode", "relative");
  eq(page.store().absolute, false, "the values switch comes back");
  eq(shown(), want.rows, "and the table is back in multiples of the model's baselines");
};
`)
}

// TestClientValuesSwitchPromiseFollowsTheBaseline pins the page-level half of the notation
// claim. Which columns the relative notation can divide is a property of the active
// baselines, so a reader is one selector change away from a page where it divides nothing -
// and a switch still offering "each value as a multiple of its group's baseline" there
// promises a report the document is not. The tooltip, the table and its caption are all
// re-read from the same fold, so they cannot disagree about it.
func TestClientValuesSwitchPromiseFollowsTheBaseline(t *testing.T) {
	const mb = "mb_per_sec"
	cols := []string{"maws-conn", "gorilla"}
	rows := []rowEntry{
		{cell: result.Cell{Conns: 1000}, byLib: map[string]CellSummary{
			"maws-conn": okCellCI(mb, 1000, 980, 1020, false),
			// A one-sided bound: it can be divided, but nothing can be divided by it
			"gorilla": cbCellCI(mb, 800, 780, 820, false),
		}},
		{cell: result.Cell{Conns: 5000}, byLib: map[string]CellSummary{
			"maws-conn": okCellCI(mb, 1500, 1480, 1520, false),
			"gorilla":    cbCellCI(mb, 900, 880, 920, false),
		}},
	}
	tbl := projectTable(MetricDef{Metric: mb, Label: "throughput"}, cols, rows, map[string]bool{"conns": true})
	if !tbl.Anchors["maws-conn"].Anchored {
		t.Fatalf("fixture invariant broken: the opening baseline must divide something, got %+v", tbl.Anchors)
	}
	if a := tbl.Anchors["gorilla"]; a.Anchored || a.SoleBase {
		t.Fatalf("fixture invariant broken: the other selectable baseline must divide nothing, got %+v", a)
	}
	m := Model{
		Kind: ModelKind, Version: ModelVersion,
		Baselines: map[string]string{groupGPC: "maws-conn"},
		Legend:    []LegendEntry{},
		Groups:    []GroupDef{{Label: groupGPC, Members: cols}},
		Libraries: []LibraryDef{
			{Key: "maws-conn", Label: "maws-conn", Group: groupGPC, Color: "#f00"},
			{Key: "gorilla", Label: "gorilla", Group: groupGPC, Color: "#00f"},
		},
		Glance: []GlanceRow{},
		Workloads: []WorkloadView{{
			Key: "echo", Title: "Echo", Headline: tbl.Metric, Columns: cols, Tables: []MetricTable{tbl},
		}},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}

	// The caption report.md prints for each of the two selectable baselines, in the default
	// notation: one names the multiples, the other says the columns are absolutes and why
	caption := func(base string) string {
		var b strings.Builder
		b.WriteString(mdValuesCaption(cols, tbl, mdView{baselines: map[string]string{groupGPC: base}}))
		return normaliseCaption(b.String())
	}
	blob, err := json.Marshal(map[string]string{"maws-conn": caption("maws-conn"), "gorilla": caption("gorilla")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(caption("maws-conn"), "Multiples of each group's baseline") ||
		strings.Contains(caption("gorilla"), "Multiples of each group's baseline") {
		t.Fatalf("fixture invariant broken: the two baselines must put the table in two notations, got %q and %q",
			caption("maws-conn"), caption("gorilla"))
	}

	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf, page) {
  const wv = MODEL.workloads[0], tbl = wv.tables[0];
  const chip = page.byId["values-mode-chip"];
  const caption = function () {
    const c = page.q('[data-table="' + wv.key + '::' + tbl.metric.metric + '"]')[0];
    const notes = c.querySelectorAll("p.note.small");
    return notes.length ? notes[0].textContent : "";
  };
  eq(chip.getAttribute("title"),
     "relative shows each value as a multiple of its group's baseline; absolute shows the raw figures",
     "the switch offers multiples while the page has some");
  eq(caption(), want["maws-conn"], "and the table says the same thing report.md says");

  // Re-anchor on the member nothing can be divided by, through the selector itself
  const sel = page.byId["baseline-goroutine-per-conn"];
  sel.value = "gorilla"; sel.dispatch("change"); page.Alpine.run();
  eq(chip.getAttribute("title"),
     "both positions show the same raw figures: the baselines selected here divide nothing in this report",
     "the switch stops offering a multiple once no baseline anchors one");
  eq(caption(), want["gorilla"], "and the caption says what report.md says about that page");
  eq(caption().indexOf("multiples") >= 0, false, "which is not a claim that anything is a multiple");
};
`)
}

// significantDigits counts the significant digits a printed decimal states, over either of
// the two forms relFormat produces ("0.60", "3.21e+05"): the mantissa without its sign,
// point, exponent or leading zeros. A trailing zero counts - "x2.40" claims three digits -
// so this is the claim a format is compared against, not the shortest way to write the value.
func significantDigits(s string) int {
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimLeft(strings.TrimPrefix(strings.TrimPrefix(s, "-"), "+"), "0.")
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}
