package report

import (
	"fmt"
	"strings"
)

// RenderMarkdown folds the presentation-neutral Model into the Markdown report. It makes no
// ranking, tie, bound, or chart decisions and never imports the stat layer - every honesty
// decision was already made by Project. This renderer only lays those values out, applying
// "**...**" bold to a cell's Core exactly when IsBest and the " \|" escape to the bimodal
// mode separator.
func RenderMarkdown(m Model) []byte {
	var b strings.Builder
	view := mdView{baselines: m.Baselines, absolute: m.Absolute}
	b.WriteString("# maws-bench report\n\n")
	mdEnvHeader(&b, m.Env)
	mdPreset(&b, m.Preset)
	mdOverview(&b, m)
	mdAtAGlance(&b, m.Glance, m.Groups, m.GlanceCaption, m.GlanceNote)
	for _, wv := range m.Workloads {
		mdWorkload(&b, wv, view)
	}
	mdFootnotes(&b, m.Footnotes)
	return []byte(b.String())
}

// mdView is the value notation the fold renders in: the per-group baselines and
// whether cells show absolutes instead of multiples of them
type mdView struct {
	baselines map[string]string
	absolute  bool
}

// baseOf returns the baseline a library's cells are read against, "" when its group
// has none (an ungrouped library never has one)
func (v mdView) baseOf(lib string) string {
	grp, ok := groupOf(lib)
	if !ok {
		return ""
	}
	return v.baselines[grp.label]
}

// mdEnvHeader renders the environment manifest as a Markdown table, or a note when the run
// carried no env.json. Its rows and order mirror envRows() in assets/report.js - the two
// tables are one manifest seen twice and must not drift.
func mdEnvHeader(b *strings.Builder, e EnvBlock) {
	if !e.HaveEnv {
		b.WriteString("_env.json not found - environment manifest unavailable._\n\n")
		return
	}
	b.WriteString("| field | value |\n|---|---|\n")
	fmt.Fprintf(b, "| host | %s/%s", e.GOOS, e.GOARCH)
	if e.Kernel != "" {
		fmt.Fprintf(b, " (kernel %s)", e.Kernel)
	}
	b.WriteString(" |\n")
	mdEnvRow(b, "os", e.OSName)
	mdEnvRow(b, "go", e.GoVersion)
	mdEnvRow(b, "preset", e.Preset)
	mdEnvRow(b, "cpu", e.CPUModel)
	mdEnvRow(b, "cpu topology", e.CPUTopology)
	mdEnvRow(b, "cpu max freq", e.CPUMaxFreq)
	mdEnvRow(b, "cpu governor", e.CPUGovernor)
	mdEnvRow(b, "cpus / GOMAXPROCS", e.CPUCounts)
	mdEnvRow(b, "memory", e.MemTotal)
	mdEnvRow(b, "transparent hugepages", e.THP)
	mdEnvRow(b, "GOGC", e.GOGC)
	mdEnvRow(b, "GOMEMLIMIT", e.GOMEMLIMIT)
	if e.FDLimit > 0 {
		fmt.Fprintf(b, "| fd limit | %d |\n", e.FDLimit)
	}
	if e.Somaxconn > 0 {
		fmt.Fprintf(b, "| somaxconn | %d |\n", e.Somaxconn)
	}
	if e.NetdevMaxBacklog > 0 {
		fmt.Fprintf(b, "| netdev_max_backlog | %d |\n", e.NetdevMaxBacklog)
	}
	mdEnvRow(b, "conntrack", e.Conntrack)
	mdEnvRow(b, "conntrack timeouts", e.ConntrackTimeouts)
	mdEnvRow(b, "ephemeral ports", e.PortRange)
	if len(e.LibVersions) > 0 {
		var parts []string
		for _, k := range sortedStrKeys(e.LibVersions) {
			parts = append(parts, k+" "+e.LibVersions[k])
		}
		fmt.Fprintf(b, "| lib versions | %s |\n", strings.Join(parts, ", "))
	}
	mdEnvRow(b, "generated", e.Timestamp)
	mdEnvRow(b, "harness git sha", e.GitSHA)
	for _, module := range sortedStrKeys(e.LocalSources) {
		mdEnvRow(b, "source "+module, e.LocalSources[module])
	}
	b.WriteString("\n")
}

// mdEnvRow emits one manifest row, or nothing when the value is unknown
func mdEnvRow(b *strings.Builder, field, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(b, "| %s | %s |\n", field, value)
}

// mdPreset embeds the resolved preset parameters as a fenced YAML block; no-op when
// the run carried no preset.yml
func mdPreset(b *strings.Builder, spec string) {
	spec = strings.TrimRight(spec, "\n")
	if spec == "" {
		return
	}
	b.WriteString("## Preset\n\n")
	b.WriteString("_The exact preset parameters this run was launched with (resolved from `presets.yml`)._\n\n")
	b.WriteString("```yaml\n")
	b.WriteString(spec)
	b.WriteString("\n```\n\n")
}

// mdOverview writes the orientation section. Every count and list here is folded from the
// model - the libraries and groups it carries, the workload sections it will emit, the
// reading legend - so the paragraph that orients a reader cannot describe a different run
// from the one below it.
func mdOverview(b *strings.Builder, m Model) {
	b.WriteString("## Overview\n\n")
	fmt.Fprintf(b, "The maws-bench harness measures %s across %s. The server and the load "+
		"generator run as separate processes over loopback TCP; each cell is the median of "+
		"repeated runs. When the load generator cannot sustain the offered rate the cell is "+
		"load-limited and tagged accordingly (see the reading legend below).\n\n",
		plural(len(m.Libraries), "Go WebSocket library", "Go WebSocket libraries"),
		plural(len(m.Workloads), "workload", "workloads"))

	// The bullets list what ran, not what the group catalog holds: GroupDef.Members
	// carries every member so a baseline selector can offer them all, and a bullet naming
	// a library with no column would not reconcile with the count above it - nor with the
	// per-workload "_Groups: ..._" caption, which has always listed present members only.
	// What splits each group rides on its own bullet for the same reason: a lead sentence
	// counting the splits would state a tally of groups the bullets under it may not have.
	b.WriteString("Comparison groups:\n\n")
	byGroup := map[string][]string{}
	var loose []string
	for _, l := range m.Libraries {
		if l.Group == "" {
			loose = append(loose, l.Label)
			continue
		}
		byGroup[l.Group] = append(byGroup[l.Group], l.Label)
	}
	for _, grp := range m.Groups {
		labels := byGroup[grp.Label]
		if len(labels) == 0 {
			continue
		}
		split := ""
		if k := groupKind(grp.Label); k != "" {
			split = " (by " + k + ")"
		}
		fmt.Fprintf(b, "- **%s**%s - %s\n", grp.Label, split, strings.Join(labels, " · "))
	}
	// The columns in no group are listed too, or the count above cannot be reconciled with
	// the bullets and a reader has no name for the columns that stay absolute in every
	// notation
	if len(loose) > 0 {
		fmt.Fprintf(b, "- **%s** - %s (in no group, so no baseline normalises them)\n",
			groupChartLabel(""), strings.Join(loose, " · "))
	}
	b.WriteString("\n")

	titles := make([]string, len(m.Workloads))
	for i, wv := range m.Workloads {
		titles[i] = wv.Title
	}
	fmt.Fprintf(b, "Workloads: %s.\n\n", strings.Join(titles, " · "))

	b.WriteString("Reading the tables:\n\n")
	// Legend rows come from the model (the single source md and the client share),
	// including the "\|" escape and backtick/bold chrome
	b.WriteString("| notation | meaning |\n|---|---|\n")
	for _, le := range m.Legend {
		fmt.Fprintf(b, "| %s | %s |\n", le.Notation, le.Meaning)
	}
	b.WriteString("\n")
}

// plural renders a count with the noun form the count takes, so an overview cannot say
// "1 workloads" on a single-workload run
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// mdAtAGlance folds the at-a-glance rows: one Markdown row per GlanceRow, one column
// per group, each carrying where that group's baseline stands. The column
// header is the group label itself. The caption is the model's, the same string the client
// renders. The glance section renders no bold, so a cell's IsBest is intentionally not
// applied here.
//
// With no group there is no value column, and a heading over a workload/params table under a
// caption about baselines, gaps and rivals would describe a cell anatomy the table has none
// of. The projection's note stands in its place, on both surfaces.
func mdAtAGlance(b *strings.Builder, glance []GlanceRow, groups []GroupDef, caption, note string) {
	if len(groups) == 0 {
		if note != "" {
			fmt.Fprintf(b, "_%s_\n\n", note)
		}
		return
	}
	b.WriteString("## Results\n\n")
	if caption != "" {
		fmt.Fprintf(b, "_%s_\n\n", caption)
	}

	header := make([]string, 0, 2+len(groups))
	header = append(header, "workload", "params")
	for _, grp := range groups {
		header = append(header, grp.Label)
	}
	b.WriteString(mdRow(header))
	b.WriteString(mdSep(len(header)))

	for _, gr := range glance {
		cells := make([]string, 0, len(header))
		cells = append(cells, gr.Title, gr.Params)
		for _, grp := range groups {
			gc := gr.Cells[grp.Label]
			cells = append(cells, mdGlanceCell(gc.Cell(gc.Base)))
		}
		b.WriteString(mdRow(cells))
	}
	b.WriteString("\n")
}

// mdGlanceCell renders one at-a-glance cell: the projection's own cause text for a
// baseline with no rankable value ("-", "load-limited", "✗ skip (...)", "▲
// server_saturated (...)"), else "libLabel <percent-or-tie><⚠> (rival)". No bold - the
// glance section carries none.
func mdGlanceCell(c Cell) string {
	if !c.Present {
		return c.Core
	}
	if c.Core == "" {
		// No comparable percent (a sole entrant, or a bimodal baseline): name + marker
		return libLabel(c.Lib) + c.Suffix
	}
	return libLabel(c.Lib) + " " + c.Core + c.Suffix
}

// mdWorkload folds one workload section: title, headline direction line, the
// group caption (re-derived from Columns), the fixed-params caption, the
// headline table, each supporting table, and the workload's own caveats
func mdWorkload(b *strings.Builder, wv WorkloadView, view mdView) {
	fmt.Fprintf(b, "## %s\n\n", wv.Title)

	dir := "higher is better"
	if wv.Headline.LowerBetter {
		dir = "lower is better"
	}
	if len(wv.Tables) == 0 {
		// Uses the human metric label, not the short axis unit, to match the
		// HTML metric-node summary
		fmt.Fprintf(b, "_%s (%s)._\n\n", wv.Headline.Label, dir)
		mdGroupCaption(b, wv.Columns, wv.Caption)
		return
	}
	// The notation a table is in rides on that table's own metric line rather than a line
	// of its own: both say what the numbers under them are, and one caption per table is
	// what a reader gets through
	mdCaptionLine(b, fmt.Sprintf("%s (%s).", wv.Headline.Label, dir), mdValuesCaption(wv.Columns, wv.Tables[0], view))
	mdGroupCaption(b, wv.Columns, wv.Caption)
	mdTable(b, wv.Columns, wv.Tables[0], view)
	for _, t := range wv.Tables[1:] {
		mdCaptionLine(b, mdSupportingCaption(t.Metric), mdValuesCaption(wv.Columns, t, view))
		mdTable(b, wv.Columns, t, view)
	}

	for _, note := range wv.Notes {
		fmt.Fprintf(b, "> %s\n\n", note)
	}
}

// mdCaptionLine writes one italic caption line from its sentences, dropping the empty ones
func mdCaptionLine(b *strings.Builder, sentences ...string) {
	var kept []string
	for _, s := range sentences {
		if s != "" {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 {
		return
	}
	fmt.Fprintf(b, "_%s_\n\n", strings.Join(kept, " "))
}

// mdValuesCaption states the notation one table is in, off the anchor facts the projection
// decided. Both notations are folded from the same facts by the same code, so neither
// caption can promise what the other does not print: the absolute one offers the relative
// notation for exactly the columns that notation divides, and says where it divides none of
// this table.
func mdValuesCaption(cols []string, t MetricTable, view mdView) string {
	f := tableValuesFacts(cols, t, view.baselines)
	// Nothing to say about the notation at all - no group of this table has a baseline, and
	// no column of it stays absolute for want of one. A pointer to the other notation would
	// be claiming this table is in one, in either direction.
	if f.empty() {
		return ""
	}
	parts := f.relativeParts()
	if view.absolute {
		parts = f.absoluteParts()
	}
	return strings.Join(parts, " ")
}

// valuesFacts is how one table reads under one baseline choice, decided once for both
// notations: which groups' columns are divided, which keep absolutes and why, which rows
// fall back anyway, and whether an anchor is itself noisy. The two value captions are two
// wordings of this one fold, which is what keeps the absolute one from promising multiples
// the relative one does not print. assets/report.js mirrors it, string for string.
type valuesFacts struct {
	anchored []string // "event loop - maws-engine": the group's columns are read against that baseline
	orphaned []string // "goroutine per conn (maws-conn did not run this table)"
}

// divides reports whether the relative notation prints a multiple anywhere in this table.
// A caption may only offer that notation as the way to see multiples where this holds.
func (f valuesFacts) divides() bool { return len(f.anchored) > 0 }

// empty reports whether the table carries no notation fact at all
func (f valuesFacts) empty() bool { return !f.divides() && len(f.orphaned) == 0 }

// tableValuesFacts folds MetricTable.Anchors and FigureRows - the projection's own
// per-table answers - into the facts both captions state. It decides nothing itself, so a
// caption cannot claim a notation the projected cells do not use.
func tableValuesFacts(cols []string, t MetricTable, baselines map[string]string) valuesFacts {
	var f valuesFacts
	for _, grp := range comparisonGroups {
		base := baselines[grp.label]
		if base == "" || len(groupMembers(grp, cols)) == 0 {
			continue
		}
		a, ok := t.Anchors[base]
		switch {
		case !ok || (!a.Anchored && !a.SoleBase):
			// No anchor entry at all means the baseline has no column in this table. A
			// group whose columns print no figure anywhere is in no notation, so naming it
			// as absolute would point a reader at raw values the table does not carry.
			if t.FigureRows[grp.label] == 0 {
				continue
			}
			reason := "did not run this table"
			if ok && a.Reason != "" {
				reason = a.Reason
			}
			f.orphaned = append(f.orphaned, fmt.Sprintf("%s (%s %s)", grp.label, libLabel(base), reason))
			continue
		default:
			// A sole baseline reads x1.00 against nothing, which the legend's x1.30 entry
			// already decodes, so it is named here the same way as a group that compares
			f.anchored = append(f.anchored, fmt.Sprintf("%s - %s", grp.label, libLabel(base)))
		}
	}
	if t.Ungrouped && t.UngroupedFigureRows > 0 {
		f.orphaned = append(f.orphaned, "the ungrouped columns (no group, so no baseline)")
	}
	return f
}

// relativeParts is the caption of a table shown as multiples: one sentence naming what each
// group is read against, the columns that carry no baseline, and the way to the raw figures.
// The per-cell rules - a multiple always starts with "x", a cell the baseline could not
// anchor keeps its absolute - are the legend's, stated once for the report.
func (f valuesFacts) relativeParts() []string {
	if !f.divides() {
		return []string{fmt.Sprintf("Absolutes in %s in either notation.", strings.Join(f.orphaned, ", "))}
	}
	s := fmt.Sprintf("Multiples of each group's baseline where one could anchor (%s)",
		strings.Join(f.anchored, "; "))
	if len(f.orphaned) > 0 {
		s += fmt.Sprintf(", absolutes in %s", strings.Join(f.orphaned, ", "))
	}
	return []string{s + "; `--values absolute` shows the raw figures."}
}

// absoluteParts is the caption of a table shown as raw figures: one sentence stating what
// the other notation would divide here, so a reader who flips the switch is not promised
// multiples this table does not print.
func (f valuesFacts) absoluteParts() []string {
	if !f.divides() {
		return []string{fmt.Sprintf("Absolutes in %s in either notation.", strings.Join(f.orphaned, ", "))}
	}
	s := fmt.Sprintf("Absolutes; `--values relative` divides each group by its baseline where one "+
		"could anchor (%s)", strings.Join(f.anchored, "; "))
	if len(f.orphaned) > 0 {
		s += fmt.Sprintf(", and keeps absolutes in %s", strings.Join(f.orphaned, ", "))
	}
	return []string{s + "."}
}

// mdSupportingCaption is the "<label> (<dir> is better)." sentence above a supporting table
func mdSupportingCaption(md MetricDef) string {
	dir := "higher"
	if md.LowerBetter {
		dir = "lower"
	}
	return fmt.Sprintf("%s (%s is better).", md.Label, dir)
}

// mdGroupCaption re-derives the "_Groups: ... Best value in each group in **bold**._" line
// from the present columns and the comparison groups - presentation chrome, no ranking
// decision. The fixed-params sentence rides on it rather than taking a line of its own.
func mdGroupCaption(b *strings.Builder, cols []string, fixedParams string) {
	present := map[string]bool{}
	for _, l := range cols {
		present[l] = true
	}
	var parts []string
	for _, grp := range comparisonGroups {
		var members []string
		for _, l := range grp.members {
			if present[l] {
				members = append(members, libLabel(l))
			}
		}
		if len(members) == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s - %s", grp.label, strings.Join(members, " · ")))
	}
	fixed := ""
	if fixedParams != "" {
		fixed = "; all cells " + fixedParams
	}
	if len(parts) == 0 {
		if fixed == "" {
			return
		}
		mdCaptionLine(b, "All cells: "+fixedParams+".")
		return
	}
	mdCaptionLine(b, fmt.Sprintf("Groups (best in each in **bold**): %s%s.", strings.Join(parts, "; "), fixed))
}

// mdTable folds one metric table into Markdown: a header row of "params" +
// library labels, the separator, then one row per TableRow with each present
// column's cell rendered by mdCell
func mdTable(b *strings.Builder, cols []string, t MetricTable, view mdView) {
	header := append([]string{"params"}, libLabels(cols)...)
	b.WriteString(mdRow(header))
	b.WriteString(mdSep(len(header)))
	for _, r := range t.Rows {
		cells := make([]string, 0, 1+len(cols))
		cells = append(cells, r.Label)
		for _, lib := range cols {
			cells = append(cells, mdCell(r.Cells[lib], view.baseOf(lib), view.absolute))
		}
		b.WriteString(mdRow(cells))
	}
	b.WriteString("\n")
}

// mdCell renders one table cell from its decided parts: the core is wrapped in
// "**...**" exactly when IsBest, then the never-bold Suffix is appended; a
// bimodal cell bolds the escaped mode pair ("HiText \| LoText" + bound tag)
// instead; an absent cell is "-". This is the single site that applies bold and
// the bimodal separator escape - the model stores both markup-free.
func mdCell(c Cell, base string, absolute bool) string {
	if !c.Present {
		return c.Core // "-"
	}
	if c.IsBest {
		return "**" + mdCellCore(c, base, absolute) + "**" + c.Suffix
	}
	return mdCellCore(c, base, absolute) + c.Suffix
}

// mdCellCore returns the bold-eligible core text: for a bimodal cell the
// "\|"-escaped mode pair plus the bound tag (the model stores HiText/LoText
// raw); the multiple of the group's baseline in relative mode; otherwise the
// plain absolute Core. A cell with no ratio against that baseline (its own or the
// baseline's value is not rankable) keeps its absolute. The escape is applied here
// so a mode value never parses as a new table column.
func mdCellCore(c Cell, base string, absolute bool) string {
	if c.Modes != nil {
		return c.Modes.HiText + " \\| " + c.Modes.LoText + boundText(c.Bound)
	}
	if !absolute {
		if rel, ok := c.Rel[base]; ok {
			return rel
		}
	}
	return c.Core
}

// mdFootnotes emits the fixed methodology caveats first, then the deduplicated disclosed
// asymmetries from the model, collapsing same-reason families of >=3 into a single count line.
// The caveats are folded from the model, the same list the client renders: one caveat stated
// twice in two wordings is two claims a reader can find disagreeing.
func mdFootnotes(b *strings.Builder, f FootnotesBlock) {
	b.WriteString("## Footnotes & disclosed asymmetries\n\n")

	for _, c := range f.Caveats {
		fmt.Fprintf(b, "- %s\n", c)
	}

	// Asymmetries are already deduped+sorted by Project; group same-reason families
	// (reason = substring after the last " - ") and collapse families of >=3
	const sep = " - "
	type reasonGroup struct {
		reason  string
		members []string
	}
	var groups []reasonGroup
	idx := map[string]int{}
	for _, a := range f.Asymmetries {
		reason := a
		if i := strings.LastIndex(a, sep); i >= 0 {
			reason = a[i+len(sep):]
		}
		if gi, ok := idx[reason]; ok {
			groups[gi].members = append(groups[gi].members, a)
			continue
		}
		idx[reason] = len(groups)
		groups = append(groups, reasonGroup{reason: reason, members: []string{a}})
	}
	for _, g := range groups {
		if len(g.members) >= 3 {
			fmt.Fprintf(b, "- %d cells - %s (per-cell counts in `raw.jsonl`)\n", len(g.members), g.reason)
			continue
		}
		for _, mem := range g.members {
			fmt.Fprintf(b, "- %s\n", mem)
		}
	}
}
