package report

// The presentation-neutral model tree emitted by Project: the single data contract shared by
// the Markdown fold, the HTML shell, and the browser client. None re-derives a rank, bold,
// tie, bound, or chart inclusion; they only display what the model decided.

// ModelKind is a light stamp on a Model, not a versioned on-disk schema
const (
	ModelKind    = "wsbench-core.report"
	ModelVersion = 1
)

// Model is the whole presentation-neutral report tree. Slice fields are non-nil ([] not
// null) so a JSON round-trip never yields null.
type Model struct {
	Kind      string         `json:"kind"`
	Version   int            `json:"version"`
	Env       EnvBlock       `json:"env"`
	Preset    string         `json:"preset"`
	Legend    []LegendEntry  `json:"legend"`
	Groups    []GroupDef     `json:"groups"`
	Libraries []LibraryDef   `json:"libraries"`
	Glance    []GlanceRow    `json:"glance"`
	Workloads []WorkloadView `json:"workloads"`
	Footnotes FootnotesBlock `json:"footnotes"`

	// Baselines maps a group label to the library every value in that group is read
	// against: the subject of the Results cell and the denominator of Cell.Rel
	Baselines map[string]string `json:"baselines,omitempty"`
	// Absolute renders raw values instead of multiples of the baseline. Relative is
	// the default, so the zero value is the default view.
	Absolute bool `json:"absolute,omitempty"`
	// The relative-notation caveats a view prints under a normalised chart, one per
	// panel shape: a detail panel draws bars with scaled whiskers, a summary panel a
	// line with no interval at all, so one text cannot be true of both. The same
	// caveat reaches the Markdown through Legend, which both renderers fold.
	ChartNote        string `json:"chart_note,omitempty"`
	SummaryChartNote string `json:"summary_chart_note,omitempty"`
	// UngroupedChartNote is what a view prints under a panel that stays absolute while
	// the page is in multiples: it belongs to no group, so no baseline normalises it.
	// UnanchoredChartNote is the other such panel: its columns do have a baseline, and
	// that baseline anchored no row of its table.
	UngroupedChartNote  string `json:"ungrouped_chart_note,omitempty"`
	UnanchoredChartNote string `json:"unanchored_chart_note,omitempty"`
	// GlanceCaption states which metric each Results row is about and how to read a cell.
	// One string for both surfaces (each carries the Results table, so each needs it),
	// with the Markdown chrome the legend entries also carry: render_md prints it verbatim,
	// the client renders it through the same inline-Markdown pass it uses for the legend.
	// Empty exactly when there is no Results table to caption.
	GlanceCaption string `json:"glance_caption,omitempty"`
	// GlanceNote stands in for the Results table when no group has a column: every summary
	// cell states where a group's baseline stands, so with no grouped library there is
	// nothing for that section to say. Set exactly when the section is not rendered and the
	// run has rows it would otherwise have covered.
	GlanceNote string `json:"glance_note,omitempty"`
}

// EnvBlock is the run's environment manifest. HaveEnv is false when the run had no env.json.
// Spec and knob fields are decided display text; an empty field is omitted, not printed blank.
type EnvBlock struct {
	HaveEnv      bool              `json:"have_env"`
	Timestamp    string            `json:"timestamp,omitempty"`
	GitSHA       string            `json:"git_sha,omitempty"`
	LocalSources map[string]string `json:"local_sources,omitempty"`
	GoVersion    string            `json:"go_version,omitempty"`
	GOOS         string            `json:"goos,omitempty"`
	GOARCH       string            `json:"goarch,omitempty"`
	NumCPU       int               `json:"num_cpu,omitempty"`
	GOMAXPROCS   int               `json:"gomaxprocs,omitempty"`
	Kernel       string            `json:"kernel,omitempty"`
	FDLimit      uint64            `json:"fd_limit,omitempty"`
	LibVersions  map[string]string `json:"lib_versions,omitempty"`
	Preset       string            `json:"preset,omitempty"`

	OSName string `json:"os_name,omitempty"`
	// CPUCounts is the decided "cpus / GOMAXPROCS" text ("16 / 32"). Both renderers print
	// this one string: NumCPU and GOMAXPROCS are omitempty, so two renderers formatting the
	// pair themselves disagree about a manifest that does not carry them.
	CPUCounts   string `json:"cpu_counts,omitempty"`
	CPUModel    string `json:"cpu_model,omitempty"`
	CPUTopology string `json:"cpu_topology,omitempty"` // "16 cores / 32 threads / 1 socket, SMT on"
	CPUMaxFreq  string `json:"cpu_max_freq,omitempty"`
	CPUGovernor string `json:"cpu_governor,omitempty"` // "performance", or "mixed" when CPUs disagree
	MemTotal    string `json:"mem_total,omitempty"`
	// THP and the GC knobs are what the idle caveat means by "THP/GOGC-sensitive"
	THP        string `json:"thp,omitempty"`
	GOGC       string `json:"gogc,omitempty"`
	GOMEMLIMIT string `json:"gomemlimit,omitempty"`

	// Kernel network queues, conntrack and ephemeral port space
	Somaxconn         int    `json:"somaxconn,omitempty"`
	NetdevMaxBacklog  int    `json:"netdev_max_backlog,omitempty"`
	Conntrack         string `json:"conntrack,omitempty"` // "55 / 262144 in use", or "not loaded"
	ConntrackTimeouts string `json:"conntrack_timeouts,omitempty"`
	PortRange         string `json:"port_range,omitempty"` // "32768-60999"
}

// LegendEntry is one reading-legend row (notation -> meaning), the single source both
// render_md.go and the client render. Notation/Meaning carry the md markup (backticks,
// **bold**, "\|").
type LegendEntry struct {
	Notation string `json:"notation"`
	Meaning  string `json:"meaning"`
}

// GroupDef is one comparison group: a label and its member keys in display order
// (the source of truth for column order and per-group bold)
type GroupDef struct {
	Label   string   `json:"label"`
	Members []string `json:"members"`
}

// LibraryDef describes a present library: key, label, group ("" when ungrouped),
// stable Color, and Family. The family palette shares one color across a base library and its
// -stream variant (maws is red), distinct within a per-group panel, not globally. Family is
// the serialized form of that grouping: no view reads it today, and it stays because it is
// what the palette-family invariant is asserted against (TestChartColorScaleNoCollision).
type LibraryDef struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Group  string `json:"group,omitempty"`
	Color  string `json:"color"`
	Family string `json:"family"`
}

// MetricDef names a metric plus its presentation knowledge: label, unit, direction.
// LowerBetter flips ranking and the sort hint.
type MetricDef struct {
	Metric      string `json:"metric"`
	Label       string `json:"label"`
	Unit        string `json:"unit,omitempty"`
	LowerBetter bool   `json:"lower_better"`
}

// GlanceRow is one at-a-glance row: a workload+params identity and, per group, one
// summary cell per candidate baseline
type GlanceRow struct {
	Workload string                 `json:"workload"`
	Title    string                 `json:"title"`
	Params   string                 `json:"params"`
	Metric   MetricDef              `json:"metric"`
	Cells    map[string]GlanceCells `json:"cells"` // group label -> that group's summary cells
}

// GlanceCells holds one summary cell per candidate baseline of a group, keyed by
// baseline library. Base names the configured baseline - the one a static view
// renders; an interactive view switches between the rest without recomputing.
type GlanceCells struct {
	Base   string          `json:"base"`
	ByBase map[string]Cell `json:"by_base"`
}

// Cell returns the summary cell for a baseline. A baseline with no cell here never ran
// this row, so it reads "-" like any library that did not run a cell - not
// "load-limited", which the report reserves for the load generator giving out.
func (g GlanceCells) Cell(base string) Cell {
	if c, ok := g.ByBase[base]; ok {
		return c
	}
	return Cell{Core: "-"}
}

// WorkloadView is one workload section: headline metric, ordered library columns, the
// headline+supporting tables, and workload notes
type WorkloadView struct {
	MixedIdleTCPKeepAlive bool          `json:"mixed_idle_tcp_keepalive,omitempty"`
	Key                   string        `json:"key"`
	Title                 string        `json:"title"`
	Headline              MetricDef     `json:"headline"`
	Columns               []string      `json:"columns"`
	Caption               string        `json:"caption,omitempty"` // fixed-params caption ("random · raw"), shown when >1 row
	Tables                []MetricTable `json:"tables"`            // Tables[0] is the headline; the rest supporting
	Notes                 []string      `json:"notes,omitempty"`   // caveats printed below the section's tables
}

// MetricTable is one table within a workload: a metric plus its rows. Anchors records,
// per candidate baseline, how this table reads against it, so no view has to re-derive
// whether its cells are multiples or absolutes.
type MetricTable struct {
	Metric  MetricDef              `json:"metric"`
	Rows    []TableRow             `json:"rows"`
	Anchors map[string]TableAnchor `json:"anchors,omitempty"`
	// Ungrouped is true when some column belongs to no group, so no
	// baseline normalises it and it stays absolute whatever the mode
	Ungrouped bool `json:"ungrouped,omitempty"`
	// FigureRows counts, per group label, the rows in which that group's
	// columns print a measured figure at all. It is both the total a fallback count is
	// stated out of and the test for whether a group holds absolutes to point a reader
	// at: a group whose every cell reads "-", a skip or a saturation is in no notation,
	// so naming it as absolute would point at figures the table does not carry. It is a
	// property of the group, not of a candidate baseline, so it does not live in Anchors -
	// which also lets a view read it for a baseline that has no column here at all.
	FigureRows map[string]int `json:"figure_rows,omitempty"`
	// UngroupedFigureRows is that same count for the columns in no group
	UngroupedFigureRows int `json:"ungrouped_figure_rows,omitempty"`
}

// TableAnchor is the decided answer to "what does this table's <group> column read
// against?" for one candidate baseline, made once in the projection:
//
//   - Anchored: some column other than the baseline carries a multiple, so the group's
//     cells really do compare libraries.
//   - SoleBase: only the baseline's own cell anchored - its column reads x1.00 with
//     nothing beside it to compare against.
//   - Reason: why nothing anchored anywhere in the table, in the reader's terms
//     ("did not run this table", "measures 0", ...). Empty when something did.
//   - Fallback: how many rows the baseline could not anchor while anchoring others,
//     with FallbackReason saying why. Those rows keep absolutes, so a caption that
//     only said "values are multiples" would overstate what the cells do. 0 when
//     every row anchored, and 0 when none did (Reason covers that case).
//   - AnchorRows: how many rows another member's multiple was actually divided by this
//     baseline in - the rows a claim about the anchor's spread can be made about.
//   - NoisyRows: how many of those the anchor's own cell was noisy in. The multiples in
//     those rows inherit that spread on top of their own; the rest do not, so a view
//     states the count rather than the whole table.
type TableAnchor struct {
	Anchored       bool   `json:"anchored,omitempty"`
	SoleBase       bool   `json:"sole_base,omitempty"`
	Reason         string `json:"reason,omitempty"`
	Fallback       int    `json:"fallback,omitempty"`
	FallbackReason string `json:"fallback_reason,omitempty"`
	AnchorRows     int    `json:"anchor_rows,omitempty"`
	NoisyRows      int    `json:"noisy_rows,omitempty"`
}

// TableRow is one metric-table row: a label and one Cell per library key. Size/SizeLabel/
// Conns carry the row's payload size and connection count so a chart can facet by size;
// they are 0/"" for a workload that does not vary that axis.
type TableRow struct {
	IdleTCPKeepAlive string          `json:"idle_tcp_keepalive,omitempty"`
	Label            string          `json:"label"`
	Size             int             `json:"size,omitempty"`
	SizeLabel        string          `json:"size_label,omitempty"`
	Conns            int             `json:"conns,omitempty"`
	Cells            map[string]Cell `json:"cells"`
}

// Cell is one fully-decided displayed value: the client echoes its text and reorders by
// Value, never formatting a number or re-ranking.
//
//   - Present false: the library did not run this cell (Core/Suffix may carry "-").
//   - Value: the raw rankable value, or nil when there is none (skip/fail/saturated/
//     under-load/bimodal) - nil is the only "no value" signal, 0 is legit.
//   - IsBest is the sole source of bold (wrapping only Core); a bimodal or supporting-
//     metric winner may be IsBest without a Plot.
//   - Suffix is the never-bold trailer (CI +-x%, effective-n, noisy/bimodal markers).
//   - Rel carries the same value as a multiple of each candidate baseline of the cell's
//     group ("x1.30"), keyed by baseline library. A view in relative mode shows it in
//     place of Core; a missing entry means no ratio is defined and Core stands.
//   - Modes, when set, marks a bimodal cell: Value and Plot are both nil.
//   - Bound is "" | "floor" | "ceiling": a sound one-sided bound.
//   - Plot is non-nil only for a chart-eligible cell, so a bar exists only for a
//     comparable cell by construction (nil for bimodal/under-load/saturated/below-floor).
type Cell struct {
	Lib     string            `json:"lib"`
	Present bool              `json:"present"`
	Value   *float64          `json:"value,omitempty"`
	IsBest  bool              `json:"is_best,omitempty"`
	Core    string            `json:"core"`
	Suffix  string            `json:"suffix,omitempty"`
	Rel     map[string]string `json:"rel,omitempty"`
	Flags   []string          `json:"flags,omitempty"`  // e.g. "noisy","bimodal","under_load","saturated"
	Bound   string            `json:"bound,omitempty"`  // "" | "floor" | "ceiling"
	Status  string            `json:"status,omitempty"` // "" when ok; else skip/fail/client_bound/server_saturated
	Reason  string            `json:"reason,omitempty"`
	Modes   *Bimodal          `json:"modes,omitempty"`
	Plot    *PlotPoint        `json:"plot,omitempty"`
}

// Bimodal carries both cluster centres of a bimodal cell plus per-mode rep counts and an
// effective-n note, as markup-free text. A view bolds the mode pair (HiText | LoText) as
// Core; the marker and counts sit in Suffix.
type Bimodal struct {
	HiText string  `json:"hi_text"`
	LoText string  `json:"lo_text"`
	HiN    int     `json:"hi_n"`
	LoN    int     `json:"lo_n"`
	NNote  string  `json:"n_note,omitempty"` // e.g. "[n=k/n]" when reps fell in neither mode
	HiVal  float64 `json:"hi_val"`
	LoVal  float64 `json:"lo_val"`
}

// PlotPoint is a cell's chart datum: a plotted value and its CI endpoints (native unit),
// present only for chart-eligible cells. A sound one-sided bound sets Bound so the chart
// draws a capped marker, not a bar.
//
// NoRatio carries ratioBlocker's answer for the plotted figure: true where this report
// states no ratio from it. A chart may still draw such a point - the bar says what was
// measured - but no view may divide with it, and the client has no other way to ask,
// since the two refusals that keep a cell off a chart entirely (bimodal, below the
// measurement floor) leave no Plot to carry a flag at all.
type PlotPoint struct {
	Value   float64 `json:"v"`
	CILo    float64 `json:"lo"`
	CIHi    float64 `json:"hi"`
	Bound   string  `json:"bnd,omitempty"` // "" | "floor" | "ceiling"
	NoRatio bool    `json:"no_ratio,omitempty"`
}

// FootnotesBlock carries the report footnotes: fixed methodology caveats plus the
// deduplicated per-cell disclosed asymmetries
type FootnotesBlock struct {
	Caveats     []string `json:"caveats"`
	Asymmetries []string `json:"asymmetries"`
}
