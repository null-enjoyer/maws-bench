/* report.js - browser client for the self-contained bench report
 *
 * The parsed model is deep-frozen. Tables echo its text without formatting or ranking.
 * Calculated measurements are limited to baseline scaling, summary medians, paired-row gaps
 * and bound-row counts. pctText mirrors report.go for tooltip gap formatting.
 * Hidden libraries dim table columns, leave CSV and charts, except active relative
 * baselines stay plotted. Hovered bar multiples use the model's precomputed text.
 * Mutable UI state lives in the Alpine store, which updates retained Vega views.
 */
(function () {
  "use strict";

  // ---- the frozen, read-only model ----
  var MODEL = JSON.parse(document.getElementById("report-model").textContent);
  deepFreeze(MODEL);
  window.__reportModel = MODEL;

  function deepFreeze(o) {
    if (o && typeof o === "object" && !Object.isFrozen(o)) {
      Object.freeze(o);
      Object.keys(o).forEach(function (k) { deepFreeze(o[k]); });
    }
    return o;
  }

  // ---- small DOM helpers (model text goes via textContent, never innerHTML) ----
  function el(tag, attrs, kids) {
    var n = document.createElement(tag);
    if (attrs) Object.keys(attrs).forEach(function (k) {
      if (k === "class") n.className = attrs[k];
      else if (k === "text") n.textContent = attrs[k];
      else if (k === "html") n.innerHTML = attrs[k]; // static chrome only, never model text
      else if (attrs[k] != null) n.setAttribute(k, attrs[k]);
    });
    (kids || []).forEach(function (c) { if (c != null) n.appendChild(c); });
    return n;
  }

  // mdInlineNodes renders the reading legend's tiny Markdown (`code`, **bold**, escaped
  // "\|") as DOM nodes, never innerHTML. An unterminated marker stays literal text.
  function mdInlineNodes(s) {
    var nodes = [], buf = "", i = 0;
    function flush() { if (buf) { nodes.push(document.createTextNode(buf)); buf = ""; } }
    while (i < s.length) {
      if (s[i] === "`") {
        var e = s.indexOf("`", i + 1);
        if (e > i) { flush(); nodes.push(el("code", { text: s.slice(i + 1, e).replace(/\\\|/g, "|") })); i = e + 1; continue; }
      } else if (s[i] === "*" && s[i + 1] === "*") {
        var e2 = s.indexOf("**", i + 2);
        if (e2 > i) { flush(); nodes.push(el("strong", { text: s.slice(i + 2, e2) })); i = e2 + 2; continue; }
      } else if (s[i] === "\\" && s[i + 1] === "|") {
        buf += "|"; i += 2; continue;
      }
      buf += s[i]; i++;
    }
    flush();
    return nodes;
  }
  function txt(s) { return document.createTextNode(s == null ? "" : String(s)); }

  var LIB_BY_KEY = {};
  MODEL.libraries.forEach(function (l) { LIB_BY_KEY[l.key] = l; });
  var WV_BY_KEY = {};
  MODEL.workloads.forEach(function (w) { WV_BY_KEY[w.key] = w; });
  function libLabel(key) { return (LIB_BY_KEY[key] && LIB_BY_KEY[key].label) || key; }
  function libColor(key) { return (LIB_BY_KEY[key] && LIB_BY_KEY[key].color) || ""; }

  // A retained Vega view per chart div, embedded lazily on the metric node's first open
  // (a "container"-width spec measures 0 inside a closed <details>). Each spec script
  // carries data-workload/metric/cgroup/summary/sweep/chart, and a sibling
  // script.chart-spec-rel carries the same panel in the baseline-multiple notation.
  var views = {};      // chart domId -> vega view
  var CHARTS = [];     // [{id, workload, metric, cgroup, spec, specRel, embedded}] in document order
  var REL_SPECS = {};  // chart domId -> the Go-built relative spec
  document.querySelectorAll("script.chart-spec-rel").forEach(function (s) {
    REL_SPECS[s.getAttribute("data-chart")] = JSON.parse(s.textContent);
  });
  document.querySelectorAll("script.chart-spec").forEach(function (s) {
    var id = s.getAttribute("data-chart");
    CHARTS.push({
      id: id,
      workload: s.getAttribute("data-workload"),
      metric: s.getAttribute("data-metric") || "",
      cgroup: s.getAttribute("data-cgroup") || "",
      summary: s.getAttribute("data-summary") === "1",
      sweep: s.getAttribute("data-sweep") || "",
      spec: JSON.parse(s.textContent),
      specRel: REL_SPECS[id] || null,
      embedded: false,
      relative: false   // the notation the retained view was embedded in
    });
  });
  function libGroup(key) { return (LIB_BY_KEY[key] && LIB_BY_KEY[key].group) || ""; }

  // groupBaseOptions lists a group's present libraries: the baseline selector's options
  // (MODEL.groups carries every member, present or not)
  function groupBaseOptions(groupLabel) {
    var out = [];
    MODEL.libraries.forEach(function (l) { if (l.group === groupLabel) out.push(l.key); });
    return out;
  }

  function cssVar(name) {
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  }

  // Recolour only the chart chrome (axes/legend/title/header) for the theme; the bar
  // colours stay the Go-baked model palette
  function themedSpec(baseSpec) {
    var spec = JSON.parse(JSON.stringify(baseSpec)); // clone: never mutate the frozen source
    spec.config = spec.config || {};
    spec.config.axis = { labelColor: cssVar("--muted"), titleColor: cssVar("--fg"), gridColor: cssVar("--line"), domainColor: cssVar("--line"), tickColor: cssVar("--line") };
    spec.config.legend = { labelColor: cssVar("--fg"), titleColor: cssVar("--muted") };
    spec.config.title = { color: cssVar("--fg") };
    // facet size labels default to black - follow --fg so they show on the dark theme
    spec.config.header = { labelColor: cssVar("--fg"), titleColor: cssVar("--muted") };
    spec.config.view = spec.config.view || { stroke: null };
    return spec;
  }

  // tableByMetric finds a workload's metric table by MetricDef.Metric, or null
  function tableByMetric(wv, metric) {
    var found = null;
    (wv.tables || []).forEach(function (t) {
      if (t.metric.metric === metric) found = t;
    });
    return found;
  }

  // anchors reports whether a cell can be a denominator, by reading the answer the
  // projection already wrote: a cell that anchors a ratio carries one against itself
  // ("x1.00"). Re-deriving the rules here instead (refuse a bound, a bimodal median, a
  // below-floor or print-as-zero value) is what lets the chart divide by a value
  // report.md refuses to divide by.
  function anchors(cell, base) {
    return !!(cell && cell.rel && cell.rel[base] != null);
  }

  // hasFlag reports whether a cell carries one of the projection's typed honesty markers
  // (Cell.Flags). The flag is the projection's own decision, read rather than re-derived
  // from the printed suffix.
  function hasFlag(c, name) {
    return !!(c && c.flags && c.flags.indexOf(name) >= 0);
  }

  // baseValueFor returns the baseline's plotted value in one table row - the divisor a
  // relative bar and its whiskers are scaled by. It ignores the hidden set, so showing
  // or hiding a library never moves the reference point. 0 means no divisor here, and the
  // row is dropped from a relative panel rather than mixed into it in the other notation.
  function baseValueFor(row, base) {
    var b = base && row.cells[base];
    if (!anchors(b, base) || !b.plot || !(b.plot.v > 0)) return 0;
    return b.plot.v;
  }

  // chartRowsFor projects one metric table into chart rows for one group: only cells with
  // a Plot become rows, hidden libraries are dropped. The Go spec ships an empty dataset.
  // In the relative notation each value and CI endpoint is divided by the row's baseline
  // value - plain arithmetic over model numbers; Vega draws the axis labels.
  //
  // relText is the cell's own precomputed multiple, carried so the hovered figure is the
  // string the table prints rather than a d3 format over the divided number: the two cannot
  // then round differently. It is the model's text, not built here.
  function chartRowsFor(wv, metric, hidden, cgroup, relative, base) {
    var table = wv && tableByMetric(wv, metric);
    if (!table) return [];
    var rows = [];
    (table.rows || []).forEach(function (tr) {
      var div = relative ? baseValueFor(tr, base) : 1;
      if (!(div > 0)) return;
      wv.columns.forEach(function (libKey) {
        if (libGroup(libKey) !== cgroup) return; // this panel charts one group only
        var c = tr.cells[libKey];
        if (!c || !c.plot || (hidden.has(libKey) && !(relative && libKey === base))) return;
        rows.push({ grp: tr.label, lib: libLabel(c.lib), value: c.plot.v / div, ciLo: c.plot.lo / div, ciHi: c.plot.hi / div, bound: c.plot.bnd || "", sizeLabel: tr.size_label || "", conns: tr.conns || 0, relText: (relative && c.rel && c.rel[base]) || "" });
      });
    });
    return rows;
  }

  function median(a) {
    var s = a.slice().sort(function (x, y) { return x - y; });
    var n = s.length, m = truncInt(n / 2);
    return n % 2 ? s[m] : (s[m - 1] + s[m]) / 2;
  }

  // truncInt converts array indices and facet counts, never displayed figures
  function truncInt(v) {
    return v | 0;
  }

  // summaryRowsFor collapses the non-sweep axis to a median per library and group.
  // Relative points divide each row by its baseline before collapsing and omit rows
  // it cannot anchor. Sibling gaps use medianRatio's independent paired-row set.
  // Hidden libraries are omitted except the active relative baseline at 1.00.
  function summaryRowsFor(wv, sweep, hidden, cgroup, relative, base) {
    if (wv && wv.mixed_idle_tcp_keepalive) return [];
    var table = wv && wv.tables && wv.tables[0];
    if (!table) return [];
    var lowerBetter = !!(table.metric && table.metric.lower_better);
    // libKey -> sweepKey -> [{v: value in the panel's notation, bnd: the cell's bound tag}]:
    // what a plotted point is the median of, so it drops the rows this notation drops
    var cells = {};
    // Raw operands for medianRatio, keyed by library, sweep value and table row.
    // Carries the projection's bound, ratio-eligibility, interval and noise fields.
    var gaps = {};
    (table.rows || []).forEach(function (tr, ri) {
      var div = relative ? baseValueFor(tr, base) : 1;
      var key = sweep === "conns" ? (tr.conns || 0) : (tr.size_label || "");
      wv.columns.forEach(function (libKey) {
        if (libGroup(libKey) !== cgroup) return;
        var c = tr.cells[libKey];
        if (!c || !c.plot) return;
        var g = gaps[libKey] || (gaps[libKey] = {});
        (g[key] || (g[key] = {}))[ri] = {
          v: c.plot.v, bnd: c.plot.bnd || "", ratio: !c.plot.no_ratio,
          lo: c.plot.lo, hi: c.plot.hi, noisy: hasFlag(c, "noisy"),
        };
        if (!(div > 0)) return; // a row the baseline could not anchor plots no point here
        var b = cells[libKey] || (cells[libKey] = {});
        (b[key] || (b[key] = [])).push({ v: c.plot.v / div, bnd: c.plot.bnd || "" });
      });
    });
    var rows = [], keys = [];
    Object.keys(cells).forEach(function (libKey) {
      // the anchor's own line stays drawn in a relative panel: it is the 1.00 reference
      if (hidden.has(libKey) && !(relative && libKey === base)) return;
      var b = cells[libKey];
      Object.keys(b).forEach(function (key) {
        var row = collapsePoint(libLabel(libKey), b[key]);
        if (sweep === "conns") row.conns = +key; else row.sizeLabel = key;
        rows.push(row);
        keys.push(libKey);
      });
    });
    annotateSiblingDiffs(rows, keys, gaps, sweep, lowerBetter);
    return rows;
  }

  // collapsePoint is one plotted summary point: the median of the cells the panel collapses
  // at that x, plus what that median inherits from the load-limited rows among them. A
  // median is monotone in each input and every bound in one panel points the same way (a
  // metric is higher-is-better or lower-is-better, not both), so a median over a set holding
  // a floor is itself a floor - the true value is no worse than the point. The point
  // therefore carries the tag, which is what draws it as the bound it is rather than as a
  // measured value, and the count of the rows that made it one, which is the only place a
  // reader can see how much of a collapsed figure is a bound.
  function collapsePoint(label, cs) {
    var bnd = "", n = 0, vs = [];
    cs.forEach(function (c) {
      vs.push(c.v);
      if (c.bnd) { bnd = c.bnd; n++; }
    });
    return {
      lib: label,
      value: median(vs),
      bound: bnd,
      boundRows: n ? n + " of " + cs.length + " (" + bnd + ")" : "none",
    };
  }

  // pctText renders a gap as pctText in report.go does, down to the rounding: the same two
  // branches over the same doubles, so one gap reads one string whether it is stated in the
  // Results overview or in a chart tooltip. A gap that would round to a whole zero keeps a
  // decimal, because "+0%" has to mean a dead heat and nothing else.
  //
  // The two part company where the languages print a double differently: at a magnitude of
  // 1e21 and above JavaScript switches to exponent notation ("1e+21%") and Go's
  // FormatFloat(-1) does not. A gap here is a ratio of two plotted medians whose denominator
  // ratioBlocker has already vetted, so no measured run reaches that magnitude - the
  // equivalence holds over every gap this report can state, not over every double.
  function pctText(pct) {
    if (pct === 0) return "+0%";
    var sign = "+", mag = pct;
    if (pct < 0) { sign = "-"; mag = -pct; }
    if (mag <= 0.5) return sign + "0." + roundHalfUp(mag * 10) + "%";
    return sign + roundHalfUp(mag) + "%";
  }

  // roundHalfUp matches Go rounding: nonnegative magnitudes, halves away from zero
  function roundHalfUp(v) {
    return Math.floor(v + 0.5);
  }

  // medianRatio returns {r, tie, noisy} for the median paired-row ratio at key,
  // independent of notation and baseline. Only shared rows with positive, unbounded,
  // ratio-eligible values participate. Even counts use a geometric mean for reciprocity.
  // Tie follows the middle row's interval overlap, or either middle row at even counts.
  // Noise propagates from every participating row, since any can move the median.
  // With no eligible ratios, returns {why: "load-limited"} if a shared pair is
  // bounded, otherwise null.
  function medianRatio(gaps, ka, kb, key) {
    var A = gaps[ka] && gaps[ka][key], B = gaps[kb] && gaps[kb][key];
    if (!A || !B) return null;
    var es = [], bound = false, noisy = false;
    Object.keys(A).forEach(function (ri) {
      var a = A[ri], b = B[ri];
      if (!b) return;
      if (a.bnd || b.bnd) { bound = true; return; }
      if (!a.ratio || !b.ratio || !(a.v > 0) || !(b.v > 0)) return;
      if (a.noisy || b.noisy) noisy = true;
      es.push({ r: a.v / b.v, tie: a.lo <= b.hi && b.lo <= a.hi });
    });
    if (!es.length) return bound ? { why: "load-limited" } : null;
    es.sort(function (x, y) { return x.r - y.r; });
    var n = es.length, m = truncInt(n / 2);
    var r = n % 2 ? es[m].r : Math.sqrt(es[m - 1].r * es[m].r);
    var tie = n % 2 ? es[m].tie : (es[m - 1].tie || es[m].tie);
    return r > 0 ? { r: r, tie: tie, noisy: noisy } : null;
  }

  // annotateSiblingDiffs fills tooltip gaps from medianRatio for visible siblings.
  // Signs are goodness-oriented and magnitudes symmetric, as in marginPct.
  // Preserves tie, noise and load-limited verdicts.
  function annotateSiblingDiffs(rows, keys, gaps, sweep, lowerBetter) {
    var byX = {};
    rows.forEach(function (r, i) {
      var xk = sweep === "conns" ? r.conns : r.sizeLabel;
      (byX[xk] || (byX[xk] = [])).push({ row: r, key: keys[i] });
    });
    rows.forEach(function (r, i) {
      var xk = sweep === "conns" ? r.conns : r.sizeLabel;
      var parts = [];
      byX[xk].forEach(function (o) {
        if (o.row === r) return;
        var g = medianRatio(gaps, keys[i], o.key, xk);
        // No ratio exists off a figure this report will not divide, and none off rows the
        // two libraries do not share: say so rather than print a figure that would read as
        // a dead heat. A pair whose shared rows the load generator set says that instead,
        // in the word the Results overview uses where a bound stands in the way of a gap.
        if (g == null) { parts.push(o.row.lib + " n/a"); return; }
        if (g.why) { parts.push(o.row.lib + " " + g.why); return; }
        var lead = g.r;
        if (lowerBetter) lead = 1 / lead;
        var pct = lead >= 1 ? (lead - 1) * 100 : -(1 / lead - 1) * 100;
        // Overlapping intervals are a statistical tie, and the marker abuts the verdict,
        // both as the Results cell states them
        parts.push(o.row.lib + " " + (g.tie ? "~tie" : pctText(pct)) + (g.noisy ? "⚠" : ""));
      });
      r.cmp = parts.join(" · ");
    });
  }


  // rowsFor builds one panel's live dataset in the current notation
  function rowsFor(chart, wv, state) {
    return panelRelative(chart, state)
      ? (chart.summary
        ? summaryRowsFor(wv, chart.sweep, state.hidden, chart.cgroup, true, groupBase(chart.cgroup, state))
        : chartRowsFor(wv, chart.metric, state.hidden, chart.cgroup, true, groupBase(chart.cgroup, state)))
      : (chart.summary
        ? summaryRowsFor(wv, chart.sweep, state.hidden, chart.cgroup, false, "")
        : chartRowsFor(wv, chart.metric, state.hidden, chart.cgroup, false, ""));
  }

  // panelRelative reports whether a panel can be drawn as multiples at all: it needs a
  // baseline, and that baseline has to anchor something in this table. The ungrouped
  // trailer belongs to no group and has no baseline; a grouped panel whose baseline
  // anchored no row has nothing to divide by. Either way the panel stays absolute in
  // both modes, exactly as its table columns do, rather than rendering empty beside a
  // fully populated table.
  function panelRelative(chart, state) {
    var base = groupBase(chart.cgroup, state);
    return !state.absolute && base !== "" && panelAnchored(chart, base);
  }

  // panelAnchored reads the projection's own per-table answer (MetricTable.Anchors, the
  // same field the values caption folds) rather than re-deriving it: the panel and the
  // caption beneath it then cannot disagree about whether this table is in multiples
  function panelAnchored(chart, base) {
    var wv = WV_BY_KEY[chart.workload];
    if (!wv) return false;
    // A summary panel charts the headline table; a detail panel its own metric's
    var table = chart.summary ? (wv.tables || [])[0] : tableByMetric(wv, chart.metric);
    var a = table && table.anchors && table.anchors[base];
    return !!(a && (a.anchored || a.sole_base));
  }

  // groupBase resolves a group's active baseline ("" when it has none)
  function groupBase(groupLabel, state) { return (state.baselines && state.baselines[groupLabel]) || ""; }

  // chartSpecOf picks the Go-built spec for the current notation; a panel with no
  // relative spec keeps the absolute one
  function chartSpecOf(chart, relative) {
    return relative && chart.specRel ? chart.specRel : chart.spec;
  }

  // embedChart renders one chart panel into its stable div and retains the view. Re-run on
  // a theme flip (theme colours are baked into the rendered view) and on a values-mode
  // flip (the two notations are separate Go-built specs).
  function embedChart(chart, state) {
    var wv = WV_BY_KEY[chart.workload];
    var div = document.getElementById("chart-" + chart.id);
    if (!div || !wv || typeof vegaEmbed !== "function") return Promise.resolve();
    if (views[chart.id]) { try { views[chart.id].finalize(); } catch (e) {} views[chart.id] = null; }
    var relative = panelRelative(chart, state);
    chart.relative = relative;
    var spec = themedSpec(chartSpecOf(chart, relative));
    if (spec.facet) {
      // faceted grid fills the wide column; refit its columns + inner width to it
      div.style.maxWidth = "";
      sizeFacetGrid(spec, div.getBoundingClientRect().width);
    } else if (chart.summary) {
      // A "container" width latches a stale fit at the summary's eager embed. A numeric plot
      // width sizes the SVG deterministically as plot+chrome; the allowance leaves room for
      // the y-axis and legend. The spec's autosize re-pads the chrome once data arrives (the
      // axis extents, hence label widths, are unknown at the empty-dataset embed).
      div.style.maxWidth = "1200px";
      var cw0 = div.getBoundingClientRect().width;
      spec.width = (cw0 > 0 ? cw0 : 1200) - 165;
      if (spec.width < 200) spec.width = 200;
    } else {
      // Cap width by bar count so a few-group chart does not sprawl into giant bars: a wide
      // chart keeps the full column, a 6-bar one narrows to ~500px. fit-x holds the y-axis +
      // legend chrome inside this width; reflowView re-applies it once the node settles
      var nBars = rowsFor(chart, wv, state).length;
      div.style.maxWidth = Math.max(340, Math.min(1200, nBars * 52 + 180)) + "px";
    }
    setChartNote(chart, relative, state);
    return vegaEmbed(div, spec, { actions: true }).then(function (res) {
      views[chart.id] = res.view;
      var rows = rowsFor(chart, wv, state);
      res.view.data("points", rows).run();
      // First status fill after a lazy embed (the effect only updates existing views)
      // Only a "container"-width detail chart needs its width re-applied after the metric
      // node settles; facets and summaries carry their own numeric width
      if (!spec.facet && !chart.summary) reflowView(res.view, div);
    }).catch(function () {});
  }

  // chartNoteFor is the Go-written honesty caveat a panel carries. A normalised panel
  // gets the text for its shape: a detail panel scales whiskers, a summary panel draws no
  // interval at all, so one wording cannot be true of both. A panel that cannot be
  // normalised while the page is in multiples says that too, and says which of the two
  // reasons it is - otherwise its absolute bars sit unmarked among relative ones. In the
  // absolute view the toolbar says it once for the whole page, so no panel repeats it.
  //
  // Both those texts end "while the rest of the page is in multiples", so they are only
  // printed where that is true. On a run no baseline reaches - no library in a group, or
  // no baseline resolved - every panel is absolute, the page says so once above the
  // first section, and a per-panel caveat would name a notation nothing on the page is in.
  function chartNoteFor(chart, relative, state) {
    if (relative) return (chart.summary ? MODEL.summary_chart_note : MODEL.chart_note) || "";
    if (state.absolute) return "";
    if (!CHARTS.some(function (c) { return panelRelative(c, state); })) return "";
    if (groupBase(chart.cgroup, state) === "") return MODEL.ungrouped_chart_note || "";
    return MODEL.unanchored_chart_note || "";
  }

  function setChartNote(chart, relative, state) {
    var n = document.getElementById("chart-note-" + chart.id);
    if (!n) return;
    n.textContent = chartNoteFor(chart, relative, state);
  }

  // bestFacetCols: column count in [1,maxCols] with the fewest empty last-row cells (0
  // when a divisor of n fits), largest on ties - a full last row avoids stray x-axes
  function bestFacetCols(n, maxCols) {
    if (maxCols < 2) return 1;
    var best = 1, bestEmpty = 1e9;
    for (var c = 2; c <= maxCols; c++) {
      var rows = truncInt((n + c - 1) / c);
      var empty = rows * c - n;
      if (empty <= bestEmpty) { best = c; bestEmpty = empty; } // <= -> larger c wins ties
    }
    return best;
  }

  // sizeFacetGrid fits a faceted spec to the container: divisor column count + inner width
  // grown to fill the row, bounded so a facet neither shrinks below its baked width nor
  // sprawls. Width-0 container keeps the baked fallback.
  function sizeFacetGrid(spec, containerW) {
    if (!(containerW > 0)) return;
    var n = (spec.facet && spec.facet.sort && spec.facet.sort.length) || spec.columns || 1;
    var base = (spec.spec && spec.spec.width) || 150;
    var gutter = 95;    // y-axis + spacing, over-estimated so the row never overflows
    var maxInner = 460; // cap so a few facets don't sprawl
    var maxCols = truncInt(containerW / (base + gutter));
    if (maxCols < 1) maxCols = 1;
    if (maxCols > n) maxCols = n;
    var cols = bestFacetCols(n, maxCols);
    var inner = truncInt(containerW / cols) - gutter;
    if (inner < base) inner = base;
    if (inner > maxInner) inner = maxInner;
    spec.columns = cols;
    if (spec.spec) spec.spec.width = inner;
  }

  // reflowView re-applies the settled container width after a <details> opens: a
  // "container"-width view embedded mid-layout latches a stale width and collapses the
  // x-axis labels until a resize. Two frames cover layout then paint.
  function reflowView(view, div) {
    function apply() {
      try { var w = div.getBoundingClientRect().width; if (w > 0) view.width(w).run(); } catch (e) {}
    }
    requestAnimationFrame(function () { apply(); requestAnimationFrame(apply); });
  }

  // embedChartsFor lazily embeds every chart of one (workload, metric) node, once, on the
  // metric node's first open
  function embedChartsFor(workload, metric) {
    CHARTS.forEach(function (chart) {
      if (chart.workload !== workload || chart.metric !== metric) return;
      if (chart.embedded) return;
      chart.embedded = true;
      embedChart(chart, chartState());
    });
  }

  // inClosedDetails reports whether any <details> ancestor of el is collapsed - the
  // element is then not laid out, so a "container"-width chart would measure 0 there
  function inClosedDetails(el) {
    for (var d = el.closest("details"); d; d = d.parentElement ? d.parentElement.closest("details") : null) {
      if (!d.open) return true;
    }
    return false;
  }

  // embedVisibleWithin embeds every not-yet-embedded chart inside container that is now
  // laid out - used when a workload section reopens (its summary and any open metric)
  function embedVisibleWithin(container) {
    CHARTS.forEach(function (chart) {
      if (chart.embedded) return;
      var div = document.getElementById("chart-" + chart.id);
      if (!div || !container.contains(div) || inClosedDetails(div)) return;
      chart.embedded = true;
      embedChart(chart, chartState());
    });
  }

  // chartState is the read-only slice of store state a chart panel is built from:
  // the hidden set plus the values notation (mode + per-group baselines)
  function chartState() {
    var store = Alpine.store("report");
    return { hidden: store.hidden, absolute: store.absolute, baselines: store.baselines };
  }

  // unanchoredRows reports whether some row of a panel's table has a plotted cell but no
  // usable baseline value - the rows a relative panel drops
  function unanchoredRows(wv, metric, cgroup, base) {
    var table = wv && tableByMetric(wv, metric);
    if (!table) return false;
    var found = false;
    (table.rows || []).forEach(function (tr) {
      if (baseValueFor(tr, base) > 0) return;
      wv.columns.forEach(function (k) {
        if (libGroup(k) === cgroup && tr.cells[k] && tr.cells[k].plot) found = true;
      });
    });
    return found;
  }

  // cellCore picks which of the model's decided strings a cell shows: the multiple of
  // its group's baseline, or the absolute. Selection only - the client formats nothing,
  // and a cell the projection left without a ratio against that baseline keeps its
  // absolute text.
  function cellCore(c, base, absolute) {
    if (!absolute && c.rel && c.rel[base] != null) return c.rel[base];
    return c.core;
  }

  // renderCellInto renders one cell into a <td>, echoing the model's own strings (never
  // formats a number). A bimodal cell shows HiText | LoText plus its Suffix; mode pairs
  // are absolutes in either notation.
  function renderCellInto(td, c, base, absolute) {
    if (!c || !c.present) {
      td.appendChild(txt(c ? c.core : "-")); // model carries "-" for absent
      return;
    }
    if (c.modes) {
      // core = the mode pair; the pipe is a styled separator, not an md escape
      var coreSpan = el("span", { class: c.is_best ? "best" : "" });
      coreSpan.appendChild(txt(c.modes.hi_text));
      coreSpan.appendChild(el("span", { class: "modesep", text: "|" }));
      coreSpan.appendChild(txt(c.modes.lo_text + boundText(c.bound)));
      td.appendChild(coreSpan);
      if (c.suffix) td.appendChild(el("span", { class: "suffix", text: c.suffix }));
      return;
    }
    var core = el("span", { class: c.is_best ? "best" : "", text: cellCore(c, base, absolute) });
    td.appendChild(core);
    if (c.suffix) td.appendChild(el("span", { class: "suffix", text: c.suffix }));
  }

  // boundText mirrors the Go boundText: a bimodal bound rides with the mode pair
  function boundText(b) {
    if (b === "floor") return " (floor)";
    if (b === "ceiling") return " (ceiling)";
    return "";
  }

  // sortedRowIndices orders rows by what the sorted column displays: rows with no figure at
  // all last, ties break on model order. The key has to follow the notation - in the
  // relative view each cell shows a multiple of its own row's baseline, and keying on the
  // raw value there leaves the sorted column visibly unordered, since the divisor differs
  // per row. A multiple and an absolute are two units, so they never interleave; each is
  // ordered within itself, and the column under the sort arrow is ordered end to end.
  function sortedRowIndices(table, sortLib, dir, state) {
    var rows = table.rows.map(function (r, i) { return { r: r, i: i }; });
    if (!sortLib) return rows.map(function (x) { return x.i; }); // no sort -> model order
    var base = state && !state.absolute ? baseOf(sortLib, state) : "";
    rows.sort(function (a, b) {
      var av = sortKeyFor(a.r, sortLib, base), bv = sortKeyFor(b.r, sortLib, base);
      // no figure to order by: last, regardless of direction
      var an = av == null, bn = bv == null;
      if (an && bn) return a.i - b.i;
      if (an) return 1;
      if (bn) return -1;
      // Two notations in one column: every multiple sorts ahead of every absolute whichever
      // way the direction points, since neither is larger or smaller than the other
      if (av.tier !== bv.tier) return av.tier - bv.tier;
      var cmp = av.v < bv.v ? -1 : av.v > bv.v ? 1 : a.i - b.i;
      return dir === "asc" ? cmp : -cmp;
    });
    return rows.map(function (x) { return x.i; });
  }
  // sortKeyFor is the number one cell displays, with the notation it is displayed in: tier 0
  // for a figure in the column's own notation (a multiple in the relative view, the raw
  // value in the absolute one), tier 1 for a fallback absolute the baseline could not
  // divide. Those are not comparable with a multiple, but they are all one unit and fully
  // comparable with each other, so they are ordered rather than left in model order under a
  // sort arrow. null is no figure at all.
  function sortKeyFor(row, libKey, base) {
    var v = valueFor(row, libKey);
    if (v == null) return null;
    if (base === "") return { tier: 0, v: v };           // absolute view: one notation, one tier
    if (!anchors(row.cells[libKey], base)) return { tier: 1, v: v };
    var div = baseValueFor(row, base);
    // A cell that prints a multiple the divisor cannot reproduce is in neither tier: it
    // belongs to the multiples and no view can order it among them
    return div > 0 ? { tier: 0, v: v / div } : null;
  }
  function valueFor(row, libKey) {
    var c = row.cells[libKey];
    // Value is the raw *float64 (may be 0, a legit value); absent/non-rankable -> null
    return c && c.value != null ? c.value : null;
  }

  // ---- render one metric table into a container, honouring current interaction state ----
  function renderTable(container, wv, table, state) {
    var cols = wv.columns.filter(function (k) { return !state.filteredCols || state.filteredCols.has(k); });
    var cap = valuesCaption(wv, table, state);
    if (cap) container.appendChild(el("p", { class: "note small", text: cap }));
    var wrap = el("div", { class: "tbl-wrap" });
    var t = el("table");

    // header: a static "params" column + one clickable header per library column
    var thead = el("thead");
    var htr = el("tr");
    htr.appendChild(el("th", { class: "static", text: "params" }));
    cols.forEach(function (key) {
      var sortState = state.sort[tableId(wv, table)];
      var isSorted = sortState && sortState.lib === key;
      var th = el("th", {
        class: (isSorted ? "sorted " : "") + colClass(key, state),
        "data-lib": key,
        "data-dir": isSorted ? (sortState.dir === "asc" ? "▲" : "▼") : "",
        title: "click to sort on " + libLabel(key)
      });
      th.appendChild(el("span", { class: "swatch", style: "background:" + libColor(key) }));
      th.appendChild(txt(" " + libLabel(key)));
      th.addEventListener("click", function () { state.onSort(wv, table, key); });
      th.addEventListener("mouseenter", function () { state.onHighlight(key); });
      th.addEventListener("mouseleave", function () { state.onHighlight(null); });
      htr.appendChild(th);
    });
    thead.appendChild(htr);
    t.appendChild(thead);

    // body: rows filtered on the row label, ordered by the active sort
    var sortState = state.sort[tableId(wv, table)];
    var order = sortState
      ? sortedRowIndices(table, sortState.lib, sortState.dir, state)
      : table.rows.map(function (_, i) { return i; });
    var tbody = el("tbody");
    order.forEach(function (ri) {
      var r = table.rows[ri];
      if (state.rowFilter && r.label.toLowerCase().indexOf(state.rowFilter) < 0) return;
      var tr = el("tr");
      tr.appendChild(el("td", { text: r.label }));
      cols.forEach(function (key) {
        var td = el("td", { class: colClass(key, state) });
        renderCellInto(td, r.cells[key], baseOf(key, state), state.absolute);
        tr.appendChild(td);
      });
      tbody.appendChild(tr);
    });
    t.appendChild(tbody);
    wrap.appendChild(t);
    container.appendChild(wrap);
  }

  function tableId(wv, table) { return wv.key + "::" + table.metric.metric; }
  // baseOf resolves the baseline a library's cells are read against: its own group's,
  // never another's (cross-group multiples are not comparable)
  function baseOf(key, state) { return groupBase(libGroup(key), state); }
  function colClass(key, state) {
    var c = "";
    if (state.hidden.has(key)) c += "col-hidden ";
    if (state.highlight === key) c += "col-highlight ";
    return c.trim();
  }

  // ---- render the document body from the model ----
  // The <details> section wrappers are created once here (outside the containers the
  // reactive effect refills), so a section's open/closed state survives every re-render.
  // Chart divs come from the Go template, not here - Vega owns them.

  // sectionDetails builds one open <details class="sec"> with its summary heading
  function sectionDetails(title) {
    var det = el("details", { class: "sec", open: "" });
    det.appendChild(el("summary", { text: title }));
    return det;
  }

  function renderStatic(root) {
    // env section (a capped key/value fact sheet, not a full-width data grid)
    if (MODEL.env && MODEL.env.have_env) {
      var envSec = sectionDetails("Environment");
      envSec.appendChild(kvTable(envRows(MODEL.env)));
      root.appendChild(envSec);
    } else {
      root.appendChild(el("p", { class: "note", text: "env.json not found - environment manifest unavailable." }));
    }
    // preset
    if (MODEL.preset && MODEL.preset.trim()) {
      var det = el("details", { class: "preset" });
      det.appendChild(el("summary", { text: "Preset parameters" }));
      det.appendChild(el("pre", { text: MODEL.preset.replace(/\n+$/, "") }));
      root.appendChild(det);
    }
    // reading legend: its own left-aligned wrapping table class, no .tbl-wrap
    if (MODEL.legend && MODEL.legend.length) {
      var legSec = sectionDetails("Reading the tables");
      var lt = el("table", { class: "legend-table" });
      var lh = el("thead"); var lhr = el("tr");
      lhr.appendChild(el("th", { class: "static", text: "notation" }));
      lhr.appendChild(el("th", { class: "static", text: "meaning" }));
      lh.appendChild(lhr); lt.appendChild(lh);
      var lb = el("tbody");
      MODEL.legend.forEach(function (le) {
        var tr = el("tr");
        tr.appendChild(el("td", null, mdInlineNodes(le.notation)));
        tr.appendChild(el("td", null, mdInlineNodes(le.meaning)));
        lb.appendChild(tr);
      });
      lt.appendChild(lb);
      legSec.appendChild(lt);
      root.appendChild(legSec);
    }
    // Results: the Go-written caption (which metric each row is about, and how to read a
    // cell), then a stable container the effect re-renders. Without the caption a cell's
    // "+18% (gws)" names no quantity - the same sentence report.md carries. With no group
    // there is no summary cell to render, and the projection's note stands in place of the
    // section - the same decision, off the same model fields, as the Markdown fold.
    if (MODEL.groups.length && MODEL.glance && MODEL.glance.length) {
      var resSec = sectionDetails("Results");
      if (MODEL.glance_caption) {
        resSec.appendChild(el("p", { class: "note small" }, mdInlineNodes(MODEL.glance_caption)));
      }
      resSec.appendChild(el("div", { id: "glance-container" }));
      root.appendChild(resSec);
    } else if (MODEL.glance_note) {
      root.appendChild(el("p", { class: "note", text: MODEL.glance_note }));
    }
  }

  // buildValuesControls is the values notation panel: the relative/absolute switch plus
  // one baseline selector per present group. Both are global - a change re-reads the
  // Results row, every table and every chart together, so two different active baselines
  // can never sit in one document.
  function buildValuesControls(store) {
    var wrap = el("div", { class: "libchips", id: "values-controls" });
    var mode = el("label", { class: "libchip", id: "values-mode-chip", title: valuesModeTitle({ baselines: store.baselines }) });
    var sel = el("select", { id: "values-mode" });
    sel.appendChild(el("option", { value: "relative", text: "relative" }));
    sel.appendChild(el("option", { value: "absolute", text: "absolute" }));
    sel.value = store.absolute ? "absolute" : "relative";
    sel.addEventListener("change", function () { Alpine.store("report").setAbsolute(sel.value === "absolute"); });
    mode.appendChild(el("span", { text: "values" }));
    mode.appendChild(sel);
    wrap.appendChild(mode);

    MODEL.groups.forEach(function (g) {
      var opts = groupBaseOptions(g.label);
      if (!opts.length) return; // a group nobody ran has no column and needs no baseline
      var chip = el("label", { class: "libchip", title: "the library every value in the " + g.label + " group is read against" });
      var gs = el("select", { id: "baseline-" + domSlug(g.label) });
      opts.forEach(function (key) { gs.appendChild(el("option", { value: key, text: libLabel(key) })); });
      gs.value = store.baselines[g.label] || "";
      gs.addEventListener("change", function () { Alpine.store("report").setBaseline(g.label, gs.value); });
      chip.appendChild(el("span", { text: "baseline " + g.label }));
      chip.appendChild(gs);
      wrap.appendChild(chip);
    });
    return wrap;
  }

  // domSlug sanitizes a label to [a-z0-9-] for an element id
  function domSlug(s) {
    return String(s).toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
  }

  // renderGlance refills the glance container for the current baseline selection
  function renderGlance(baselines) {
    var c = document.getElementById("glance-container");
    if (!c) return;
    c.textContent = "";
    c.appendChild(glanceTable(MODEL.glance, baselines));
  }

  // envRows folds the manifest into the env fact sheet, in the same row order as
  // mdEnvHeader in render_md.go (the two must not drift). An empty field drops its row.
  function envRows(e) {
    var rows = [];
    rows.push(["host", e.goos + "/" + e.goarch + (e.kernel ? " (kernel " + e.kernel + ")" : "")]);
    if (e.os_name) rows.push(["os", e.os_name]);
    if (e.go_version) rows.push(["go", e.go_version]);
    if (e.preset) rows.push(["preset", e.preset]);
    if (e.cpu_model) rows.push(["cpu", e.cpu_model]);
    if (e.cpu_topology) rows.push(["cpu topology", e.cpu_topology]);
    if (e.cpu_max_freq) rows.push(["cpu max freq", e.cpu_max_freq]);
    if (e.cpu_governor) rows.push(["cpu governor", e.cpu_governor]);
    if (e.cpu_counts) rows.push(["cpus / GOMAXPROCS", e.cpu_counts]);
    if (e.mem_total) rows.push(["memory", e.mem_total]);
    if (e.thp) rows.push(["transparent hugepages", e.thp]);
    if (e.gogc) rows.push(["GOGC", e.gogc]);
    if (e.gomemlimit) rows.push(["GOMEMLIMIT", e.gomemlimit]);
    if (e.fd_limit) rows.push(["fd limit", e.fd_limit]);
    if (e.somaxconn) rows.push(["somaxconn", e.somaxconn]);
    if (e.netdev_max_backlog) rows.push(["netdev_max_backlog", e.netdev_max_backlog]);
    if (e.conntrack) rows.push(["conntrack", e.conntrack]);
    if (e.conntrack_timeouts) rows.push(["conntrack timeouts", e.conntrack_timeouts]);
    if (e.port_range) rows.push(["ephemeral ports", e.port_range]);
    if (e.lib_versions) {
      var parts = Object.keys(e.lib_versions).sort().map(function (k) { return k + " " + e.lib_versions[k]; });
      rows.push(["lib versions", parts.join(", ")]);
    }
    if (e.timestamp) rows.push(["generated", e.timestamp]);
    if (e.git_sha) rows.push(["harness git sha", e.git_sha]);
    if (e.local_sources) Object.keys(e.local_sources).sort().forEach(function (module) { rows.push(["source " + module, e.local_sources[module]]); });
    return rows;
  }
  function kvTable(rows) {
    // env-table: a narrow left-aligned fact sheet, no .tbl-wrap
    var t = el("table", { class: "env-table" });
    var head = el("thead"); var hr = el("tr");
    hr.appendChild(el("th", { class: "static", text: "field" }));
    hr.appendChild(el("th", { class: "static", text: "value" }));
    head.appendChild(hr); t.appendChild(head);
    var b = el("tbody");
    rows.forEach(function (kv) {
      var tr = el("tr");
      tr.appendChild(el("td", { text: kv[0] }));
      tr.appendChild(el("td", { text: kv[1] }));
      b.appendChild(tr);
    });
    t.appendChild(b);
    return t;
  }

  // The at-a-glance table renders no bold (matches the md fold): each group cell names
  // that group's baseline and where it stands ("maws-engine +30% (nbio)"), or the model
  // "load-limited" core. Switching the baseline picks another Go-decided cell from the
  // same row - the client never computes a percent. Group columns and their headers come
  // from the model's Groups so the label order matches every other surface.
  // glanceCellFor picks a group's summary cell for the active baseline. A baseline with
  // no cell in this row never ran it, so it reads "-", the token the tables use for a
  // library that did not run a cell - never "load-limited", which the report reserves for
  // the load generator giving out, and which report.md would not print here. Mirrors
  // GlanceCells.Cell in model.go: the two surfaces must answer this the same way.
  function glanceCellFor(gc, base) {
    var c = gc && gc.by_base ? gc.by_base[base] : null;
    return c || { core: "-", present: false };
  }

  function glanceTable(glance, baselines) {
    var groups = MODEL.groups.map(function (g) { return g.label; });
    var t = el("table");
    var head = el("thead"); var hr = el("tr");
    ["workload", "params"].concat(groups).forEach(function (h) {
      hr.appendChild(el("th", { class: "static", text: h }));
    });
    head.appendChild(hr); t.appendChild(head);
    var b = el("tbody");
    glance.forEach(function (gr) {
      var tr = el("tr");
      tr.appendChild(el("td", { text: gr.title }));
      tr.appendChild(el("td", { text: gr.params }));
      groups.forEach(function (glabel) {
        var td = el("td");
        var gc = gr.cells[glabel] || {};
        var base = (baselines && baselines[glabel]) || gc.base || "";
        var c = glanceCellFor(gc, base);
        if (!c.present) {
          td.appendChild(txt(c.core));
        } else {
          // no bold here: the baseline name, its verdict, and the suffix, verbatim
          td.appendChild(txt(c.core ? libLabel(c.lib) + " " + c.core : libLabel(c.lib)));
          if (c.suffix) td.appendChild(el("span", { class: "suffix", text: c.suffix }));
        }
        tr.appendChild(td);
      });
      b.appendChild(tr);
    });
    t.appendChild(b);
    return el("div", { class: "tbl-wrap" }, [t]);
  }

  // renderWorkloadShells builds one <details open> per workload: captions, the per-group
  // summary charts, then one collapsed metric node per table (its charts + a nested table
  // node). The [data-table] containers the effect refills live inside, so open state survives.
  function renderWorkloadShells(root) {
    MODEL.workloads.forEach(function (wv) {
      var sec = el("details", { class: "sec", open: "", "data-workload": wv.key });
      sec.appendChild(el("summary", { text: wv.title }));
      // one line, mirroring mdGroupCaption: the fixed params ride on the groups sentence
      var cap = groupCaption(wv.columns);
      if (cap && wv.caption) cap += "; all cells " + wv.caption;
      else if (!cap && wv.caption) cap = "All cells: " + wv.caption;
      if (cap) sec.appendChild(el("p", { class: "note small", text: cap + "." }));

      // Per-workload overview line charts at the top of the section: the headline metric
      // per group (one panel each, in group order). The per-metric detail
      // panels follow below.
      var summaryCharts = [];
      CHARTS.forEach(function (c) { if (c.summary && c.workload === wv.key) summaryCharts.push(c); });
      if (summaryCharts.length) {
        sec.appendChild(el("p", { class: "note small", text: summaryCaption(wv, summaryCharts[0].sweep) }));
        summaryCharts.forEach(function (sc) {
          var sdiv = document.getElementById("chart-" + sc.id);
          if (sdiv) {
            sec.appendChild(sdiv);
            sec.appendChild(el("p", { class: "note small chart-note", id: "chart-note-" + sc.id }));
          }
        });
      }

      (wv.tables || []).forEach(function (table, ti) {
        // One collapsed metric node per table; the Go-emitted chart divs are reparented in
        // (Vega owns them) and embedded lazily on first open
        var mdet = el("details", { class: "metric" });
        mdet.appendChild(el("summary", { text: ti === 0 ? headlineCaption(wv) : supportingCaption(wv, table.metric) }));

        CHARTS.forEach(function (chart) {
          if (chart.summary) return; // the summary panel lives at the section top, not here
          if (chart.workload !== wv.key || chart.metric !== table.metric.metric) return;
          var chartDiv = document.getElementById("chart-" + chart.id);
          if (chartDiv) {
            mdet.appendChild(chartDiv);
            mdet.appendChild(el("p", { class: "note small chart-note", id: "chart-note-" + chart.id }));
          }
        });

        // the metric table itself, one level deeper and collapsed by default
        var tdet = el("details", { class: "tbl" });
        tdet.appendChild(el("summary", { text: "table" }));
        tdet.appendChild(el("div", { "data-table": tableId(wv, table) }));
        mdet.appendChild(tdet);

        mdet.addEventListener("toggle", function () {
          if (mdet.open) embedChartsFor(wv.key, table.metric.metric);
        });
        sec.appendChild(mdet);
      });

      (wv.notes || []).forEach(function (note) {
        sec.appendChild(el("p", { class: "note small", text: note }));
      });
      // Reopening a section re-embeds anything that a theme flip dropped while it was closed
      sec.addEventListener("toggle", function () { if (sec.open) embedVisibleWithin(sec); });
      root.appendChild(sec);
    });
  }

  // headlineCaption is the headline metric node's summary line: the metric label and
  // its better-direction
  function headlineCaption(wv) {
    var dir = wv.headline.lower_better ? "lower is better" : "higher is better";
    return wv.headline.label + " (" + dir + ")";
  }

  // summaryCaption labels the per-workload overview: the headline metric over its sweep
  // axis, with the collapsed axis noted, and the better-direction
  function summaryCaption(wv, sweep) {
    var dir = wv.headline.lower_better ? "lower is better" : "higher is better";
    var over = sweep === "conns"
      ? "over connection count"
      : "over payload size, median across connections";
    return "Summary: " + wv.headline.label + " " + over + " (" + dir + ")";
  }

  // tableValuesFacts mirrors the same function in render_md.go: how one table reads under
  // the current baselines, folded from the projection's own per-table answers
  // (table.anchors, table.figure_rows) rather than re-derived. Both value captions and the
  // values switch's own tooltip are built from it, so none of the three can promise a
  // notation the cells are not in.
  function tableValuesFacts(wv, table, state) {
    var present = {}; wv.columns.forEach(function (c) { present[c] = true; });
    var f = { anchored: [], orphaned: [] };
    MODEL.groups.forEach(function (g) {
      var base = groupBase(g.label, state);
      var members = g.members.filter(function (m) { return present[m]; });
      if (!base || !members.length) return;
      var figureRows = (table.figure_rows || {})[g.label] || 0;
      var a = (table.anchors || {})[base];
      if (!a || (!a.anchored && !a.sole_base)) {
        // a group whose columns print no figure at all is in no notation: naming it as
        // absolute would point at raw values this table does not carry
        if (!figureRows) return;
        f.orphaned.push(g.label + " (" + libLabel(base) + " " + ((a && a.reason) || "did not run this table") + ")");
        return;
      }
      // a sole baseline reads x1.00 against nothing, which the legend's x1.30 entry
      // already decodes, so it is named the same way as a group that compares
      f.anchored.push(g.label + " - " + libLabel(base));
    });
    if (table.ungrouped && table.ungrouped_figure_rows) f.orphaned.push("the ungrouped columns (no group, so no baseline)");
    return f;
  }

  // factsDivide reports whether the relative notation prints a multiple anywhere in the
  // table these facts came from - the one condition under which a caption or a tooltip may
  // offer that notation as the way to see multiples
  function factsDivide(f) { return f.anchored.length > 0; }

  // valuesCaption states the notation one table is in. Both notations are folded from one
  // set of facts, exactly as mdValuesCaption folds them, so the absolute caption offers the
  // relative notation for the columns that notation really divides and no others.
  function valuesCaption(wv, table, state) {
    var f = tableValuesFacts(wv, table, state);
    // Nothing to say about the notation at all - no group of this table has a baseline and
    // no column of it stays absolute for want of one - so no caption in either notation,
    // pointer included. mdValuesCaption returns here too
    if (!factsDivide(f) && !f.orphaned.length) return "";
    return (state.absolute ? absoluteParts(f) : relativeParts(f)).join(" ");
  }

  // relativeParts mirrors valuesFacts.relativeParts in render_md.go: one sentence naming
  // what each group is read against, the columns that carry no baseline, and the way to the
  // raw figures. The per-cell rules are the legend's, stated once for the report.
  function relativeParts(f) {
    if (!factsDivide(f)) return ["Absolutes in " + f.orphaned.join(", ") + " in either notation."];
    var s = "Multiples of each group's baseline where one could anchor (" + f.anchored.join("; ") + ")";
    if (f.orphaned.length) s += ", absolutes in " + f.orphaned.join(", ");
    // The Markdown twin names the flag here; this surface names the control instead
    return [s + "; the values switch above shows the raw figures."];
  }

  // absoluteParts mirrors valuesFacts.absoluteParts in render_md.go: one sentence stating
  // what the other notation would divide here, and nothing beyond that
  function absoluteParts(f) {
    if (!factsDivide(f)) return ["Absolutes in " + f.orphaned.join(", ") + " in either notation."];
    var s = "Absolutes; the values switch above divides each group by its baseline where one could anchor (" +
      f.anchored.join("; ") + ")";
    if (f.orphaned.length) s += ", and keeps absolutes in " + f.orphaned.join(", ");
    return [s + "."];
  }

  // pageDivides asks the per-table question of the whole document: under the current
  // baselines, does the relative notation print a multiple anywhere at all? It is the same
  // fold every values caption is built from, so the switch and the captions beneath it
  // cannot disagree about what the other notation holds.
  function pageDivides(state) {
    return MODEL.workloads.some(function (wv) {
      return (wv.tables || []).some(function (t) { return factsDivide(tableValuesFacts(wv, t, state)); });
    });
  }

  // valuesModeTitle is the values switch's own tooltip. It offers multiples only where some
  // table on the page has a baseline that divides one: a switch whose two positions print
  // the same figures has to say so rather than name a notation this document is not in.
  function valuesModeTitle(state) {
    if (!pageDivides(state)) {
      return "both positions show the same raw figures: the baselines selected here divide nothing in this report";
    }
    return "relative shows each value as a multiple of its group's baseline; absolute shows the raw figures";
  }

  function groupCaption(cols) {
    var present = {}; cols.forEach(function (c) { present[c] = true; });
    var parts = [];
    MODEL.groups.forEach(function (g) {
      var members = g.members.filter(function (m) { return present[m]; }).map(libLabel);
      if (members.length) parts.push(g.label + " - " + members.join(" · "));
    });
    if (!parts.length) return "";
    return "Groups (best in each in bold): " + parts.join("; ");
  }
  function supportingCaption(wv, md) {
    return md.label + " (" + (md.lower_better ? "lower" : "higher") + " is better)";
  }

  function renderFootnotes(root) {
    var f = MODEL.footnotes;
    var sec = sectionDetails("Footnotes & disclosed asymmetries");
    var wrap = el("div", { class: "footnotes" });
    var ul = el("ul");
    // The Go-written caveats, with their inline Markdown rendered as nodes (the same pass
    // the legend uses), so one caveat reads the same on both surfaces
    (f.caveats || []).forEach(function (c) { ul.appendChild(el("li", null, mdInlineNodes(c))); });
    // Asymmetries: collapse same-reason families of >=3 into a count line (matches md)
    var groups = [], idx = {};
    (f.asymmetries || []).forEach(function (a) {
      var sep = " - ", i = a.lastIndexOf(sep), reason = i >= 0 ? a.slice(i + sep.length) : a;
      if (idx[reason] != null) { groups[idx[reason]].members.push(a); return; }
      idx[reason] = groups.length; groups.push({ reason: reason, members: [a] });
    });
    groups.forEach(function (g) {
      if (g.members.length >= 3) {
        ul.appendChild(el("li", { text: g.members.length + " cells - " + g.reason + " (per-cell counts in raw.jsonl)" }));
      } else {
        g.members.forEach(function (m) { ul.appendChild(el("li", { text: m })); });
      }
    });
    wrap.appendChild(ul);
    sec.appendChild(wrap);
    root.appendChild(sec);
  }

  // ---- CSV export: reflects the current filtered/hidden view ----
  // Columns = the visible (non-filtered) library columns; rows = the filtered rows in
  // the active sort order. Values are the model's raw Value (never reformatted); the
  // displayed Core text is included too so the export is human-readable.
  function buildCSV(state) {
    var lines = [];
    MODEL.workloads.forEach(function (wv) {
      var cols = wv.columns.filter(function (k) { return (!state.filteredCols || state.filteredCols.has(k)) && !state.hidden.has(k); });
      (wv.tables || []).forEach(function (table) {
        var metadata = ["workload", "metric", "params"];
        if (wv.key === "idle") metadata.push("idle_tcp_keepalive");
        lines.push(csvRow(metadata.concat(cols.map(libLabel))));
        var st = state.sort[tableId(wv, table)];
        var order = st ? sortedRowIndices(table, st.lib, st.dir, state) : table.rows.map(function (_, i) { return i; });
        order.forEach(function (ri) {
          var r = table.rows[ri];
          if (state.rowFilter && r.label.toLowerCase().indexOf(state.rowFilter) < 0) return;
          var row = [wv.key, table.metric.metric, r.label];
          if (wv.key === "idle") row.push(r.idle_tcp_keepalive || "");
          cols.forEach(function (k) {
            var c = r.cells[k];
            // raw value (echoed, never formatted) plus the display text
            var v = c && c.value != null ? c.value : "";
            var disp = c && c.present ? cellText(c) : "-";
            row.push(v === "" ? disp : v + " (" + disp + ")");
          });
          lines.push(csvRow(row));
        });
      });
    });
    return lines.join("\n");
  }
  // cellText reconstructs a cell's plain display string from model text only (for CSV)
  function cellText(c) {
    if (c.modes) return c.modes.hi_text + " | " + c.modes.lo_text + boundText(c.bound) + (c.suffix || "");
    return c.core + (c.suffix || "");
  }
  function csvRow(fields) {
    return fields.map(function (f) {
      var s = String(f == null ? "" : f);
      return /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
    }).join(",");
  }
  function downloadCSV(state) {
    var csv = buildCSV(state);
    var blob = new Blob([csv], { type: "text/csv" });
    var url = URL.createObjectURL(blob);
    var a = document.createElement("a");
    a.href = url; a.download = "bench-report.csv";
    document.body.appendChild(a); a.click(); a.remove();
    URL.revokeObjectURL(url);
    return csv; // returned for tests
  }

  // ---- Alpine store: the single mutable reactive surface ----
  function registerStore() {
    Alpine.store("report", {
      hidden: new Set(),        // hidden library keys (reassigned on toggle, never mutated)
      highlight: null,          // cross-table highlighted library
      rowFilter: "",            // row-label filter
      sort: {},                 // tableId -> {lib, dir}
      theme: readTheme(),
      // The values notation: which library each group is read against, and whether cells
      // show absolutes. Both start where the Go build put them, so this page and its
      // report.md sibling open saying the same thing.
      baselines: Object.assign({}, MODEL.baselines || {}),
      absolute: !!MODEL.absolute,

      get allLibs() { return MODEL.libraries.map(function (l) { return l.key; }); },
      isHidden: function (k) { return this.hidden.has(k); },

      // toggle: reassignment, never in-place add/delete
      toggle: function (k) {
        var next = new Set(this.hidden);
        next.has(k) ? next.delete(k) : next.add(k);
        this.hidden = next;
      },
      setHighlight: function (k) { this.highlight = k; },
      setFilter: function (v) { this.rowFilter = (v || "").toLowerCase(); },

      // The baseline is global: one group's change re-reads the Results row, the tables
      // and the charts together, so an "x1.30" on the page always means one thing
      setBaseline: function (group, lib) {
        var next = Object.assign({}, this.baselines); next[group] = lib; this.baselines = next;
      },
      setAbsolute: function (v) { this.absolute = !!v; },

      // sort: clicking a column toggles direction; a fresh column uses the metric's
      // LowerBetter as the initial direction hint (leader on top)
      sortBy: function (wv, table, lib) {
        var id = wv.key + "::" + table.metric.metric;
        var cur = this.sort[id], next;
        if (cur && cur.lib === lib) {
          next = { lib: lib, dir: cur.dir === "asc" ? "desc" : "asc" };
        } else {
          next = { lib: lib, dir: table.metric.lower_better ? "asc" : "desc" };
        }
        var s = Object.assign({}, this.sort); s[id] = next; this.sort = s; // reassign
      },

      toggleTheme: function () {
        var cur = document.documentElement.getAttribute("data-theme");
        var next = cur === "dark" ? "light" : "dark";
        this.theme = next;
        document.documentElement.setAttribute("data-theme", next);
        try { localStorage.setItem("bench-theme", next); } catch (e) {}
        // Theme colours are baked into the rendered view, so re-embed. A chart in a closed
        // <details> can't measure now - drop it and re-embed on the next open.
        CHARTS.forEach(function (chart) {
          if (!chart.embedded) return;
          var div = document.getElementById("chart-" + chart.id);
          if (div && inClosedDetails(div)) {
            if (views[chart.id]) { try { views[chart.id].finalize(); } catch (e) {} views[chart.id] = null; }
            chart.embedded = false;
            return;
          }
          embedChart(chart, chartState());
        });
      },

      // The export carries absolutes whatever the page shows, but it carries them in the
      // order the page shows, so the notation has to come along for the sort key
      exportCSV: function () {
        return downloadCSV({
          hidden: this.hidden, filteredCols: null, rowFilter: this.rowFilter, sort: this.sort,
          absolute: this.absolute, baselines: this.baselines
        });
      },
    });
  }

  function readTheme() {
    try { return localStorage.getItem("bench-theme") || "auto"; } catch (e) { return "auto"; }
  }

  // ---- wire everything after Alpine has started ----
  function bootApp() {
    var store = Alpine.store("report");

    // build the toolbar (theme, CSV, row filter, per-library chips)
    var toolbar = document.getElementById("toolbar");
    var themeBtn = el("button", { id: "theme-btn", text: "Toggle theme" });
    themeBtn.addEventListener("click", function () { store.toggleTheme(); });
    var csvBtn = el("button", { id: "csv-btn", text: "Export CSV" });
    csvBtn.addEventListener("click", function () { store.exportCSV(); });
    var filterInput = el("input", { id: "row-filter", type: "search", placeholder: "filter rows..." });
    filterInput.addEventListener("input", function () { store.setFilter(filterInput.value); });
    toolbar.appendChild(themeBtn);
    toolbar.appendChild(csvBtn);
    toolbar.appendChild(filterInput);
    toolbar.appendChild(el("span", { class: "sep", text: "libraries:" }));

    var chips = el("div", { class: "libchips", id: "lib-chips" });
    store.allLibs.forEach(function (key) {
      var chip = el("label", { class: "libchip", "data-lib": key });
      var cb = el("input", { type: "checkbox" });
      cb.checked = true;
      cb.addEventListener("change", function () { store.toggle(key); });
      chip.appendChild(cb);
      chip.appendChild(el("span", { class: "swatch", style: "background:" + libColor(key) }));
      chip.appendChild(el("span", { text: libLabel(key) }));
      chip.addEventListener("mouseenter", function () { store.setHighlight(key); });
      chip.addEventListener("mouseleave", function () { store.setHighlight(null); });
      chips.appendChild(chip);
    });
    toolbar.appendChild(chips);
    toolbar.appendChild(buildValuesControls(store));

    // resolve the initial theme (auto -> system) before first chart embed
    var dark;
    if (store.theme === "auto") {
      dark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
    } else {
      document.documentElement.setAttribute("data-theme", store.theme);
      dark = store.theme === "dark";
    }

    // render static chrome + workload shells (reparents chart divs); metric-node charts
    // embed lazily on first open, so nothing is embedded here
    var main = document.getElementById("report-main");
    renderStatic(main);
    renderWorkloadShells(main);
    renderFootnotes(main);

    // Summary panels sit in an open workload section (not a lazily-opened metric node),
    // so the container width is measurable now - embed them once up front
    CHARTS.forEach(function (chart) {
      if (chart.summary && !chart.embedded) { chart.embedded = true; embedChart(chart, chartState()); }
    });

    // shared render helper the effect + interactions call
    function renderState() {
      var state = {
        hidden: store.hidden,
        highlight: store.highlight,
        rowFilter: store.rowFilter,
        sort: store.sort,
        baselines: store.baselines,
        absolute: store.absolute,
        filteredCols: null,
        onSort: function (wv, table, lib) { store.sortBy(wv, table, lib); },
        onHighlight: function (lib) { store.setHighlight(lib); },
      };
      MODEL.workloads.forEach(function (wv) {
        (wv.tables || []).forEach(function (table) {
          var c = document.querySelector('[data-table="' + cssEscape(tableId(wv, table)) + '"]');
          if (!c) return;
          c.textContent = ""; // clear + re-render (a new subtree; charts untouched)
          renderTable(c, wv, table, state);
        });
      });
      // reflect hidden/highlight on the library chips. Hiding a group's baseline dims
      // its table column and omits it from CSV, while its relative chart series stays
      // drawn at 1.00 because other values are read against it - with
      // whiskers on a bar panel, without on a summary line, which draws no interval at all.
      document.querySelectorAll(".libchip[data-lib]").forEach(function (chip) {
        var k = chip.getAttribute("data-lib");
        chip.classList.toggle("hidden-lib", store.hidden.has(k));
        chip.classList.toggle("highlighted", store.highlight === k);
        var cb = chip.querySelector("input"); if (cb) cb.checked = !store.hidden.has(k);
        var isBase = !store.absolute && k === groupBase(libGroup(k), state);
        chip.classList.toggle("baseline-lib", isBase);
        if (isBase) chip.setAttribute("title", "the baseline of the " + libGroup(k) +
          " group: hiding it dims its table column and omits it from CSV, but on every panel " +
          "drawn in multiples its own series stays at 1.00 - a bar with whiskers where the panel draws bars, a flat line " +
          "where it draws a line (a summary panel carries no interval)");
        else chip.removeAttribute("title");
      });
      // keep the values controls in sync with the store. The switch's tooltip is rewritten
      // too: which columns it can divide is a property of the active baselines, so a
      // selector change can leave a page with nothing to normalise, and the promise has to
      // follow it.
      var vm = document.getElementById("values-mode");
      if (vm) vm.value = store.absolute ? "absolute" : "relative";
      var vmc = document.getElementById("values-mode-chip");
      if (vmc) vmc.setAttribute("title", valuesModeTitle(state));
      MODEL.groups.forEach(function (g) {
        var sel = document.getElementById("baseline-" + domSlug(g.label));
        if (sel) sel.value = store.baselines[g.label] || "";
      });
    }

    // The reactive bridge: on any state change, re-render the tables and push filtered rows
    // into each existing Vega view (a not-yet-embedded chart is filled by embedChart). A
    // values-mode flip swaps in the other Go-built spec, so those panels re-embed.
    Alpine.effect(function () {
      var _ = store.hidden;              // reactive deps (read them so the effect subscribes)
      var __ = store.highlight, ___ = store.rowFilter, ____ = store.sort;
      var baselines = store.baselines, absolute = store.absolute;
      renderGlance(baselines);
      renderState();
      var state = chartState();
      CHARTS.forEach(function (chart) {
        var view = views[chart.id];
        if (!view) return;
        if (chart.relative !== panelRelative(chart, state)) { // the notation flipped under this panel
          embedChart(chart, state);
          return;
        }
        var wv = WV_BY_KEY[chart.workload];
        var rows = rowsFor(chart, wv, state);
        view.data("points", rows).run();
        // The note answers "what is this panel in, and what is the rest of the page in", so
        // it is rewritten on every state change and not only where this panel's own notation
        // flipped: a panel that is absolute in both modes has to stop saying the rest of the
        // page is in multiples once the page is not
        setChartNote(chart, chart.relative, state);
        });
    });
  }

  // Boot when Alpine's store API is available; otherwise use its initialization events.
  var booted = false;
  function startWith() {
    if (booted) return;
    booted = true;
    registerStore();  // idempotent for our single key
    bootApp();
  }
  if (window.Alpine && typeof window.Alpine.store === "function") {
    startWith();
  } else {
    // Alpine not yet loaded/parsed: register the store in its init hook and boot when
    // it has started. Guard against double-boot with the booted flag.
    document.addEventListener("alpine:init", function () { if (!booted) registerStore(); });
    document.addEventListener("alpine:initialized", function () {
      if (booted) return;
      booted = true;
      if (!Alpine.store("report")) registerStore();
      bootApp();
    });
  }

  // Minimal CSS.escape shim for attribute selectors (jsdom + old browsers)
  function cssEscape(s) {
    if (window.CSS && CSS.escape) return CSS.escape(s);
    return String(s).replace(/[^a-zA-Z0-9_-]/g, function (ch) { return "\\" + ch; });
  }

  // Test hooks used by client_test.go
  window.__reportTest = {
    chartRowsFor: chartRowsFor,
    summaryRowsFor: summaryRowsFor,
    panelRelative: panelRelative,
    chartSpecOf: chartSpecOf,
    charts: function () { return CHARTS; },
    valuesCaption: valuesCaption,
    cellCore: cellCore,
    renderCellInto: renderCellInto,
    renderTable: renderTable,
    glanceTable: glanceTable,
    chartNoteFor: chartNoteFor,
    pctText: pctText,
    buildCSV: buildCSV,
  };
})();
