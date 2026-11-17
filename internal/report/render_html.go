package report

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"sort"
	"strconv"
	"strings"
)

// The Go side of the self-contained offline report.html: the model, four vendored runtimes,
// and one Go-built Vega-Lite spec per chart-eligible (workload, metric table, group) panel.
//
// Chart honesty is structural: a data row is emitted only for a cell that carries a Plot
// (which Project sets only for chart-eligible cells), so a bimodal/saturated/under-load
// cell can never grow a bar - the rule holds by construction, not a client-side filter.

// The explicit file list keeps runtime bundles separate from their license notices
//
//go:embed assets/vega.min.js assets/vega-lite.min.js assets/vega-embed.min.js assets/alpine.min.js assets/report.js assets/report.css
var assetsFS embed.FS

// assetOrder is the runtime load order: vega-lite needs vega, vega-embed needs both,
// alpine auto-starts last
var assetOrder = []string{
	"assets/vega.min.js",
	"assets/vega-lite.min.js",
	"assets/vega-embed.min.js",
	"assets/alpine.min.js",
}

// htmlSizeTripwire is the measured self-contained size bound (2.0 MiB). Build
// warns (does not fail) when report.html exceeds it.
const htmlSizeTripwire = 2 * 1024 * 1024 // 2097152 bytes

// htmlData is the report template payload
type htmlData struct {
	ModelJSON     template.JS // the Model, JSON, script-closing-safe
	LicenseNotice template.JS // vendored-runtime notices as a JS block comment (html/template drops HTML comments)
	Runtimes      []template.JS
	Specs         []workloadSpec
	ClientJS      template.JS
	ClientCSS     template.CSS
}

//go:embed assets/LICENSES.md
var runtimeLicenseNotices string

// workloadSpec pairs one (workload, metric-table, group) chart with its Go-built spec
// JSON. Charts split per group because ranking and bolding are per-group, and a group with
// zero Plot cells contributes no spec. Each panel carries both notations: the client swaps
// specs with the values mode and pushes matching rows, so no axis title, unit or number
// format is ever decided in the browser.
type workloadSpec struct {
	Key         string
	Metric      string // the table's MetricDef.Metric
	Group       string // model group value ("" = ungrouped trailer)
	DomID       string // stable slug for the chart div / status ids
	Summary     bool   // overview line chart (per group, headline metric), not a detail panel
	Sweep       string // summary x-axis: "size" or "conns" (client collapses the other axis)
	SpecJSON    template.JS
	SpecRelJSON template.JS // the same panel with a baseline-multiple y-axis
}

// RenderHTML folds a Model into the self-contained offline report.html. It errors only
// on template/embed I/O, never on model content (any cell text is escaped, not rejected).
func RenderHTML(m Model) ([]byte, error) {
	modelJSON, err := marshalModelForScript(m)
	if err != nil {
		return nil, fmt.Errorf("marshal model: %w", err)
	}

	runtimes := make([]template.JS, 0, len(assetOrder))
	for _, name := range assetOrder {
		body, rerr := assetsFS.ReadFile(name)
		if rerr != nil {
			return nil, fmt.Errorf("read embedded asset %s: %w", name, rerr)
		}
		runtimes = append(runtimes, template.JS(body))
	}

	clientJS, err := assetsFS.ReadFile("assets/report.js")
	if err != nil {
		return nil, fmt.Errorf("read embedded asset report.js: %w", err)
	}
	clientCSS, err := assetsFS.ReadFile("assets/report.css")
	if err != nil {
		return nil, fmt.Errorf("read embedded asset report.css: %w", err)
	}

	// libColors reads the single model palette so bars, swatches, and highlight agree
	libColors := make(map[string]string, len(m.Libraries))
	for _, ld := range m.Libraries {
		libColors[ld.Key] = ld.Color
	}

	// libGroups: key -> model group value ("" = ungrouped trailer)
	libGroups := make(map[string]string, len(m.Libraries))
	for _, ld := range m.Libraries {
		libGroups[ld.Key] = ld.Group
	}
	// Chart panels per workload follow the model's group order, ungrouped last
	groupOrder := make([]string, 0, len(m.Groups)+1)
	for _, g := range m.Groups {
		groupOrder = append(groupOrder, g.Label)
	}
	groupOrder = append(groupOrder, "")

	var specs []workloadSpec
	for _, wv := range m.Workloads {
		for _, tbl := range wv.Tables {
			for _, grp := range groupOrder {
				specJSON, ok, serr := chartSpecJSON(wv, tbl, grp, libGroups, libColors, false)
				if serr != nil {
					return nil, fmt.Errorf("chart spec for workload %q table %q group %q: %w", wv.Key, tbl.Metric.Metric, grp, serr)
				}
				if !ok {
					continue // no chart-eligible cells in this table+group -> no panel
				}
				relJSON, _, serr := chartSpecJSON(wv, tbl, grp, libGroups, libColors, true)
				if serr != nil {
					return nil, fmt.Errorf("relative chart spec for workload %q table %q group %q: %w", wv.Key, tbl.Metric.Metric, grp, serr)
				}
				specs = append(specs, workloadSpec{
					Key:         wv.Key,
					Metric:      tbl.Metric.Metric,
					Group:       grp,
					DomID:       chartDomID(wv.Key, tbl.Metric.Metric, grp),
					SpecJSON:    template.JS(specJSON),
					SpecRelJSON: template.JS(relJSON),
				})
			}
		}
		for _, grp := range groupOrder {
			sspec, sweep, ok := summaryChartFor(wv, grp, libGroups, libColors, false)
			if !ok {
				continue
			}
			sjson, serr := json.Marshal(sspec)
			if serr != nil {
				return nil, fmt.Errorf("summary chart spec for workload %q group %q: %w", wv.Key, grp, serr)
			}
			rspec, _, rok := summaryChartFor(wv, grp, libGroups, libColors, true)
			if !rok {
				return nil, fmt.Errorf("summary chart for workload %q group %q has no relative form", wv.Key, grp)
			}
			rjson, serr := json.Marshal(rspec)
			if serr != nil {
				return nil, fmt.Errorf("relative summary chart spec for workload %q group %q: %w", wv.Key, grp, serr)
			}
			specs = append(specs, workloadSpec{
				Key:         wv.Key,
				Metric:      wv.Headline.Metric,
				Group:       grp,
				DomID:       wv.Key + "-summary-" + domSlug(grp, "other"),
				Summary:     true,
				Sweep:       sweep,
				SpecJSON:    template.JS(sjson),
				SpecRelJSON: template.JS(rjson),
			})
		}
	}

	tmpl, err := template.New("report").Parse(reportTemplate)
	if err != nil {
		return nil, fmt.Errorf("parse report template: %w", err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, htmlData{
		ModelJSON:     template.JS(modelJSON),
		LicenseNotice: template.JS("/*!\n" + runtimeLicenseNotices + "\n*/"),
		Runtimes:      runtimes,
		Specs:         specs,
		ClientJS:      template.JS(clientJS),
		ClientCSS:     template.CSS(clientCSS),
	}); err != nil {
		return nil, fmt.Errorf("execute report template: %w", err)
	}
	return buf.Bytes(), nil
}

// marshalModelForScript serializes the model as JSON safe to embed in a
// <script type="application/json"> block. json.Marshal's HTML escaping is sufficient: it
// escapes </>& and U+2028/9 so a cell text cannot break out (no post-processing needed)
func marshalModelForScript(m Model) ([]byte, error) {
	return json.Marshal(m)
}

// --- Vega-Lite spec generation ---

// chartRow is one datum on the chart plane, emitted only for a cell that carried a Plot
type chartRow struct {
	Group     string  `json:"grp"`
	Lib       string  `json:"lib"`
	Value     float64 `json:"value"`
	CILo      float64 `json:"ciLo"`
	CIHi      float64 `json:"ciHi"`
	Bound     string  `json:"bound,omitempty"`     // "" | "floor" | "ceiling"
	Size      int     `json:"-"`                   // payload bytes; Go-only, for ordering facets by size
	SizeLabel string  `json:"sizeLabel,omitempty"` // facet key (client pushes this)
	Conns     int     `json:"conns,omitempty"`     // faceted x-axis value
	// RelText is the cell's own multiple as the table prints it, pushed by the client in the
	// relative notation and hovered verbatim. The field name is relTextField, which the
	// relative bar tooltip encodes.
	RelText string `json:"relText,omitempty"`
}

// vlSpec is a typed Vega-Lite spec, json.Marshal'd (never hand-concatenated). The
// "points" dataset ships empty; the client pushes rows live.
type vlSpec struct {
	Schema     string        `json:"$schema"`
	Title      string        `json:"title,omitempty"`
	Background string        `json:"background"`
	Width      any           `json:"width,omitempty"`
	Height     int           `json:"height,omitempty"`
	Autosize   *vlAutosize   `json:"autosize,omitempty"` // recompute the SVG size after the client pushes data
	Columns    int           `json:"columns,omitempty"`  // facet: wrap width (top-level, not inside facet, or Vega ignores it)
	Data       vlNamedData   `json:"data"`
	Transform  []vlTransform `json:"transform,omitempty"` // shared derived fields (e.g. ns->ms scaling), applied before the layers
	Params     []vlParam     `json:"params,omitempty"`
	// A plain panel sets Encoding+Layer; a size-faceted panel sets Facet+Spec+Resolve
	// instead (each size is one linear sub-plot). Exactly one shape is populated.
	Encoding *vlEncoding  `json:"encoding,omitempty"`
	Layer    []vlLayer    `json:"layer,omitempty"`
	Facet    *vlFacet     `json:"facet,omitempty"`
	Spec     *vlInnerSpec `json:"spec,omitempty"`
	Resolve  *vlResolve   `json:"resolve,omitempty"`
	Config   vlConfig     `json:"config"`
}

// vlFacet is one sub-plot per payload size. Sort is byte order (Vega sorts facets
// lexically otherwise). The grid wrap count is vlSpec.Columns (a top-level sibling of
// facet), not a field here - Vega ignores facet.columns.
type vlFacet struct {
	Field  string    `json:"field"`
	Type   string    `json:"type"`
	Sort   []string  `json:"sort,omitempty"`
	Header *vlHeader `json:"header,omitempty"`
}

type vlHeader struct {
	Title           any    `json:"title"` // nil suppresses the facet-field title
	LabelFontWeight string `json:"labelFontWeight,omitempty"`
}

// vlInnerSpec is one facet's sub-plot: the shared layers over one size's rows
type vlInnerSpec struct {
	Width    int        `json:"width,omitempty"`
	Height   int        `json:"height,omitempty"`
	Encoding vlEncoding `json:"encoding"`
	Layer    []vlLayer  `json:"layer"`
}

// vlAutosize with resize:true regrows a spec that ships with an empty dataset: at embed the
// axis extents are unknown, so the SVG is sized for stand-in labels and must re-pad once the
// client pushes rows, else the settled labels overflow and clip. Type is pad for a fixed
// plot width (summary, facet grid) and fit-x for a container width (detail, so the y-axis +
// legend chrome stays inside it instead of overflowing).
type vlAutosize struct {
	Type   string `json:"type"`
	Resize bool   `json:"resize"`
}

// vlResolve gives each size facet its own y-scale so a small-payload panel is not
// dwarfed by a large one
type vlResolve struct {
	Scale map[string]string `json:"scale"`
}

// vlParam is a selection parameter powering the legend highlight: a point selection on
// "lib" bound to the legend, read by vlEncoding.Opacity to dim non-hovered libraries
type vlParam struct {
	Name   string   `json:"name"`
	Select vlSelect `json:"select"`
	Bind   any      `json:"bind,omitempty"` // "legend" (click) or {"legend":"pointerover"} (hover stream)
}

type vlSelect struct {
	Type   string   `json:"type"`
	Fields []string `json:"fields,omitempty"`
	On     string   `json:"on,omitempty"`
	Clear  any      `json:"clear,omitempty"`  // string event name or false
	Toggle any      `json:"toggle,omitempty"` // string expr (e.g. "event.shiftKey") or bool
}

type vlNamedData struct {
	Name   string     `json:"name"`
	Values []chartRow `json:"values"`
}

type vlEncoding struct {
	X           *vlField         `json:"x,omitempty"`
	XOffset     *vlField         `json:"xOffset,omitempty"`
	Color       *vlField         `json:"color,omitempty"`
	Y           *vlField         `json:"y,omitempty"`
	Y2          *vlField         `json:"y2,omitempty"`
	Opacity     *vlParamOpacity  `json:"opacity,omitempty"`
	FillOpacity *vlCondEncode    `json:"fillOpacity,omitempty"`
	StrokeDash  *vlCondEncode    `json:"strokeDash,omitempty"`
	Tooltip     []vlTooltipField `json:"tooltip,omitempty"`
}

type vlTooltipField struct {
	Field  string `json:"field"`
	Type   string `json:"type"`
	Title  string `json:"title,omitempty"`
	Format string `json:"format,omitempty"`
}

// vlParamOpacity is the shared whole-mark opacity: ordered conditions, first match wins
// (see chartFor). Distinct from a bound cell's fillOpacity - the two multiply, so a bound
// bar stays visually distinct and still dims on non-hover/non-isolate.
type vlParamOpacity struct {
	Condition []vlParamCondition `json:"condition"`
	Value     any                `json:"value"`
}

// vlParamCondition is one arm of an opacity condition. Test overrides Param; Empty=false
// makes an empty selection match nothing (Vega-Lite's default is empty-matches-all).
type vlParamCondition struct {
	Param string `json:"param,omitempty"`
	Test  string `json:"test,omitempty"`
	Empty *bool  `json:"empty,omitempty"`
	Value any    `json:"value"`
}

// vlCondEncode overrides a default Value when its Condition test matches datum.bound, so
// bound cells render distinctly by spec structure - the client only swaps data rows
type vlCondEncode struct {
	Condition vlCondition `json:"condition"`
	Value     any         `json:"value"`
}

type vlCondition struct {
	Test  string `json:"test"`
	Value any    `json:"value"`
}

type vlField struct {
	Field  string   `json:"field,omitempty"`
	Type   string   `json:"type,omitempty"`
	Title  any      `json:"title,omitempty"` // string or nil; nil suppresses the axis/legend title
	Sort   any      `json:"sort,omitempty"`  // explicit category order (e.g. connection counts ascending)
	Scale  *vlScale `json:"scale,omitempty"`
	Legend any      `json:"legend,omitempty"` // object or nil (nil hides the legend)
	Axis   *vlAxis  `json:"axis,omitempty"`
}

type vlScale struct {
	Domain  []string `json:"domain,omitempty"`
	Range   []string `json:"range,omitempty"`
	Padding *float64 `json:"padding,omitempty"` // inset the first/last point so an edge marker/label does not overflow
}

type vlAxis struct {
	Title      any `json:"title"`                // may be nil to suppress
	LabelAngle any `json:"labelAngle,omitempty"` // rotate tick labels (faceted x = connection counts)
}

type vlLayer struct {
	Mark      any           `json:"mark"`             // string ("bar") or vlMark (rule/tick with size)
	Params    []vlParam     `json:"params,omitempty"` // legend selections live on one layer (see chartFor)
	Transform []vlTransform `json:"transform,omitempty"`
	Encoding  vlEncoding    `json:"encoding"`
}

// vlTransform is a filter (bound cap-tick layer) or a calculate that derives a field
// (raw ns -> readable-unit valueDisp). Exactly one form is set.
type vlTransform struct {
	Filter    string `json:"filter,omitempty"`
	Calculate string `json:"calculate,omitempty"`
	As        string `json:"as,omitempty"`
}

type vlMark struct {
	Type      string `json:"type"`
	Size      int    `json:"size,omitempty"`
	Thickness int    `json:"thickness,omitempty"`
	Point     bool   `json:"point,omitempty"` // draw point markers on a line mark
}

type vlConfig struct {
	View vlViewConfig `json:"view"`
}

type vlViewConfig struct {
	Stroke any `json:"stroke"` // nil -> no view border
}

// panelLibs returns a panel's present libraries in model-column order: their display
// labels (the chart legend and color domain) and their colors, aligned
func panelLibs(columns []string, rows []chartRow, libColors map[string]string) (labels, colors []string) {
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Lib] = true
	}
	for _, key := range columns {
		if !seen[key] {
			continue
		}
		c, ok := libColors[key]
		if !ok {
			c = defaultLibColor // unknown-key fallback (should not happen for present libs)
		}
		labels = append(labels, libLabel(key))
		colors = append(colors, c)
	}
	return labels, colors
}

// chartFor is the generic grouped-bar builder for one (table, group): x = row label,
// xOffset = library, y = value, plus a rule CI layer. ok=false when the group has zero
// chart-eligible cells. The "points" dataset ships empty; the client pushes rows -
// raw values, or each value divided by its row's baseline when relative is set.
func chartFor(wv WorkloadView, tbl MetricTable, grp string, libGroups map[string]string, libColors map[string]string, relative bool) (vlSpec, bool) {
	// A nil libGroups with grp=="" selects every column (the whole-table chart the tests use)
	members := make(map[string]bool, len(wv.Columns))
	for _, key := range wv.Columns {
		if libGroups[key] == grp {
			members[key] = true
		}
	}
	rows := chartRowsFor(tbl, wv.Columns, members)
	if len(rows) == 0 {
		return vlSpec{}, false
	}

	labels, colors := panelLibs(wv.Columns, rows, libColors)

	// A duration metric (*_ns) plots raw ns as unlabeled billions; scale the panel to one
	// readable time unit (its max, ns/us/ms ladder) via a spec-level calculate so bars,
	// cap-ticks, and CI move together. The client keeps pushing raw ns. A relative panel
	// plots unitless multiples, so it carries no time scaling.
	valField, loField, hiField := "value", "ciLo", "ciHi"
	valFmt := ",.4r"
	scaledUnit := ""
	var scaleTransforms []vlTransform
	if isDurationMetric(tbl.Metric.Metric) && !relative {
		unit, factor := durationUnit(maxRowValue(rows))
		scaledUnit = unit
		valFmt = ",.4~r" // scaled values sit in [1,10000); trim trailing zeros
		if factor != 1 {
			div := strconv.FormatFloat(factor, 'f', -1, 64)
			valField, loField, hiField = "valueDisp", "ciLoDisp", "ciHiDisp"
			scaleTransforms = []vlTransform{
				{Calculate: "datum.value / " + div, As: valField},
				{Calculate: "datum.ciLo / " + div, As: loField},
				{Calculate: "datum.ciHi / " + div, As: hiField},
			}
		}
	}
	// The y-axis carries only the unit; the metric name lives in the title. A relative
	// panel's hovered value is the cell's own multiple, so it needs no format of its own.
	unitLabel := chartUnit(tbl.Metric, scaledUnit)
	if relative {
		unitLabel, valFmt = relativeUnit, ""
	}

	// Title by the panel's own metric, not wv.Title (the headline name would mislabel
	// every supporting panel as "throughput")
	title := chartTitle(wv.Key, tbl.Metric.Label, grp, relative)

	layers := chartBarLayers(valField, loField, hiField, unitLabel, valFmt, relative)
	color := &vlField{Field: "lib", Type: "nominal", Scale: &vlScale{Domain: labels, Range: colors}, Legend: map[string]any{"title": "library"}}
	opacity := chartOpacity()

	spec := vlSpec{
		Schema:     "https://vega.github.io/schema/vega-lite/v6.json",
		Title:      title,
		Background: "transparent",
		// Values is a non-nil empty slice so it marshals as [], never null
		Data:      vlNamedData{Name: "points", Values: []chartRow{}},
		Transform: scaleTransforms,
		Config:    vlConfig{View: vlViewConfig{Stroke: nil}},
	}

	// Varying both size and conns facets by size: each size is its own linear sub-plot
	// (per-size y-scale, bars from zero) so the comparison is not compressed by one shared
	// axis. Varying only one axis stays a single chart.
	sizes := sortedSizeLabels(rows)
	conns := sortedConns(rows)
	if len(sizes) > 1 && len(conns) > 1 {
		// Fixed inner width + top-level Columns wraps the facets into a grid; autosize regrows
		// the empty-at-embed grid once the client pushes data. Columns and inner width are a
		// no-JS fallback - the client refits both to the container.
		spec.Autosize = &vlAutosize{Type: "pad", Resize: true}
		spec.Columns = facetColumns(len(sizes))
		spec.Facet = &vlFacet{Field: "sizeLabel", Type: "nominal", Sort: sizes, Header: &vlHeader{Title: nil, LabelFontWeight: "bold"}}
		spec.Spec = &vlInnerSpec{
			Width:  200,
			Height: 150,
			Encoding: vlEncoding{
				X:       &vlField{Field: "conns", Type: "nominal", Sort: conns, Axis: &vlAxis{Title: "conns", LabelAngle: -90}},
				XOffset: &vlField{Field: "lib", Type: "nominal"},
				Color:   color,
				Opacity: opacity,
			},
			Layer: layers,
		}
		// Per-facet y keeps a small-payload panel legible. x stays shared - independent x
		// collapses the xOffset bars to a hairline (a Vega-Lite facet+offset quirk)
		spec.Resolve = &vlResolve{Scale: map[string]string{"y": "independent"}}
		return spec, true
	}

	spec.Width = "container"
	spec.Height = 380
	// fit-x holds the width to the container (plain pad would grow the y-axis + legend chrome
	// outside it and overflow); resize re-pads the height once the client pushes rows, else
	// the rotated x-labels that only appear with data overflow the embed-time height and clip
	spec.Autosize = &vlAutosize{Type: "fit-x", Resize: true}
	spec.Encoding = &vlEncoding{
		X:       &vlField{Field: "grp", Type: "nominal", Axis: &vlAxis{Title: nil}},
		XOffset: &vlField{Field: "lib", Type: "nominal"},
		Color:   color,
		Opacity: opacity,
	}
	spec.Layer = layers
	return spec, true
}

// summaryChartFor builds one per-group overview: a line per library of the headline
// metric over the group's sweep axis (payload size when it varies, else connection
// count), the other axis collapsed to a median in the client. ok=false when the group's
// headline table has nothing to sweep. relative builds the baseline-multiple notation
func summaryChartFor(wv WorkloadView, grp string, libGroups, libColors map[string]string, relative bool) (vlSpec, string, bool) {
	if len(wv.Tables) == 0 || wv.MixedIdleTCPKeepAlive || wv.MixedMethods {
		return vlSpec{}, "", false
	}
	tbl := wv.Tables[0] // headline
	members := make(map[string]bool, len(wv.Columns))
	for _, key := range wv.Columns {
		if libGroups[key] == grp {
			members[key] = true
		}
	}
	rows := chartRowsFor(tbl, wv.Columns, members)
	if len(rows) == 0 {
		return vlSpec{}, "", false
	}

	sizes := sortedSizeLabels(rows)
	conns := sortedConns(rows)
	var sweep, xField, xTitle string
	var xSort any
	switch {
	case len(sizes) > 1:
		sweep, xField, xTitle, xSort = "size", "sizeLabel", "payload size", sizes
	case len(conns) > 1:
		sweep, xField, xTitle, xSort = "conns", "conns", "conns", conns
	default:
		return vlSpec{}, "", false
	}

	labels, colors := panelLibs(wv.Columns, rows, libColors)

	// The medians are <= the raw plot max, so choosing the time unit from the raw max
	// is safe. The client pushes raw medians as "value"; the transform scales them.
	valField, valFmt := "value", ",.4r"
	scaledUnit := ""
	var scaleTransforms []vlTransform
	if isDurationMetric(tbl.Metric.Metric) && !relative {
		unit, factor := durationUnit(maxRowValue(rows))
		scaledUnit = unit
		valFmt = ",.4~r"
		if factor != 1 {
			valField = "valueDisp"
			scaleTransforms = []vlTransform{{Calculate: "datum.value / " + strconv.FormatFloat(factor, 'f', -1, 64), As: valField}}
		}
	}
	unitLabel := chartUnit(tbl.Metric, scaledUnit)
	if relative {
		unitLabel, valFmt = relativeUnit, relativeSummaryFormat
	}

	title := chartTitle(wv.Key, tbl.Metric.Label, grp, relative)

	edgePad := 0.05 // keep the first/last point + its tick label inside the container
	spec := vlSpec{
		Schema:     "https://vega.github.io/schema/vega-lite/v6.json",
		Title:      title,
		Background: "transparent",
		Data:       vlNamedData{Name: "points", Values: []chartRow{}},
		Transform:  scaleTransforms,
		Config:     vlConfig{View: vlViewConfig{Stroke: nil}},
		Width:      "container",
		Height:     360,
		// Empty at embed: the y-axis extent (0..max) and its label widths are only known
		// once the client pushes rows, so resize re-pads the SVG then. Without it the wide
		// y-labels and the x-axis title overflow the embed-time bounds and clip.
		Autosize: &vlAutosize{Type: "pad", Resize: true},
		Encoding: &vlEncoding{
			X:       &vlField{Field: xField, Type: "nominal", Sort: xSort, Scale: &vlScale{Padding: &edgePad}, Axis: &vlAxis{Title: xTitle}},
			Color:   &vlField{Field: "lib", Type: "nominal", Scale: &vlScale{Domain: labels, Range: colors}, Legend: map[string]any{"title": "library"}},
			Opacity: chartOpacity(),
		},
		Layer: summaryLineLayers(valField, unitLabel, valFmt, xField, xTitle, anyBound(rows)),
	}
	return spec, sweep, true
}

// anyBound reports whether any cell this panel charts is a sound one-sided bound. It is
// read off the model's rows, not off the notation or the shown set, because the reader can
// change both: a panel that declares the bound fields in one notation and not the other
// would disclose a bound point only from one side of the values switch.
func anyBound(rows []chartRow) bool {
	for _, r := range rows {
		if r.Bound != "" {
			return true
		}
	}
	return false
}

// summaryLineLayers builds legend selections and the summary point tooltip.
// The client fills "cmp" through medianRatio. summaryGapTitle describes its scope.
// Panels with bounds add a cap tick and the collapsed point's bound-row count.
func summaryLineLayers(valField, unitLabel, valFmt, xField, xTitle string, bounded bool) []vlLayer {
	tips := []vlTooltipField{
		{Field: "lib", Type: "nominal", Title: "library"},
		{Field: xField, Type: "nominal", Title: xTitle},
		{Field: valField, Type: "quantitative", Title: unitLabel, Format: valFmt},
		{Field: "cmp", Type: "nominal", Title: summaryGapTitle},
	}
	if bounded {
		tips = append(tips, vlTooltipField{Field: boundRowsField, Type: "nominal", Title: summaryBoundTitle})
	}
	layers := []vlLayer{{
		Mark: vlMark{Type: "line", Point: true},
		Params: []vlParam{
			{Name: "hoverLib", Select: vlSelect{Type: "point", Fields: []string{"lib"}, On: "pointerover", Clear: "pointerout"}, Bind: map[string]any{"legend": "pointerover"}},
			{Name: "isoLib", Select: vlSelect{Type: "point", Fields: []string{"lib"}, Toggle: "true"}, Bind: "legend"},
		},
		Encoding: vlEncoding{
			Y:       &vlField{Field: valField, Type: "quantitative", Title: unitLabel},
			Tooltip: tips,
		},
	}}
	if bounded {
		layers = append(layers, boundCapTick(valField))
	}
	return layers
}

// boundCapTick is the layer that marks a bound figure at the value it was measured at -
// the one place the "a bound draws a cap" rule lives, so the summary points and the detail
// bars cannot come to mark it differently or on different data
func boundCapTick(valField string) vlLayer {
	return vlLayer{
		Mark:      vlMark{Type: "tick", Size: 14, Thickness: 2},
		Transform: []vlTransform{{Filter: boundTest}},
		Encoding:  vlEncoding{Y: &vlField{Field: valField, Type: "quantitative"}},
	}
}

// chartOpacity is the shared whole-mark opacity so a library dims as one unit. Tiers,
// first match wins: isolated-in -> 1, isolation-active-else -> 0.05, hovered -> 1,
// hover-active-else -> 0.25, default -> 1. Arms 2 and 4 test the selection signal, not
// the datum, so "a selection is active" is detected regardless of which datum.
func chartOpacity() *vlParamOpacity {
	empifalse := false
	return &vlParamOpacity{
		Condition: []vlParamCondition{
			{Param: "isoLib", Empty: &empifalse, Value: 1.0},
			{Test: "isoLib.lib && isoLib.lib.length > 0", Value: 0.05},
			{Param: "hoverLib", Empty: &empifalse, Value: 1.0},
			{Test: "hoverLib.lib && hoverLib.lib.length > 0", Value: 0.25},
		},
		Value: 1.0,
	}
}

// chartBarLayers builds the three shared layers (grouped bar, bound cap-tick, CI rule).
// The two legend-bound selections live on the single bar layer, not top-level (a layered
// spec would duplicate the signals - "Duplicate signal name").
//
// relative swaps the hovered value for the cell's own precomputed multiple: a bar is a table
// cell, and the two must state one string.
func chartBarLayers(valField, loField, hiField, unitLabel, valFmt string, relative bool) []vlLayer {
	value := vlTooltipField{Field: valField, Type: "quantitative", Title: unitLabel, Format: valFmt}
	if relative {
		value = vlTooltipField{Field: relTextField, Type: "nominal", Title: relTextTitle}
	}
	return []vlLayer{
		{
			Mark: "bar",
			Params: []vlParam{
				{Name: "hoverLib", Select: vlSelect{Type: "point", Fields: []string{"lib"}, On: "pointerover", Clear: "pointerout"}, Bind: map[string]any{"legend": "pointerover"}},
				{Name: "isoLib", Select: vlSelect{Type: "point", Fields: []string{"lib"}, Toggle: "true"}, Bind: "legend"},
			},
			Encoding: vlEncoding{
				Y: &vlField{Field: valField, Type: "quantitative", Title: unitLabel},
				Tooltip: []vlTooltipField{
					{Field: "lib", Type: "nominal", Title: "library"},
					{Field: "grp", Type: "nominal", Title: "params"},
					value,
				},
				// A bound cell renders as a capped marker (lower fill opacity + dashed
				// stroke), keyed on datum.bound so the distinctness is structural
				FillOpacity: &vlCondEncode{
					Condition: vlCondition{Test: boundTest, Value: 0.45},
					Value:     1.0,
				},
				StrokeDash: &vlCondEncode{
					Condition: vlCondition{Test: boundTest, Value: []int{4, 3}},
					Value:     []int{0},
				},
			},
		},
		boundCapTick(valField),
		{
			// CI as a ranged mark from carried lo/hi, not the errorbar composite (it would
			// re-aggregate raw observations the client lacks)
			Mark:     vlMark{Type: "rule", Size: 2},
			Encoding: vlEncoding{Y: &vlField{Field: loField, Type: "quantitative"}, Y2: &vlField{Field: hiField}},
		},
	}
}

// sortedSizeLabels returns the distinct payload-size labels ordered by byte size (Vega
// would order facets lexically: "1KiB" before "1MiB" before "256KiB")
func sortedSizeLabels(rows []chartRow) []string {
	bytesOf := map[string]int{}
	for _, r := range rows {
		if r.SizeLabel != "" {
			bytesOf[r.SizeLabel] = r.Size
		}
	}
	labels := make([]string, 0, len(bytesOf))
	for l := range bytesOf {
		labels = append(labels, l)
	}
	sort.Slice(labels, func(i, j int) bool { return bytesOf[labels[i]] < bytesOf[labels[j]] })
	return labels
}

// sortedConns returns the distinct connection counts ascending
func sortedConns(rows []chartRow) []int {
	seen := map[int]bool{}
	for _, r := range rows {
		if r.Conns > 0 {
			seen[r.Conns] = true
		}
	}
	out := make([]int, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Ints(out)
	return out
}

// facetColumns is a no-JS fallback: the largest divisor of n up to 4, so the last grid
// row is full and no x-axis floats under an empty cell. A prime n falls back to 4. The
// client overrides this from the live container width.
func facetColumns(n int) int {
	limit := 4
	if n < limit {
		limit = n
	}
	best := 1
	for c := 2; c <= limit; c++ {
		if n%c == 0 {
			best = c
		}
	}
	if best == 1 && n > 1 {
		best = limit
	}
	return best
}

// isDurationMetric reports whether a metric is a nanosecond duration (*_ns)
func isDurationMetric(metric string) bool {
	return strings.HasSuffix(metric, "_ns")
}

// durationUnit picks one readable time unit for a panel from its max, capped at ms (a big
// latency reads as "2400 ms", not "2.4 s"). factor is the ns-per-unit divisor
func durationUnit(maxNs float64) (unit string, factor float64) {
	switch {
	case maxNs >= 1e6:
		return "ms", 1e6
	case maxNs >= 1e3:
		return "µs", 1e3
	default:
		return "ns", 1
	}
}

// maxRowValue is the largest plotted value (raw units), for choosing the time unit
func maxRowValue(rows []chartRow) float64 {
	m := 0.0
	for _, r := range rows {
		if r.Value > m {
			m = r.Value
		}
	}
	return m
}

// Relative bars use each cell's precomputed relText to match relFormat exactly.
// Summary medians have no cell text and use relFormat's coarsest precision:
// three significant digits. The toolbar names the active baseline.
const (
	relativeUnit          = "x baseline"
	relTextField          = "relText"
	relTextTitle          = "multiple of baseline"
	relativeSummaryFormat = ",.3~r"
)

// summaryGapTitle describes the paired-row scope and verdicts computed by
// medianRatio in assets/report.js
const summaryGapTitle = "vs others, median per-row gap over the rows both measured, load-limited rows excluded " +
	"(+ is better); ~tie where the middle row's intervals overlap (either of the two at an even count), " +
	"⚠ where either side is noisy in any of them"

// The summary panel's two bound fields and the test that reads the first. boundField is
// the tag ("floor"/"ceiling"), which is also what the detail bars key their cap on;
// boundRowsField is the count of load-limited rows inside a collapsed median, which only
// a summary point has - a bar is one cell and wears its bound in its own text
const (
	boundField        = "bound"
	boundRowsField    = "boundRows"
	boundTest         = "datum." + boundField + " !== '' && datum." + boundField + " != null"
	summaryBoundTitle = "load-limited rows in this median"
)

// chartTitle names a panel by its own metric, not by the workload headline (which would
// mislabel every supporting panel as "throughput"), plus its group. A relative panel says
// outright that it plots multiples: its y-axis reads "x baseline" while the metric label
// carries a unit, and a title stating a unit the panel does not draw is the one place a
// reader cannot see the two side by side.
func chartTitle(workload, label, grp string, relative bool) string {
	title := workloadNoun(workload) + " " + label
	if relative {
		title += " as a multiple of the baseline"
	}
	return title + " — " + groupChartLabel(grp)
}

// chartUnit is the bare y-axis/tooltip unit: the scaled time unit for a duration metric,
// else the metric's own unit or a per-metric fallback
func chartUnit(md MetricDef, scaledUnit string) string {
	if scaledUnit != "" {
		return scaledUnit
	}
	if md.Unit != "" {
		return md.Unit
	}
	switch md.Metric {
	case "allocs_per_op":
		return "allocs/op"
	case "b_per_op":
		return "B/op"
	case "goroutines_per_conn":
		return "goroutines/conn"
	case "heap_inuse_per_conn", "bytes_per_conn":
		return "B/conn"
	default:
		return ""
	}
}

// chartRowsFor projects a metric table into chart rows, one per cell that carries a Plot
func chartRowsFor(tbl MetricTable, columns []string, members map[string]bool) []chartRow {
	var rows []chartRow
	for _, tr := range tbl.Rows {
		for _, libKey := range columns {
			if members != nil && !members[libKey] {
				continue // this panel only charts its own group
			}
			c, ok := tr.Cells[libKey]
			if !ok || c.Plot == nil {
				continue // structural honesty: no Plot -> no bar
			}
			rows = append(rows, chartRow{
				Group:     tr.Label,
				Lib:       c.Lib,
				Value:     c.Plot.Value,
				CILo:      c.Plot.CILo,
				CIHi:      c.Plot.CIHi,
				Bound:     c.Plot.Bound,
				Size:      tr.Size,
				SizeLabel: tr.SizeLabel,
				Conns:     tr.Conns,
			})
		}
	}
	return rows
}

// groupChartLabel labels a chart's group: a named group labels itself, and the "" trailer
// holds the columns that are in no group
func groupChartLabel(grp string) string {
	if grp == "" {
		return "ungrouped"
	}
	return grp
}

// chartDomID is the stable dom-id slug for a chart panel ("echo-mb-per-sec-event-loop")
func chartDomID(workload, metric, grp string) string {
	return workload + "-" + domSlug(metric, "metric") + "-" + domSlug(grp, "other")
}

// domSlug lowercases and sanitizes a string to [a-z0-9-], falling back to fb when empty
func domSlug(s, fb string) string {
	slug := strings.ToLower(s)
	slug = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			return r
		}
		return '-'
	}, slug)
	slug = strings.Trim(slug, "-")
	if slug == "" {
		return fb
	}
	return slug
}

func chartSpecJSON(wv WorkloadView, tbl MetricTable, grp string, libGroups, libColors map[string]string, relative bool) ([]byte, bool, error) {
	spec, ok := chartFor(wv, tbl, grp, libGroups, libColors, relative)
	if !ok {
		return nil, false, nil
	}
	data, err := json.Marshal(spec)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}
