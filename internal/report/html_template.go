package report

// reportTemplate is the self-contained offline report.html shell: the four vendored
// runtimes in dependency order (vega -> vega-lite -> vega-embed -> alpine), the client
// (report.js/report.css), the Model as a JSON <script> block, and one Go-built Vega-Lite
// spec per chart-eligible workload paired with a stable chart <div>.
//
// The chart <div>s are emitted outside any Alpine reactive subtree: report.js reparents each
// into its workload section and Vega owns it, so Alpine never re-creates it. Runtimes, client
// JS, and both kinds of embedded JSON are injected as template.JS (report.css as template.CSS)
// so html/template does not corrupt them; the model JSON is separately script-closing-safe.
const reportTemplate = `<!doctype html>
<html lang="en" data-theme="auto">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>maws-bench report</title>
<style>{{ .ClientCSS }}</style>
</head>
<body>
<div id="toolbar" class="toolbar"></div>

<h1>maws-bench report</h1>
<p class="note small">Self-contained offline report. Every table is rendered in your
browser from the embedded model; click a column header to sort, filter rows, toggle
libraries, switch theme, or export CSV. Chart images export via each chart's action
menu.</p>

<!-- The presentation-neutral model, embedded verbatim. The client reads it via
     JSON.parse (json.Marshal escaped </>& and U+2028/9 so a cell text cannot break
     out). Treated as read-only/frozen by the client. -->
<script type="application/json" id="report-model">{{ .ModelJSON }}</script>

{{range .Specs}}
<!-- One Go-built Vega-Lite spec per (workload, metric table, group)
     panel. The spec ships an empty "points" dataset to keep report.html small;
     the client pushes rows built only from cells that carried a Plot. data-metric
     is the table's MetricDef.Metric; data-cgroup is the model group value ("" =
     the ungrouped trailer); the client filters live rows by both. The chart div is
     a stable node Vega owns; report.js reparents it into its metric node but never
     lets Alpine re-create it. -->
<script type="application/json" class="chart-spec" data-workload="{{ .Key }}" data-metric="{{ .Metric }}" data-cgroup="{{ .Group }}" data-summary="{{ if .Summary }}1{{ end }}" data-sweep="{{ .Sweep }}" data-chart="{{ .DomID }}">{{ .SpecJSON }}</script>
<!-- The same panel in the baseline-multiple notation, picked when the values mode
     is relative. Both notations are Go-built so no axis title, unit or number
     format is ever decided in the browser. -->
<script type="application/json" class="chart-spec-rel" data-chart="{{ .DomID }}">{{ .SpecRelJSON }}</script>
<div class="chart" id="chart-{{ .DomID }}"></div>
{{end}}

<!-- report-main is the render target: report.js builds env/legend/glance, the per-
     workload sections (with their charts), and the footnotes into it. It is not an
     Alpine x-data subtree - report.js manages this DOM imperatively and drives
     reactivity through Alpine.store + Alpine.effect (no x-for/x-if over the charts). -->
<main id="report-main"></main>

<!-- Full runtime license notices travel with the standalone report as a JS comment. -->
<script>{{ .LicenseNotice }}</script>

<!-- Vendored runtimes, inlined in dependency order: vega -> vega-lite ->
     vega-embed, then alpine (which auto-starts). No external fetch, ever. -->
{{range .Runtimes}}<script>{{ . }}</script>
{{end}}
<!-- The client follows Alpine and boots when its store API is available. -->
<script>{{ .ClientJS }}</script>
</body>
</html>
`
