package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// Project turns the aggregated per-cell summaries into the presentation-neutral Model. It
// never panics or errors on data content (empty summaries, all-skipped workloads, nil
// Metrics maps, unknown workload keys). Client-iterated slices are non-nil so JSON yields
// [] not null.
func Project(summaries []CellSummary, env Env, haveEnv bool, preset string, opts Options) Model {
	m := Model{
		Kind:      ModelKind,
		Version:   ModelVersion,
		Env:       projectEnv(env, haveEnv),
		Preset:    preset,
		Groups:    []GroupDef{},
		Libraries: []LibraryDef{},
		Glance:    []GlanceRow{},
		Workloads: []WorkloadView{},
		Footnotes: projectFootnotes(summaries),
	}

	byWorkload := groupByWorkload(summaries)
	present := presentLibs(summaries)
	m.Groups = projectGroups(present)
	m.Libraries = projectLibraries(present, opts.Colors)

	// Build stays total: an unresolved baseline degrades to no reference point (every
	// view falls back to absolutes), because Build already refused such a run
	bases, err := resolveBaselines(present, opts)
	if err != nil {
		bases = map[string]string{}
	}
	m.Baselines = bases
	m.Absolute = opts.Absolute
	m.ChartNote = chartRelativeNote
	m.SummaryChartNote = summaryRelativeNote
	m.UngroupedChartNote = ungroupedChartNote
	m.UnanchoredChartNote = unanchoredChartNote

	wls := orderedWorkloads(byWorkload)
	for _, wl := range wls {
		subs := byWorkload[wl]
		m.Workloads = append(m.Workloads, projectWorkload(wl, subs))
		m.Glance = append(m.Glance, projectGlanceRows(wl, subs, bases)...)
	}
	// A Results row is one summary cell per group, so a run in which no group has a column
	// has no summary at all - not a table of workload names under a caption describing cells,
	// gaps, ties and rivals that table would not carry. Which of the two the report gets is
	// decided here, so both surfaces answer it the same way.
	if len(m.Groups) > 0 {
		m.GlanceCaption = projectGlanceCaption(wls)
	} else if len(m.Glance) > 0 {
		m.GlanceNote = noGlanceNote
	}
	// The legend describes this report, so it is built last, off the projected tables: a
	// run with no grouped library prints neither a multiple nor a Results cell, and rows
	// explaining those two would sit above the note saying the report has neither
	m.Legend = projectLegend(legendFactsOf(m))
	return m
}

// legendFacts is what the reading legend has to know about the run it describes: whether
// any table can print a multiple, whether any cell is bold, and whether the report has a
// Results overview. Bold is decided per group, so a run whose libraries are all
// ungrouped prints no bold either.
//
// The multiples question is asked of every candidate baseline, not of the active one:
// report.html lets a reader re-anchor a group, so a notation reachable from the selector
// is one the legend has to explain even when the configured baseline anchors nothing.
type legendFacts struct{ multiples, results, bold bool }

func legendFactsOf(m Model) legendFacts {
	f := legendFacts{results: len(m.Groups) > 0}
	for _, wv := range m.Workloads {
		for _, t := range wv.Tables {
			for _, a := range t.Anchors {
				if a.Anchored || a.SoleBase {
					f.multiples = true
				}
			}
			for _, tr := range t.Rows {
				for _, c := range tr.Cells {
					if c.IsBest {
						f.bold = true
					}
				}
			}
		}
	}
	return f
}

// The honesty caveats a normalised chart carries, one per panel shape. A detail panel
// draws bars with whiskers scaled by the same constant as the bar, so its interval
// leaves out the baseline's own spread - except on the baseline's own bar, which is
// drawn at 1.00 with the spread of the cell every other whisker was divided by. A summary
// panel draws a line through medians and carries no interval at all. Both leave out what
// the baseline could not anchor rather than mixing notations inside one panel. The same
// caveat, exception included, reaches report.md through the reading legend, which both
// renderers fold - TestRelativeCICaveatExceptsTheBaseline holds the pair together.
const (
	chartRelativeNote = "Relative bars divide each median by the baseline's median in the same row. " +
		"A whisker is that cell's own interval scaled by the same constant, so it leaves out the " +
		"baseline's spread and is narrower than the true interval of the ratio; on the baseline's " +
		"own bar at 1.00 it is that spread, shown rather than hidden. Rows the " +
		"baseline could not anchor are left out here and stay absolute in the table."
	summaryRelativeNote = "Relative lines divide each cell by the baseline's cell in the same row, " +
		"then collapse the other axis to a median of those multiples, so a point is a median of " +
		"like-for-like ratios. They carry no interval at all - the spread behind each point, the " +
		"baseline's included, is in the per-metric panels and the tables below. Rows the baseline " +
		"could not anchor are left out here and stay absolute in the table."
	// What a panel that cannot be normalised says while the rest of the page is in
	// multiples, so absolute bars are never read as multiples of something. There are two
	// such panels: one whose columns have no baseline at all, and one whose baseline
	// anchored no row of its table.
	ungroupedChartNote = "These columns belong to no group, so no baseline normalises " +
		"them: this panel stays in absolute values while the rest of the page is in multiples."
	unanchoredChartNote = "The baseline anchored no row of this table, so this panel stays in " +
		"absolute values while the rest of the page is in multiples - the same absolutes its table " +
		"shows, whose caption says why."
)

// glanceCaptionBody is how to read one Results cell - everything the caption says that does
// not depend on which workloads ran. Both surfaces carry that table, so both carry this from
// one string. It points at the legend's gap row rather than restating it: the cell anatomy is
// one rule, and a caption that spells it out again is a second wording a reader can find
// disagreeing. The escape clause is keyed on there being no gap to state, not on the baseline
// having measured nothing: a load-limited row prints a figure the table below still ranks, so a
// caption denying the figure would contradict the table it captions. The Markdown chrome
// (backticks) is what render_md prints and what the client renders through the same
// inline-Markdown pass as the legend.
const glanceCaptionBody = "Each cell names that group's baseline library and how far it stands " +
	"from the rival in parentheses, read by the `+30%` row of the legend above; where there is no " +
	"gap to state, the cell carries the cause instead. Descriptive only - the per-workload tables " +
	"carry the spread, the full member list and the values behind these gaps."

// noGlanceNote is what stands where the Results section would be when no library in the run
// belongs to a group. Every cell of that table names a group's baseline, so there
// is no cell to render and no gap to state; and since a multiple is read against a group's
// baseline, nothing else in the report is normalised either, which is the part a reader
// reaching for the values switch needs told.
const noGlanceNote = "No library in this run belongs to a group, so no baseline " +
	"anchors anything and there is no Results summary to state where one stands. Every figure " +
	"below is an absolute, in both notations."

// projectGlanceCaption prefixes the reading rules with the metric each Results row states,
// enumerated from the workloads this run actually carries. A fixed enumeration goes stale
// in both directions - too few entries for a report that gained a workload, an entry for a
// workload a filtered run never ran - and a reader matching a caption entry to a row cannot
// tell which of the two happened.
func projectGlanceCaption(workloads []string) string {
	parts := make([]string, 0, len(workloads))
	for _, wl := range workloads {
		dir := "higher is better"
		if glanceCatalog(wl).lowerBetter {
			dir = "lower is better"
		}
		parts = append(parts, fmt.Sprintf("%s: %s (%s)", titleFor(wl), glanceLabel(wl), dir))
	}
	if len(parts) == 0 {
		return glanceCaptionBody
	}
	return "The metric each row states - " + strings.Join(parts, "; ") + ". " + glanceCaptionBody
}

// projectEnv copies the run manifest into an EnvBlock, deciding host/kernel-net display text
// here so md and the client echo one string. An unexposed field stays empty and its row is
// omitted.
func projectEnv(env Env, haveEnv bool) EnvBlock {
	e := EnvBlock{
		HaveEnv:     haveEnv,
		Timestamp:   env.Timestamp,
		GitSHA:      env.GitSHA,
		GoVersion:   env.GoVersion,
		GOOS:        env.GOOS,
		GOARCH:      env.GOARCH,
		NumCPU:      env.NumCPU,
		GOMAXPROCS:  env.GOMAXPROCS,
		CPUCounts:   cpuCountText(env.NumCPU, env.GOMAXPROCS),
		Kernel:      env.Kernel,
		FDLimit:     env.FDLimit,
		LibVersions: env.LibVersions,
		Preset:      env.Preset,
		GOGC:        gogcText(env.GOGC),
		GOMEMLIMIT:  byteSizeText(uint64(max(env.GOMEMLIMIT, 0))),
	}

	if env.Executable.Dirty && e.GitSHA != "" {
		e.GitSHA += " (dirty)"
	}
	if len(env.Executable.LocalSources) > 0 {
		e.LocalSources = make(map[string]string, len(env.Executable.LocalSources))
		for module, source := range env.Executable.LocalSources {
			revision := source.Revision
			if source.Dirty {
				revision += " (dirty)"
			}
			e.LocalSources[module] = revision + ", sha256 " + source.SHA256
		}
	}
	if h := env.Host; h != nil {
		e.OSName = h.OSName
		e.CPUModel = h.CPUModel
		e.CPUTopology = cpuTopologyText(h, env.NumCPU)
		e.CPUMaxFreq = freqText(h.CPUMaxKHz)
		e.CPUGovernor = h.CPUGovernor
		e.MemTotal = byteSizeText(h.MemTotal)
		e.THP = h.THP
	}
	if k := env.KernelNet; k != nil {
		e.Somaxconn = k.Somaxconn
		e.NetdevMaxBacklog = k.NetdevMaxBacklog
		e.Conntrack = conntrackText(k)
		e.ConntrackTimeouts = conntrackTimeoutsText(k)
		e.PortRange = k.IPLocalPortRange
	}
	return e
}

// cpuTopologyText renders cores/threads/sockets and SMT state; empty when the host
// exposed no physical core count
func cpuTopologyText(h *Host, threads int) string {
	if h.CPUCores <= 0 {
		return ""
	}
	parts := []string{countText(h.CPUCores, "core")}
	if threads > 0 {
		parts = append(parts, countText(threads, "thread"))
	}
	if h.CPUSockets > 0 {
		parts = append(parts, countText(h.CPUSockets, "socket"))
	}
	out := strings.Join(parts, " / ")
	if h.SMT != "" {
		out += ", SMT " + h.SMT
	}
	return out
}

// cpuCountText renders the "cpus / GOMAXPROCS" pair as one decided string, so the two
// renderers print one row instead of each formatting two omitempty fields. Empty when
// neither is recorded; an unrecorded side says so rather than read as a measured 0.
func cpuCountText(numCPU, gomaxprocs int) string {
	if numCPU <= 0 && gomaxprocs <= 0 {
		return ""
	}
	return countOrUnrecorded(numCPU) + " / " + countOrUnrecorded(gomaxprocs)
}

// countOrUnrecorded renders a positive count, or says the manifest did not carry it
func countOrUnrecorded(n int) string {
	if n <= 0 {
		return "not recorded"
	}
	return itoa(n)
}

// countText renders a count with its unit, pluralized
func countText(n int, unit string) string {
	if n == 1 {
		return itoa(n) + " " + unit
	}
	return itoa(n) + " " + unit + "s"
}

// freqText renders a cpufreq kHz reading as GHz; empty when unknown
func freqText(khz int) string {
	if khz <= 0 {
		return ""
	}
	return ftoa(float64(khz)/1e6, 2) + " GHz"
}

// byteSizeText renders a byte count in the largest binary unit that keeps it >= 1;
// empty for 0, which is the "not recorded" value of every byte field here
func byteSizeText(b uint64) string {
	switch {
	case b == 0:
		return ""
	case b >= 1<<30:
		return ftoa(float64(b)/(1<<30), 1) + " GiB"
	case b >= 1<<20:
		return ftoa(float64(b)/(1<<20), 1) + " MiB"
	case b >= 1<<10:
		return ftoa(float64(b)/(1<<10), 1) + " KiB"
	default:
		return itoa(int(b)) + " B"
	}
}

// gogcText renders the effective GC percent: negative -> "off", 0 -> "" ("not recorded";
// the zero value of a pre-field manifest, not a real GOGC of 0)
func gogcText(pct int) string {
	switch {
	case pct < 0:
		return "off"
	case pct == 0:
		return ""
	default:
		return itoa(pct)
	}
}

// conntrackText renders the conntrack table occupancy - what a churn cell is read against
func conntrackText(k *KernelNet) string {
	if !k.ConntrackActive {
		return "not loaded"
	}
	if k.NfConntrackMax <= 0 {
		return itoa(k.NfConntrackCount) + " in use"
	}
	return itoa(k.NfConntrackCount) + " / " + itoa(k.NfConntrackMax) + " in use"
}

// conntrackTimeoutsText renders the TCP conntrack timeouts (how long a closed churn
// connection holds its table entry); empty when conntrack is not loaded
func conntrackTimeoutsText(k *KernelNet) string {
	if !k.ConntrackActive {
		return ""
	}
	var parts []string
	add := func(label string, secs int) {
		if secs > 0 {
			parts = append(parts, label+" "+itoa(secs)+"s")
		}
	}
	add("close", k.NfConntrackTCPTimeoutClose)
	add("time-wait", k.NfConntrackTCPTimeoutTimeWait)
	add("fin-wait", k.NfConntrackTCPTimeoutFinWait)
	return strings.Join(parts, " / ")
}

// projectGroups exposes the comparison groups (column order + bold scope) as GroupDefs.
// A group nobody in this run belongs to is dropped: it gets no summary column and needs
// no baseline.
func projectGroups(present map[string]bool) []GroupDef {
	out := make([]GroupDef, 0, len(comparisonGroups))
	for _, grp := range comparisonGroups {
		hasMember := false
		for _, m := range grp.members {
			if present[m] {
				hasMember = true
				break
			}
		}
		if !hasMember {
			continue
		}
		members := make([]string, len(grp.members))
		copy(members, grp.members)
		out = append(out, GroupDef{Label: grp.label, Members: members})
	}
	return out
}

// projectLibraries lists the libraries present in the run, in grouped column order,
// each tagged with the group label it belongs to ("" when ungrouped) and its color
// from the configured palette
func projectLibraries(present map[string]bool, colors map[string]string) []LibraryDef {
	out := make([]LibraryDef, 0, len(present))
	for _, key := range groupedLibs(present) {
		grp := ""
		if g, ok := groupOf(key); ok {
			grp = g.label
		}
		out = append(out, LibraryDef{Key: key, Label: libLabel(key), Group: grp, Color: libColor(key, colors), Family: libFamily(key)})
	}
	return out
}

// defaultLibColor is the fallback color for an unconfigured library; render_html's
// chart-scale fallback reads this same constant
const defaultLibColor = "#94a3b8"

// libColor is the single decision site for a library's color: a lookup in the configured
// palette (presets.yml `colors:`), stamped onto every LibraryDef so bars, swatches, and
// highlight agree. Colors need only be distinct within a panel, since charts split per group.
func libColor(key string, colors map[string]string) string {
	if c, ok := colors[key]; ok {
		return c
	}
	return defaultLibColor
}

// libFamily is the single decision site for a library's family key (the base name shared
// by its API variants), stamped onto every LibraryDef so a view can group variants the
// way the palette does (one hex per family)
func libFamily(key string) string {
	switch key {
	case "maws-engine", "maws-conn", "maws-stream":
		return "maws"
	case "maws-engine-klauspost", "maws-conn-klauspost", "maws-stream-klauspost":
		return "maws-klauspost"
	case "gorilla", "gorilla-stream":
		return "gorilla"
	case "coder", "coder-stream":
		return "coder"
	default:
		return key
	}
}

// projectWorkload builds one WorkloadView: headline metric, present columns, headline +
// supporting tables
func projectWorkload(wl string, subs []CellSummary) WorkloadView {
	h := headlineCatalog(wl)
	cols := groupedLibs(presentLibs(subs))
	rows, varying := buildRows(subs)
	notes := append([]string{}, workloadNotes(wl)...)
	notes = append(notes, accountingNotes(wl, subs)...)
	notes = append(notes, compressionNotes(subs)...)
	if varying["idle_tcp_keepalive"] {
		notes = append(notes, "Idle TCP keepalive policies differ. Overview curves are omitted; compare rows with the same recorded policy.")
	}

	headline := MetricDef{Metric: h.metric, Label: h.label, Unit: h.unit, LowerBetter: h.lowerBetter}
	wv := WorkloadView{
		MixedIdleTCPKeepAlive: varying["idle_tcp_keepalive"],
		Key:                   wl,
		Title:                 titleFor(wl),
		Headline:              headline,
		Columns:               cols,
		Caption:               workloadCaption(rows, varying),
		Tables:                []MetricTable{projectTable(headline, cols, rows, varying)},
		Notes:                 notes,
	}

	for _, mp := range supportingMetrics(wl) {
		// An all-non-present supporting metric emits nothing (suppresses the empty table)
		if !anyMetricPresent(rows, cols, mp.metric) {
			continue
		}
		md := MetricDef{Metric: mp.metric, Label: mp.label, LowerBetter: mp.lowerBetter}
		wv.Tables = append(wv.Tables, projectTable(md, cols, rows, varying))
	}
	return wv
}

// workloadCaption returns the fixed-params caption (axes held constant across every row,
// e.g. "random · raw"), empty for a single row
func workloadCaption(rows []rowEntry, varying map[string]bool) string {
	if len(rows) <= 1 {
		return ""
	}
	return fixedParamsCaption(rows, varying)
}

// projectTable builds one MetricTable for a single metric (rows and cells non-nil).
// Ranking is single-sourced: groupBests (per-group argbest + CI-overlap ties; a noisy sole
// leader gets no bold; groups bold independently) is threaded into every cell so IsBest is
// decided once. Plot is populated on every table under the projectCell eligibility gate.
func projectTable(md MetricDef, cols []string, rows []rowEntry, varying map[string]bool) MetricTable {
	t := MetricTable{Metric: md, Rows: make([]TableRow, 0, len(rows))}
	for _, r := range rows {
		best := groupBests(r, cols, md.Metric, md.LowerBetter)
		tr := TableRow{
			IdleTCPKeepAlive: r.cell.IdleTCPKeepAlive,
			Label:            rowLabel(r.cell, varying),
			Size:             r.cell.Size,
			SizeLabel:        sizeLabel(r.cell.Size),
			Conns:            r.cell.Conns,
			Cells:            make(map[string]Cell, len(cols)),
		}
		for _, lib := range cols {
			tr.Cells[lib] = projectCell(r, cols, lib, md.Metric, md.LowerBetter, best[lib])
		}
		t.Rows = append(t.Rows, tr)
	}
	t.Anchors = tableAnchors(t, cols, rows, md.Metric)
	t.FigureRows, t.UngroupedFigureRows = figureRows(t, cols)
	for _, lib := range cols {
		if _, ok := groupOf(lib); !ok {
			t.Ungrouped = true
			break
		}
	}
	return t
}

// figureRows counts, per group and for the ungrouped trailer, the rows whose columns print
// a measured figure. A group that prints none is in no notation at all, so a caption must
// not name it as either multiples or absolutes; a group that prints some needs the total to
// state a fallback count out of.
func figureRows(t MetricTable, cols []string) (map[string]int, int) {
	var byGroup map[string]int
	for _, grp := range comparisonGroups {
		members := groupMembers(grp, cols)
		if len(members) == 0 {
			continue
		}
		n := 0
		for _, tr := range t.Rows {
			if rowShowsFigure(tr, members) {
				n++
			}
		}
		if byGroup == nil {
			byGroup = make(map[string]int, len(comparisonGroups))
		}
		byGroup[grp.label] = n
	}
	var loose []string
	for _, lib := range cols {
		if _, ok := groupOf(lib); !ok {
			loose = append(loose, lib)
		}
	}
	ungrouped := 0
	for _, tr := range t.Rows {
		if rowShowsFigure(tr, loose) {
			ungrouped++
		}
	}
	return byGroup, ungrouped
}

// tableAnchors decides, once, how a table reads against each candidate baseline: what a
// view should say about the notation, and whether the anchor itself is noisy. Deciding
// it here rather than in each view keeps the caption from ever claiming a notation the
// projected cells do not use.
//
// The decision is per row, because that is the granularity a baseline fails at: when a
// row's baseline cannot anchor, the whole group falls back for that row, and Fallback
// counts the rows a view has to disclose. It is not the granularity the notation is
// decided at - a cell whose own figure this report will not divide (bimodal, below the
// floor, under-load) keeps its absolute inside an anchored row - so no view may state the
// notation per row. The per-cell rule is that a multiple starts with "x", and the legend
// carries it.
func tableAnchors(t MetricTable, cols []string, rows []rowEntry, metric string) map[string]TableAnchor {
	var out map[string]TableAnchor
	for _, grp := range comparisonGroups {
		members := groupMembers(grp, cols)
		if len(members) == 0 {
			continue
		}
		for _, base := range members {
			var a TableAnchor
			anchoredSomewhere := false
			var fallback []rowEntry
			for i, tr := range t.Rows {
				baseAnchored, dividedHere := false, false
				for _, lib := range members {
					if _, ok := tr.Cells[lib].Rel[base]; !ok {
						continue
					}
					if lib == base {
						baseAnchored = true
						continue
					}
					dividedHere = true
					a.Anchored = true
				}
				// The anchor's spread only reaches a reader through a multiple that was
				// divided by it, so only such a row can back the caption's noise sentence,
				// and only those rows it was noisy in carry it. Scanning every row the
				// baseline appears in would claim its spread reaches multiples that were
				// never divided by a noisy cell; counting only whether it happened at all
				// would state one noisy row as if it were every row.
				if dividedHere {
					a.AnchorRows++
					if i < len(rows) && rankNoisy(rows[i].byLib[base], metric) {
						a.NoisyRows++
					}
				}
				// Only a row that actually prints a figure falls back: a row whose whole
				// group reads "-" or "✗ skip" carries nothing a reader could take for a
				// multiple, so it belongs in neither the fallback count nor the total that
				// count is stated out of (t.FigureRows)
				shows := i < len(rows) && rowShowsFigure(tr, members)
				if baseAnchored {
					anchoredSomewhere = true
					continue
				}
				if shows {
					fallback = append(fallback, rows[i])
				}
			}
			a.SoleBase = anchoredSomewhere && !a.Anchored
			switch {
			case !anchoredSomewhere:
				// Nothing anchored at all: one reason covers the whole table, and a
				// per-row count would only repeat "every row"
				a.Reason = anchorFailure(fallback, base, metric, true)
			case len(fallback) > 0:
				a.Fallback = len(fallback)
				a.FallbackReason = anchorFailure(fallback, base, metric, false)
			}
			if out == nil {
				out = make(map[string]TableAnchor, len(cols))
			}
			out[base] = a
		}
	}
	return out
}

// rowShowsFigure reports whether any of the given libraries prints a measured figure in
// this row: a value, a bimodal mode pair, or an under-load figure. A cell that prints its
// own annotation instead ("-", a skip, a saturation) shows no number, so it can never be
// mistaken for a multiple.
func rowShowsFigure(tr TableRow, libs []string) bool {
	for _, lib := range libs {
		c, ok := tr.Cells[lib]
		if !ok || !c.Present {
			continue
		}
		if c.Value != nil || c.Modes != nil {
			return true
		}
		for _, f := range c.Flags {
			if f == "under_load" {
				return true
			}
		}
	}
	return false
}

// anchorFailure explains, in the reader's terms, why a baseline anchored nothing in the
// given rows. The reasons are the refusals in relBaseValue, stated as what the reader
// would see in that column rather than as an internal rule. They carry no locus of their
// own so a caption can attach them to a whole table or to the rows that fell back; only
// "absent" needs the distinction, since a baseline missing from some rows still ran the
// table.
//
// A set of rows can hold more than one cause, and then every one of them is named with the
// rows it accounts for. Naming the most specific and stopping there puts a sentence over
// rows that visibly contradict it: a caption blaming a figure that rounds to nothing, above
// a row where the same table prints that baseline as a plain under-load figure.
func anchorFailure(rows []rowEntry, base, metric string, wholeTable bool) string {
	saw := map[string]int{}
	for _, r := range rows {
		s, present := r.byLib[base]
		if !present {
			saw["absent"]++
			continue
		}
		v, bound, ok := rankValue(s, metric)
		switch {
		case s.Status == "client_bound":
			// A bound figure or an under-load-only one: the generator set it either way,
			// and neither is a value to divide by
			if bound {
				saw["bound"]++
			} else {
				saw["underload"]++
			}
		case !ok:
			saw["unmeasured"]++
		case v <= 0:
			saw["zero"]++
		default:
			su, has := metricSummary(s, metric)
			switch {
			case has && su.Bimodal:
				saw["bimodal"]++
			case has && belowMeasurementFloor(s, metric, su):
				saw["floor"]++
			case belowStatedResolution(metric, v):
				saw["roundzero"]++
			default:
				saw["unmeasured"]++
			}
		}
	}
	// Most specific first, so a mixture reads in the order the rest of the report ranks
	// these refusals in
	var causes []string
	for _, k := range []string{"zero", "roundzero", "bimodal", "floor", "bound", "underload", "unmeasured", "absent"} {
		if saw[k] > 0 {
			causes = append(causes, k)
		}
	}
	switch len(causes) {
	case 0:
		return "produced no value"
	case 1:
		if causes[0] == "absent" {
			// The one cause that reads differently alone: a baseline missing from every row
			// of a table did not run the table, one missing from some of them did not run
			// those rows
			if wholeTable {
				return "did not run this table"
			}
			return "did not run those rows"
		}
		return anchorReasonPhrase(causes[0])
	}
	clauses := make([]string, 0, len(causes))
	for _, k := range causes {
		if k == "absent" {
			clauses = append(clauses, "did not run "+countOf(saw[k], "row"))
			continue
		}
		clauses = append(clauses, anchorReasonPhrase(k)+" in "+countOf(saw[k], "row"))
	}
	return joinAnd(clauses)
}

// anchorReasonPhrase names one cause a baseline could not anchor, as a predicate about the
// baseline so a caption can put its name in front of it and a mixture can carry several
func anchorReasonPhrase(cause string) string {
	switch cause {
	case "zero":
		return "measures 0"
	case "roundzero":
		return "rounds to nothing at its column's ordinary precision"
	case "bimodal":
		return "is bimodal"
	case "floor":
		return "is below the measurement floor"
	case "bound":
		return "is load-limited with a one-sided bound"
	case "underload":
		return "is load-limited with an under-load figure"
	default:
		return "produced no value"
	}
}

// countOf renders a count with its noun ("1 row", "3 rows")
func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return itoa(n) + " " + noun + "s"
}

// joinAnd lists clauses the way a sentence does: the last one after "and"
func joinAnd(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// projectCell builds one Cell for a (row, library, metric) from the shared ranking core:
//   - IsBest: from groupBests, the sole source of bold; a bimodal/supporting winner may be
//     IsBest without a Plot. Flags carries the typed honesty markers for the client.
//   - Value: raw ranking median, nil for bimodal and non-rankable (skip/fail/under-load/
//     saturated). Bound: the sound one-sided tag from rankValue.
//   - Plot: non-nil only for a chart-eligible cell (OK clean median or sound bound); nil
//     for bimodal, under-load, saturated, and below-floor cells even when still shown.
//   - Rel: the same value as a multiple of every candidate baseline of the cell's group,
//     on the same eligibility as Value (a bimodal or floored cell offers no ratio).
//
// rankValue/metricSummary tolerate nil Metrics maps (no panic).
func projectCell(r rowEntry, cols []string, lib, metric string, lowerBetter, best bool) Cell {
	s, present := r.byLib[lib]
	if !present {
		return Cell{Lib: lib, Present: false, Core: "-"}
	}

	c := Cell{Lib: lib, Present: true, IsBest: best, Status: nonOKStatus(s.Status), Reason: s.Reason}

	v, bound, ok := rankValue(s, metric)
	if !ok {
		// Not rankable (skip/fail/saturated, or client-bound under-load): no value, no plot.
		// Flag the two ranking-relevant shapes so the client can style them like the tags.
		if s.Status == "server_saturated" {
			c.Flags = append(c.Flags, "saturated")
			c.Core = annotate(s.Status, s.Reason)
			return c
		}
		if s.Status == "client_bound" {
			// A client-bound under-load median is optimistic: tagged "(under-load)", never
			// ranked or plotted
			if ul, has := s.UnderLoadMetrics[metric]; has {
				c.Flags = append(c.Flags, "under_load")
				core, suffix, modes := summaryCellParts(s, metric, ul, ul.Median, "")
				c.Core = core
				c.Suffix = " (under-load)" + suffix
				c.Modes = modes
				return c
			}
		}
		// skip / fail / absent-under-load client_bound: annotate() is the whole cell
		c.Core = annotate(s.Status, s.Reason)
		return c
	}

	su, haveSU := metricSummary(s, metric)
	if haveSU && su.Bimodal {
		// A bimodal cell carries Modes (Value/Plot nil) yet may be IsBest; a client-bound
		// bimodal still tags the mode-pair core (floor)/(ceiling)
		c.Bound = boundTag(bound, lowerBetter)
		core, suffix, modes := summaryCellParts(s, metric, su, v, boundText(c.Bound))
		_ = core // a bimodal cell's Core is unused (Modes carries the mode pair)
		c.Modes = modes
		c.Suffix = suffix
		c.Flags = append(c.Flags, "bimodal")
		if su.Noisy {
			c.Flags = append(c.Flags, "noisy")
		}
		return c
	}

	// A sound rankable value. Value is a pointer so a legitimate 0 differs from "no value".
	val := v
	c.Value = &val
	c.Bound = boundTag(bound, lowerBetter)
	if haveSU && su.Noisy {
		c.Flags = append(c.Flags, "noisy")
	}
	// Core is bold-eligible (value + bound tag); Suffix (CI, eff-n, noisy) is never bold
	if !haveSU {
		// A value but no backing summary (a bound metric): emit formatMetric(v)+tag bare
		c.Core = formatMetric(metric, v) + boundText(c.Bound)
	} else {
		core, suffix, _ := summaryCellParts(s, metric, su, v, boundText(c.Bound))
		c.Core = core
		c.Suffix = suffix
	}

	// A floored cell reads ≈0: its median is harness noise, so it anchors no ratio and
	// draws no bar (a bar would overstate precision)
	if haveSU && belowMeasurementFloor(s, metric, su) {
		return c
	}
	c.Rel = relTexts(r, lib, metric, v, boundText(c.Bound), cols)

	// Chart eligibility: an OK clean median or sound bound gets Plot (CI from trustInterval;
	// a bound draws a capped marker). NoRatio carries ratioBlocker's verdict on the plotted
	// figure, so a client-side ratio refuses the same operands the Results percent does.
	lo, hi := trustInterval(su, v)
	c.Plot = &PlotPoint{Value: v, CILo: lo, CIHi: hi, Bound: c.Bound, NoRatio: ratioBlocker(s, metric) != ""}
	return c
}

// summaryCellParts splits a cell's text into a bold-eligible Core (formatMetric+tag, or the
// mode pair+tag) and a never-bold Suffix (CI, eff-n, ⚠noisy, bimodal marker) - the single
// source of that boundary for the table path. For a bimodal cell Core is "" and Modes carries
// the two mode texts, counts, and n-note.
func summaryCellParts(s CellSummary, metric string, su stat.Summary, median float64, tag string) (core, suffix string, modes *Bimodal) {
	total := repsAttempted(s)
	if su.Bimodal {
		// Each mode is floored on its own so a mode within control-plane overhead reads ≈0
		hi := modeText(s, metric, su.ModeHi)
		lo := modeText(s, metric, su.ModeLo)
		nNote := ""
		if nModes := su.ModeHiN + su.ModeLoN; nModes < total {
			nNote = fmt.Sprintf(" [n=%d/%d]", nModes, total)
		}
		modes = &Bimodal{
			HiText: hi, LoText: lo,
			HiN: su.ModeHiN, LoN: su.ModeLoN,
			NNote: nNote,
			HiVal: su.ModeHi, LoVal: su.ModeLo,
		}
		_ = tag // the tag belongs to the view-appended mode-pair Core, not this Suffix
		suffix = fmt.Sprintf(" ⚠bimodal (%d+%d reps)", su.ModeHiN, su.ModeLoN) + nNote
		return "", suffix, modes
	}
	// Below the control-plane floor the median is harness noise: Core reads ≈0, ±/⚠noisy
	// suppressed, only the drop note survives
	if belowMeasurementFloor(s, metric, su) {
		return flooredMetricText(metric) + tag, effNote(su, total), nil
	}
	core = formatMetric(metric, median) + tag
	suffix = ciSuffix(su) + effNote(su, total)
	if su.Noisy {
		suffix += " ⚠noisy"
	}
	return core, suffix, nil
}

// projectGlanceRows builds the at-a-glance rows for one workload: one row per param
// combination and, per group, one summary cell per candidate baseline. A separate path
// from the table one, reusing the same helpers (rankValue, ratioBlocker, groupBests) so
// the two never diverge.
func projectGlanceRows(wl string, subs []CellSummary, bases map[string]string) []GlanceRow {
	g := glanceCatalog(wl)
	// The glance metric may differ from the headline
	md := MetricDef{Metric: g.metric, LowerBetter: g.lowerBetter}
	cols := groupedLibs(presentLibs(subs))
	rows, varying := buildRows(subs)

	out := make([]GlanceRow, 0, len(rows))
	for _, r := range rows {
		gr := GlanceRow{
			Workload: wl,
			Title:    titleFor(wl),
			Params:   rowLabel(r.cell, varying),
			Metric:   md,
			Cells:    make(map[string]GlanceCells, len(comparisonGroups)),
		}
		for _, grp := range comparisonGroups {
			// A group with no present member has no column, so it carries no cells
			if len(groupMembers(grp, cols)) == 0 {
				continue
			}
			gr.Cells[grp.label] = projectGlanceCells(r, cols, grp, md, bases[grp.label])
		}
		out = append(out, gr)
	}
	return out
}

// projectGlanceCells builds one group's summary cells: the configured baseline plus
// every other present member as a candidate, so a view can switch reference points
// without recomputing a percent
func projectGlanceCells(r rowEntry, cols []string, grp libGroup, md MetricDef, base string) GlanceCells {
	gc := GlanceCells{Base: base}
	for _, lib := range groupMembers(grp, cols) {
		if gc.ByBase == nil {
			gc.ByBase = make(map[string]Cell, len(grp.members))
		}
		gc.ByBase[lib] = projectGlanceCell(r, cols, grp, md, lib)
	}
	return gc
}

// groupMembers returns a group's members present in cols, in group order
func groupMembers(grp libGroup, cols []string) []string {
	present := make(map[string]bool, len(cols))
	for _, l := range cols {
		present[l] = true
	}
	var members []string
	for _, l := range grp.members {
		if present[l] {
			members = append(members, l)
		}
	}
	return members
}

// projectGlanceCell states the baseline's signed gap against glanceRival's selection.
// Missing, failed and client-bound baselines retain their distinct annotations.
// Both operands pass ratioBlocker. Interval overlap yields a tie, noise is disclosed,
// and a bound rival qualifies either verdict with "or worse".
// With no rival, disclose unrankable measured entrants through noRivalSuffix.
// Verdict cells carry no absolute Value, IsBest or Plot.
func projectGlanceCell(r rowEntry, cols []string, grp libGroup, md MetricDef, base string) Cell {
	members := groupMembers(grp, cols)
	metric, lowerBetter := md.Metric, md.LowerBetter

	s, present := r.byLib[base]
	if base == "" || !present {
		return Cell{Present: false, Core: "-"}
	}
	val, _, ok := rankValue(s, metric)
	switch {
	case s.Status == "client_bound":
		// Whether the row left a sound bound or only an under-load figure, the load
		// generator set it, so there is no measured value to state a gap from
		return Cell{Present: false, Core: "load-limited"}
	case !ok:
		// skip / fail / saturated / metric never produced: say which, do not claim the
		// load generator gave out
		return Cell{Present: false, Core: annotate(s.Status, s.Reason)}
	}

	// No Value and no IsBest: this cell states a gap, not a value, and no view bolds
	// the summary. Carrying either would be payload nothing reads, multiplied by every
	// candidate baseline.
	c := Cell{
		Lib:     base,
		Present: true,
		Status:  nonOKStatus(s.Status),
		Reason:  s.Reason,
	}

	if su, has := metricSummary(s, metric); has {
		if su.Bimodal {
			// Flagged, but not returned on: a bimodal baseline is one of the figures
			// ratioBlocker refuses, and it says so in the one form every blocked
			// baseline uses rather than in a token of its own
			c.Flags = append(c.Flags, "bimodal")
		}
		if su.Noisy {
			c.Flags = append(c.Flags, "noisy")
		}
	}

	// The baseline's own figure has to be one a ratio can be stated from. When it is not,
	// the cell says what stands in the way: the table one section below refuses that same
	// figure as a denominator, so a percent off it here would be the report dividing by a
	// number it declines to divide by.
	if why := ratioBlocker(s, metric); why != "" {
		c.Suffix = soleNoiseSuffix(r, base, metric) + " (no gap: " + why + ")"
		return c
	}
	target, targetVal, targetBound, hasTarget := glanceRival(r, cols, members, base, metric, lowerBetter)
	if !hasTarget {
		// Keep the baseline's noise marker and identify measured rivals excluded
		// from ranking, so the label does not imply that only the baseline ran
		c.Suffix = soleNoiseSuffix(r, base, metric) + noRivalSuffix(r, members, base, metric)
		return c
	}
	// The rival is ranked, but its figure may be one no ratio can be stated against: name it
	// with what stands in the way rather than dividing into it. Naming the member the bold ranks
	// first and refusing the percent is what keeps the cell from quietly comparing the baseline
	// against a library the table below ranks behind that member.
	if why := ratioBlocker(r.byLib[target], metric); why != "" {
		// The marker stays the subject's own, as on a cell with no rival at all: there is no
		// percent for a two-sided ⚠ to qualify, and the rival's condition is named in the
		// parentheses anyway
		c.Suffix = soleNoiseSuffix(r, base, metric) + " (" + libLabel(target) + ", " + why + ")"
		return c
	}
	pct, pctOK := marginPct(val, targetVal, lowerBetter)
	if !pctOK {
		// Unreachable: ratioBlocker passed both operands, so both are positive. Kept so a
		// future rule change cannot turn a missing ratio into a printed one.
		c.Suffix = soleNoiseSuffix(r, base, metric) + noRivalSuffix(r, members, base, metric)
		return c
	}
	// Overlapping intervals are a statistical tie; a percent there would overclaim. The
	// intervals and the test are the ones that decide the bold in the table below, so the
	// two sections cannot state a tie and a sole winner about the same pair.
	bLo, bHi, bok := rankBounds(r.byLib[base], metric, lowerBetter)
	tLo, tHi, tok := rankBounds(r.byLib[target], metric, lowerBetter)
	tie := bok && tok && intervalsOverlap(bLo, bHi, tLo, tHi)
	switch {
	case targetBound != "":
		// The rival's truth can only be better than the figure it was measured at, so
		// whatever this cell states, the baseline's real standing is that or worse. A
		// plain ~tie would claim a parity the bound already contradicts.
		c.Core = pctText(pct) + " or worse"
		if tie {
			c.Core = "~tie or worse"
		}
	case tie:
		c.Core = "~tie"
	default:
		c.Core = pctText(pct)
	}
	warn := " "
	if rankNoisy(r.byLib[base], metric) || rankNoisy(r.byLib[target], metric) {
		warn = "⚠ "
	}
	tag := ""
	if targetBound != "" {
		tag = ", " + targetBound
	}
	c.Suffix = warn + "(" + libLabel(target) + tag + ")"
	return c
}

// soleNoiseSuffix is the marker a cell with no stated gap still carries: the baseline's own
// noise, which the compact ⚠ of a compared cell would otherwise carry. It is suppressed
// exactly where the table suppresses it - below the measurement floor the figure is
// control-plane noise and its spread says nothing about the library, so a cell that reads
// clean there must not read noisy here.
func soleNoiseSuffix(r rowEntry, base, metric string) string {
	s := r.byLib[base]
	if su, has := metricSummary(s, metric); has && belowMeasurementFloor(s, metric, su) {
		return ""
	}
	if rankNoisy(s, metric) {
		return " ⚠noisy"
	}
	return ""
}

// noRivalSuffix marks client-bound rivals with under-load measurements.
// Rankable rivals are selected by glanceRival before this helper is called.
func noRivalSuffix(r rowEntry, members []string, base, metric string) string {
	for _, lib := range members {
		if lib == base {
			continue
		}
		s, present := r.byLib[lib]
		if !present {
			continue
		}
		if _, has := s.UnderLoadMetrics[metric]; has && s.Status == "client_bound" {
			return " (no comparable rival)"
		}
	}
	return ""
}

// glanceRival prefers members sharing the baseline's groupBests bold, then picks
// the best median among those candidates. Otherwise it picks the best other member:
// the runner-up if the baseline leads, or the leader if it does not.
// Measured values and sound bounds rank together. projectGlanceCell applies
// ratioBlocker and qualifies a bound rival's verdict with "or worse".
func glanceRival(r rowEntry, cols, members []string, base, metric string, lowerBetter bool) (lib string, val float64, bound string, ok bool) {
	level := levelWithBase(r, cols, members, base, metric, lowerBetter)
	best, bestVal, bestBound := "", 0.0, false
	for _, m := range members {
		if m == base {
			continue
		}
		if len(level) > 0 && !level[m] {
			continue
		}
		s, present := r.byLib[m]
		if !present {
			continue
		}
		v, bnd, rankable := rankValue(s, metric)
		if !rankable {
			continue
		}
		if best == "" || better(v, bestVal, lowerBetter) {
			best, bestVal, bestBound = m, v, bnd
		}
	}
	if best == "" {
		return "", 0, "", false
	}
	return best, bestVal, boundTag(bestBound, lowerBetter), true
}

// levelWithBase returns the members that share the baseline's bold in the table below - the
// ones this row's own bold declares indistinguishable from it. Empty when the baseline is not
// bolded, or when its bold is not shared, which is the ordinary case
func levelWithBase(r rowEntry, cols, members []string, base, metric string, lowerBetter bool) map[string]bool {
	bold := groupBests(r, cols, metric, lowerBetter)
	if !bold[base] {
		return nil
	}
	level := map[string]bool{}
	for _, m := range members {
		if m != base && bold[m] {
			level[m] = true
		}
	}
	return level
}

// boundText renders a typed bound tag ("floor"/"ceiling") as the display suffix a cell
// core carries (" (floor)"/" (ceiling)"); "" for no bound
func boundText(bound string) string {
	switch bound {
	case "floor":
		return " (floor)"
	case "ceiling":
		return " (ceiling)"
	default:
		return ""
	}
}

// projectFootnotes builds the FootnotesBlock: the fixed methodology caveats (always
// present) plus the deduplicated disclosed asymmetries across every summary
func projectFootnotes(summaries []CellSummary) FootnotesBlock {
	seen := map[string]bool{}
	asym := []string{}
	for _, s := range summaries {
		for _, disclosure := range []string{compressionDisclosure(s.Cell), idleTransportDisclosure(s.Cell)} {
			if disclosure != "" && !seen[disclosure] {
				seen[disclosure] = true
				asym = append(asym, disclosure)
			}
		}
		for _, a := range s.Asymmetry {
			if !seen[a] {
				seen[a] = true
				asym = append(asym, a)
			}
		}
	}
	sort.Strings(asym)
	return FootnotesBlock{Caveats: methodologyCaveats(), Asymmetries: asym}
}

// methodologyCaveats returns the always-present methodology caveats: the single source both
// renderers fold, so one caveat cannot say two things. They carry the same inline Markdown
// chrome the legend does - report.md prints it, the client renders it as nodes.
//
// The callback list is folded from libDelivery rather than typed out, so a provider added to
// the catalog cannot quietly fall out of it. The pull side is deliberately not enumerated as
// one behaviour: what a pull-based adapter costs per message is its read path's, and the
// three paths in this catalog differ (a fresh message per read, a caller-supplied buffer,
// a stream copied through the library's own buffers).
func methodologyCaveats() []string {
	return []string{
		"Callback-delivery libraries (" + strings.Join(libsDelivering(deliveryCallback), ", ") +
			") hand the server code a read buffer they reuse across messages, which favours them on " +
			"server b/op and allocs/op. What a pull-based library costs there follows its read path " +
			"rather than its group - a freshly allocated message per read, a caller-supplied buffer, " +
			"or a stream copied through the library's own. Callback delivery is not how this report " +
			"groups: gws hands messages to a callback but still blocks one goroutine per connection, " +
			"so it ranks with the goroutine per conn peers.",
		"Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. " +
			"It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. " +
			"End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; " +
			"more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules " +
			"and invalid or duplicate echoes cannot supply ranked measurements.",
	}
}

// projectLegend returns the reading-legend entries - the single source both render_md and
// the client fold, so the two legends never drift. Notation/Meaning carry the md chrome
// (**...**, backticks, "\|"); the client renders each as plain text.
//
// A run the facts say prints no multiple and has no Results overview gets neither notation
// explained: a legend row for a notation the report does not use is a promise of figures a
// reader will then look for, two lines above the report's own note saying it has none.
func projectLegend(f legendFacts) []LegendEntry {
	// Two entries carry a clause about the Results overview, which a run with no grouped
	// library does not have
	tiedGap, loadLimitedGlance := " - there is no trustworthy winner to crown.", ""
	if f.results {
		tiedGap = " - there is no trustworthy winner to crown, and the Results row above may " +
			"still state that pair's gap, marked ⚠."
		// The figure is printed and a sound bound is still ranked: what is missing is a
		// point to measure a gap from, not a value
		loadLimitedGlance = " In the Results overview, `load-limited` is a baseline whose row the load " +
			"generator limited: whatever the table shows for it, there is no point to state a gap from."
	}
	var out []LegendEntry
	bold := []LegendEntry{
		{Notation: "**bold**", Meaning: "The best value in each group. Two or more cells share the bold " +
			"when their confidence intervals overlap (a statistical tie). When the leading value is " +
			"⚠noisy or ⚠bimodal and no contender's interval is statistically tied with it, the group " +
			"shows no bold at all" + tiedGap + " A single bold cell " +
			"therefore has an interval disjoint from every contender's, decided on the unrounded " +
			"values rather than the printed strings."},
	}
	multiples := []LegendEntry{
		{Notation: "`x1.30`", Meaning: "A value as a multiple of its group's baseline library in the same " +
			"row; the baseline reads `x1.00` and the direction comes from the table caption, so on a " +
			"lower-is-better metric `x1.30` is 30% worse. Each group is normalised against its own " +
			"baseline, so multiples from two groups are not comparable. A figure without an `x` is an " +
			"absolute, kept where this report would not divide: a column whose group has no baseline, or " +
			"a cell whose own figure cannot back a ratio. The `±` beside a multiple is that cell's " +
			"own interval scaled by the same constant, so it leaves out the baseline's spread and is " +
			"narrower than the true interval of the ratio; beside the baseline's own `x1.00` it is that " +
			"spread, shown rather than hidden. `--values absolute` (or the values control in `report.html`) shows " +
			"the raw figures, widening a column's ordinary precision to at least four significant digits " +
			"so a multiple can be divided back out of them, to within its last digit."},
	}
	results := []LegendEntry{
		{Notation: "`+30%` / `-18%` / `~tie`", Meaning: "In the Results overview, the gap between the group's " +
			"baseline and the rival named in parentheses - the leader when the baseline does not lead, a " +
			"member the table below bolds beside it when there is one, and its runner-up otherwise. " +
			"`+30%` means the baseline is 30% better (faster, leaner) than " +
			"that rival and `-30%` that the rival is 30% better than the baseline, on a scale unbounded in " +
			"both directions - `-150%` means the rival is 2.5x as good. `~tie` replaces the figure when the " +
			"two intervals overlap, `⚠` marks either side as noisy, and `or worse` marks a rival that is " +
			"itself load-limited, whose true value can only be better than the figure it was measured at. " +
			"Where either side's figure is not one this report divides by, the cell states what stands in " +
			"the way instead of a percent - `(gorilla, bimodal)` for the rival, `(no gap: ...)` for the " +
			"baseline. A cell that is just a library name had no rival produce a figure to state a gap " +
			"against; `(no comparable rival)` says one did produce a figure that no view ranks."},
	}
	rest := []LegendEntry{
		{Notation: "`±x%` / `(range)`", Meaning: "`±x%` is the median-CI half-width as a % of that cell's own " +
			"median, over the kept reps only, and reads the same beside an absolute or a multiple. " +
			"`(range)` marks the small-n order-statistic CI - simply the min-max of " +
			"kept reps (93.75% coverage at n=5 when nothing was dropped, less at smaller n); plain `±x%` " +
			"is a bootstrap 95% CI (n>5)."},
		{Notation: "`⚠noisy`", Meaning: "A high-variance cell (pre-filter CV, filtered outliers, or bimodality)."},
		{Notation: "`[k/n reps filtered]` / `[n=k/n]`", Meaning: "Effective sample count: the outlier filter set aside " +
			"some reps (routine variance control), or some reps did not finish OK; the ± there covers only the kept " +
			"reps, while the bold is decided on an interval widened back to the pre-filter range."},
		{Notation: "`hi \\| lo ⚠bimodal (a+b reps)`", Meaning: "Both cluster medians of a bimodal cell with the " +
			"rep count per mode; a single median there would be a mixture statistic that can sit between " +
			"the modes."},
		{Notation: "`≈0 B` / `≈0`", Meaning: "A per-op allocation below the harness measurement floor " +
			"(control-plane overhead inside the window); ±/⚠noisy are suppressed there."},
		{Notation: "`✗ skip (why)` / `✗ fail (why)`", Meaning: "The cell produced no usable measurement: `skip` never " +
			"ran it (a capability the library lacks, or a run budget), `fail` ran it and errored or completed with unusable data."},
		{Notation: "`▲ server_saturated`", Meaning: "A cell whose every rep tripped the server-saturation gate: " +
			"its percentiles measure server queue depth, not library latency, so no value is shown or ranked."},
		{Notation: "`(floor)` / `(ceiling)` / `(under-load)` / `~ client_bound` / `load-limited`",
			Meaning: "The load generator, not the server, set what this cell measured. `(floor)` and " +
				"`(ceiling)` are sound one-sided bounds - the true value is no worse than shown - and are " +
				"still ranked; `(under-load)` is a figure the under-loaded generator flattered (a systematic " +
				"bias, not run-to-run uncertainty), shown for transparency and excluded from ranking; " +
				"`~ client_bound` produced no figure at all." + loadLimitedGlance},
		{Notation: "`-`", Meaning: "The library did not run that cell."},
	}
	if f.bold {
		out = append(out, bold...)
	}
	if f.multiples {
		out = append(out, multiples...)
	}
	if f.results {
		out = append(out, results...)
	}
	return append(out, rest...)
}

// groupByWorkload buckets summaries by workload key, preserving input order within
// each bucket (input is already sorted by aggregate())
func groupByWorkload(summaries []CellSummary) map[string][]CellSummary {
	byWorkload := map[string][]CellSummary{}
	for _, s := range summaries {
		byWorkload[s.Cell.Workload] = append(byWorkload[s.Cell.Workload], s)
	}
	return byWorkload
}

// orderedWorkloads returns the present workloads in report order: workloadOrder first, then
// extras sorted. Mirrors writeReportMD's emit order.
func orderedWorkloads(byWorkload map[string][]CellSummary) []string {
	var out []string
	seen := map[string]bool{}
	for _, wl := range workloadOrder {
		if _, ok := byWorkload[wl]; ok && !seen[wl] {
			seen[wl] = true
			out = append(out, wl)
		}
	}
	var extra []string
	for wl := range byWorkload {
		if !seen[wl] {
			extra = append(extra, wl)
		}
	}
	sort.Strings(extra)
	return append(out, extra...)
}

// boundTag maps rankValue's bound flag to a display tag by direction: lower-is-better ->
// ceiling, higher-is-better -> floor (direction threaded from the caller, one source)
func boundTag(bound, lowerBetter bool) string {
	if !bound {
		return ""
	}
	if lowerBetter {
		return "ceiling"
	}
	return "floor"
}

// nonOKStatus returns the cell status only when it is not "ok" (so an OK cell's
// Status field stays "" - the model convention that "" means ok)
func nonOKStatus(status string) string {
	if status == "ok" {
		return ""
	}
	return status
}
