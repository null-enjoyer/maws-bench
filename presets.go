package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/report"
	"github.com/null-enjoyer/maws-bench/internal/srv"
	"github.com/null-enjoyer/maws-bench/internal/workload"
	"go.yaml.in/yaml/v3"
)

//go:embed presets.yml
var embeddedPresets []byte

// Size is a byte count unmarshaled from a human-readable YAML scalar like "64KiB"
type Size int

func (s *Size) UnmarshalYAML(node *yaml.Node) error {
	n, err := parseSize(node.Value)
	if err != nil {
		return err
	}
	*s = Size(n)
	return nil
}

// Duration is a time.Duration unmarshaled from a Go duration string like "5s"
type Duration time.Duration

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	v, err := time.ParseDuration(node.Value)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", node.Value, err)
	}
	*d = Duration(v)
	return nil
}

// LibList is a provider allow-list that unmarshals from a YAML sequence or the
// scalar keyword "all" (which decodes to nil, meaning every provider)
type LibList []string

func (l *LibList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		if node.Value == "all" {
			*l = nil
			return nil
		}
		return fmt.Errorf("libs: %q invalid (want a list or the keyword \"all\")", node.Value)
	}
	var xs []string
	if err := node.Decode(&xs); err != nil {
		return fmt.Errorf("libs: %w", err)
	}
	*l = xs
	return nil
}

// Preset is a fully resolved benchmark configuration: the global run knobs plus
// the workloads to exercise and the axes each one sweeps
type Preset struct {
	Method methodSpec `yaml:",inline"`
	Name   string     `yaml:"-"` // set during Resolve, not in YAML

	Reps     int      `yaml:"reps"`
	Duration Duration `yaml:"duration"` // measured window per rep
	Warmup   Duration `yaml:"warmup"`

	// The per-group report baselines: the library every value in that group is read
	// against. The --base-epoll / --base-gpc / --base-stream flags override them.
	BaseEpoll  string `yaml:"base_epoll"`
	BaseGPC    string `yaml:"base_gpc"`
	BaseStream string `yaml:"base_stream"`

	Libs      LibList                 `yaml:"libs"`      // nil/"all" = every provider
	Workloads map[string]workloadSpec `yaml:"workloads"` // workload name -> axes to sweep
}

// RateSpec is an offered msgs/sec rate for open-loop workloads: either a single
// scalar applied to every message size, or a {size: rate} map for per-size operating points
type RateSpec struct {
	Scalar int         // scalar form (0 = unset; callers apply the workload default)
	BySize map[int]int // map form, keyed by parsed message size in bytes
}

func (r *RateSpec) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		if err := node.Decode(&r.Scalar); err != nil {
			return fmt.Errorf("rate: %w", err)
		}
		return nil
	case yaml.MappingNode:
		r.BySize = make(map[int]int, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			sz, err := parseSize(node.Content[i].Value)
			if err != nil {
				return fmt.Errorf("rate: %w", err)
			}
			if _, dup := r.BySize[sz]; dup {
				return fmt.Errorf("rate: duplicate size %s", node.Content[i].Value)
			}
			var n int
			if err := node.Content[i+1].Decode(&n); err != nil {
				return fmt.Errorf("rate[%s]: %w", node.Content[i].Value, err)
			}
			r.BySize[sz] = n
		}
		return nil
	}
	return fmt.Errorf("rate: want an int or a {size: rate} map")
}

// For returns the offered rate for size: the per-size map entry if present,
// else the scalar (0 = unset, meaning the workload default)
func (r RateSpec) For(size int) int {
	if v, ok := r.BySize[size]; ok {
		return v
	}
	return r.Scalar
}

// workloadSpec describes the axes a single workload sweeps; unset axes fall back
// to built-in defaults, and not every axis applies to every workload (workloadAxes)
type workloadSpec struct {
	MessageSize      []Size     `yaml:"message-size"`
	Connections      []int      `yaml:"connections"`
	Rate             RateSpec   `yaml:"rate"`   // offered msgs/sec for open-loop workloads (scalar or per-size map)
	Pacing           string     `yaml:"pacing"` // "spread" (default) or "batch"
	Payload          []string   `yaml:"payload"`
	Compression      []string   `yaml:"compression"`        // "raw"/"deflate"
	MaxInflightBytes Size       `yaml:"max-inflight-bytes"` // echo budget: skip size x conns corners above this (0 = unbounded)
	Reps             int        `yaml:"reps"`               // per-workload override of the run-level reps (0 = inherit)
	Duration         Duration   `yaml:"duration"`           // per-workload override of the run-level measured window (0 = inherit)
	Cells            []cellSpec `yaml:"cells"`              // explicit matrix points replacing the message-size x connections grid
}

// cellSpec is one explicit matrix point in a workload's cells: list. Payload and
// compression still cross-product over each cell; an unset field falls back to
// the same default as the corresponding sweep axis (cell rate additionally falls
// back to the workload-level scalar rate first).
type cellSpec struct {
	MessageSize Size `yaml:"message-size"`
	Connections int  `yaml:"connections"`
	Rate        int  `yaml:"rate"`
}

// workloadAxes lists the axis keys valid per workload; others are rejected
var workloadAxes = map[string][]string{
	"echo":      {"message-size", "connections", "payload", "compression", "max-inflight-bytes", "reps", "duration", "cells"},
	"broadcast": {"message-size", "connections", "rate", "payload", "compression", "reps", "duration", "cells"},
	"latency":   {"message-size", "connections", "rate", "pacing", "payload", "compression", "reps", "duration", "cells"},
	"churn":     {"connections", "reps", "duration", "cells"},
	"idle":      {"connections", "reps", "duration", "cells"},
}

// workloadCellKeys lists the keys valid inside one cells: entry per workload -
// the point axes only, since run knobs and cross-product axes stay at the
// workload level
var workloadCellKeys = map[string][]string{
	"echo":      {"message-size", "connections"},
	"broadcast": {"message-size", "connections", "rate"},
	"latency":   {"message-size", "connections", "rate"},
	"churn":     {"connections"},
	"idle":      {"connections"},
}

// presetSet is a catalog of presets in raw (pre-resolution) YAML form, keyed by
// name, plus the global chart palette shared by every preset
type presetSet struct {
	raw    map[string]map[string]any
	colors map[string]string // provider key -> #rrggbb, the report's chart palette
	source string            // path of the external file merged in, if any
}

// presetDoc is one parsed presets.yml document: the preset catalog and its
// sibling `colors:` palette, which is global config and not part of any preset
type presetDoc struct {
	Presets map[string]map[string]any `yaml:"presets"`
	Colors  map[string]string         `yaml:"colors"`
}

// loadPresets overlays the embedded built-ins with an external presets.yml
// (externalPath, else ./presets.yml if present). Presets merge by name (an
// external entry replaces the built-in of the same name), colors overlay per
// provider (an external file setting one provider keeps the built-in color of
// every other).
func loadPresets(externalPath string) (*presetSet, error) {
	base, err := parsePresetsDoc(embeddedPresets)
	if err != nil {
		return nil, fmt.Errorf("embedded presets.yml: %w", err)
	}
	path := externalPath
	if path == "" {
		if _, statErr := os.Stat("presets.yml"); statErr == nil {
			path = "presets.yml"
		}
	}
	if path != "" {
		b, rdErr := os.ReadFile(path)
		if rdErr != nil {
			return nil, fmt.Errorf("--presets %s: %w", path, rdErr)
		}
		ext, parseErr := parsePresetsDoc(b)
		if parseErr != nil {
			return nil, fmt.Errorf("%s: %w", path, parseErr)
		}
		for name, p := range ext.Presets {
			base.Presets[name] = p
		}
		for key, hex := range ext.Colors {
			base.Colors[key] = hex
		}
	}
	return &presetSet{raw: base.Presets, colors: base.Colors, source: path}, nil
}

// parsePresetsDoc unmarshals a presets.yml document: the `presets:` catalog and
// the optional sibling `colors:` palette, which is validated here so a bad hex or
// a misspelled provider fails at load instead of being ignored. A document with
// neither section is a mistake, not an empty catalog.
func parsePresetsDoc(b []byte) (presetDoc, error) {
	var doc presetDoc
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return presetDoc{}, err
	}
	if doc.Presets == nil && doc.Colors == nil {
		return presetDoc{}, fmt.Errorf("no `presets:` or `colors:` section")
	}
	if err := validateColors(doc.Colors); err != nil {
		return presetDoc{}, err
	}
	if doc.Presets == nil {
		doc.Presets = map[string]map[string]any{}
	}
	if doc.Colors == nil {
		doc.Colors = map[string]string{}
	}
	return doc, nil
}

// hexColorRe matches the #rrggbb form every `colors:` value must take
var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// validateColors checks the palette against the provider registry: an unknown key
// is a typo whose color would silently never reach a chart, and a value that is
// not #rrggbb would reach the chart spec as a broken color
func validateColors(colors map[string]string) error {
	valid := map[string]bool{}
	for _, k := range srv.Keys() {
		valid[k] = true
	}
	keys := make([]string, 0, len(colors))
	for k := range colors {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !valid[key] {
			return fmt.Errorf("colors: unknown provider %q (valid: %s)", key, strings.Join(srv.Keys(), " "))
		}
		if !hexColorRe.MatchString(colors[key]) {
			return fmt.Errorf("colors: %s: %q invalid (want a #rrggbb hex color)", key, colors[key])
		}
	}
	return nil
}

// Colors returns the global chart palette as a copy: provider key -> #rrggbb, fed
// to the report as report.Options.Colors. A provider absent here has no configured
// color and the report falls back to gray.
func (s *presetSet) Colors() map[string]string {
	out := make(map[string]string, len(s.colors))
	for k, v := range s.colors {
		out[k] = v
	}
	return out
}

// Names returns the preset names in sorted order
func (s *presetSet) Names() []string {
	out := make([]string, 0, len(s.raw))
	for k := range s.raw {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// rawPreset returns the raw mapping for name
func (s *presetSet) rawPreset(name string) (map[string]any, error) {
	raw, ok := s.raw[name]
	if !ok {
		return nil, fmt.Errorf("preset %q: not found (available: %s)", name, strings.Join(s.Names(), " "))
	}
	return raw, nil
}

// Resolve produces the typed Preset for name: raw axes checked, strict decode
// (unknown fields rejected), then semantic validation
func (s *presetSet) Resolve(name string) (Preset, error) {
	raw, err := s.rawPreset(name)
	if err != nil {
		return Preset{}, err
	}
	if err := validateRawWorkloads(name, raw); err != nil {
		return Preset{}, err
	}
	b, err := yaml.Marshal(raw)
	if err != nil {
		return Preset{}, fmt.Errorf("preset %q: %w", name, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var p Preset
	if err := dec.Decode(&p); err != nil {
		return Preset{}, fmt.Errorf("preset %q: %w", name, err)
	}
	p.Name = name
	if err := p.validate(); err != nil {
		return Preset{}, err
	}
	return p, nil
}

// RawYAML re-serializes the preset as a YAML block keyed by name, for embedding
// in reports so run parameters travel with results. Overrides are stamped over the
// catalog values, so the copy in a results dir records what the run actually used
// (a flag override included) and `bench report <dir>` reads it back.
func (s *presetSet) RawYAML(name string, overrides map[string]any) (string, error) {
	raw, err := s.rawPreset(name)
	if err != nil {
		return "", err
	}
	merged := make(map[string]any, len(raw)+len(overrides))
	for k, v := range raw {
		merged[k] = v
	}
	for k, v := range overrides {
		merged[k] = v
	}
	b, err := marshalCompact(map[string]any{name: merged})
	if err != nil {
		return "", fmt.Errorf("preset %q: %w", name, err)
	}
	return string(b), nil
}

// presetBaselines reads the per-group baselines from a results dir's preset.yml -
// the reference point recorded with the run. A file that predates the fields (or
// does not parse) resolves nothing, and the flags must supply them.
func presetBaselines(path string) (epoll, gpc, stream string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", ""
	}
	var doc map[string]struct {
		BaseEpoll  string `yaml:"base_epoll"`
		BaseGPC    string `yaml:"base_gpc"`
		BaseStream string `yaml:"base_stream"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return "", "", ""
	}
	names := make([]string, 0, len(doc))
	for name := range doc {
		names = append(names, name)
	}
	sort.Strings(names) // a run dir holds one preset; sorting keeps a hand-edited file stable
	for _, name := range names {
		if p := doc[name]; p.BaseEpoll != "" || p.BaseGPC != "" || p.BaseStream != "" {
			return p.BaseEpoll, p.BaseGPC, p.BaseStream
		}
	}
	return "", "", ""
}

// marshalCompact renders v as YAML with scalar-only sequences (the axis lists:
// message-size, connections, payload, ...) kept on one line in flow style, so a
// resolved preset reads like the hand-written presets.yml instead of exploding
// every array to a block list
func marshalCompact(v any) ([]byte, error) {
	var node yaml.Node
	if err := node.Encode(v); err != nil {
		return nil, err
	}
	flowScalarSeqs(&node)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&node); err != nil {
		return nil, err
	}
	_ = enc.Close()
	return padFlowBrackets(buf.Bytes()), nil
}

// padFlowBrackets adds an inner space to non-empty flow collections so they read
// [ 100, 1000 ] and { rate: 500 } like the hand-written presets.yml, not the
// encoder's [100, 1000] / {rate: 500}. Scalar values in a resolved preset never
// contain brackets or braces, so a document-wide pass is safe.
var flowSeqRe = regexp.MustCompile(`([\[{])([^\[\]{}\n]+)([\]}])`)

func padFlowBrackets(b []byte) []byte {
	return flowSeqRe.ReplaceAllFunc(b, func(m []byte) []byte {
		inner := bytes.TrimSpace(m[1 : len(m)-1])
		out := make([]byte, 0, len(inner)+4)
		out = append(out, m[0], ' ')
		out = append(out, inner...)
		return append(out, ' ', m[len(m)-1])
	})
}

// flowScalarSeqs walks the node tree and switches any sequence whose elements
// are all scalars to flow style ([a, b, c]); a sequence of scalar-valued
// mappings (a cells: list) keeps block style but flows each entry so a cell
// reads { message-size: 64B, connections: 30000 } on one line
func flowScalarSeqs(n *yaml.Node) {
	if n.Kind == yaml.SequenceNode {
		allScalar := true
		for _, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				allScalar = false
				break
			}
		}
		if allScalar {
			n.Style = yaml.FlowStyle
		} else {
			for _, c := range n.Content {
				if c.Kind == yaml.MappingNode && allScalarValues(c) {
					c.Style = yaml.FlowStyle
				}
			}
		}
	}
	for _, c := range n.Content {
		flowScalarSeqs(c)
	}
}

// allScalarValues reports whether every value in a mapping node is a scalar
func allScalarValues(m *yaml.Node) bool {
	for i := 1; i < len(m.Content); i += 2 {
		if m.Content[i].Kind != yaml.ScalarNode {
			return false
		}
	}
	return true
}

// validateRawWorkloads checks, before typed decoding, that the preset defines at
// least one workload and that every workload name and axis key is known
func validateRawWorkloads(name string, raw map[string]any) error {
	wlAny, ok := raw["workloads"]
	if !ok || wlAny == nil {
		return fmt.Errorf("preset %q: no workloads defined", name)
	}
	wlMap, ok := wlAny.(map[string]any)
	if !ok {
		return fmt.Errorf("preset %q: workloads must be a map of workload-name -> axes", name)
	}
	for wl, axesAny := range wlMap {
		allow, known := workloadAxes[wl]
		if !known {
			return fmt.Errorf("preset %q: unknown workload %q (valid: %s)",
				name, wl, strings.Join(workload.Keys(), " "))
		}
		if axesAny == nil {
			continue
		}
		axes, ok := axesAny.(map[string]any)
		if !ok {
			return fmt.Errorf("preset %q: workload %q must be a map of axes", name, wl)
		}
		for k := range axes {
			if !inSlice(allow, k) {
				return fmt.Errorf("preset %q: workload %q does not support %q (valid: %s)",
					name, wl, k, strings.Join(allow, ", "))
			}
		}
		if cellsAny, ok := axes["cells"]; ok {
			if err := validateRawCells(name, wl, cellsAny); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateRawCells checks a workload's cells: value before typed decoding: a
// non-empty list of maps whose keys are point axes valid for that workload
func validateRawCells(name, wl string, cellsAny any) error {
	list, ok := cellsAny.([]any)
	if !ok {
		return fmt.Errorf("preset %q: workload %q cells must be a list of {axis: value} maps", name, wl)
	}
	if len(list) == 0 {
		return fmt.Errorf("preset %q: workload %q cells must not be empty", name, wl)
	}
	allow := workloadCellKeys[wl]
	for i, cAny := range list {
		cm, ok := cAny.(map[string]any)
		if !ok {
			return fmt.Errorf("preset %q: workload %q cells[%d]: must be an {axis: value} map", name, wl, i)
		}
		for k := range cm {
			if !inSlice(allow, k) {
				return fmt.Errorf("preset %q: workload %q cells[%d] does not support %q (valid: %s)",
					name, wl, i, k, strings.Join(allow, ", "))
			}
		}
	}
	return nil
}

// ResolvedYAML returns name's definition re-encoded as a presets.yml document
func (s *presetSet) ResolvedYAML(name string) ([]byte, error) {
	raw, err := s.rawPreset(name)
	if err != nil {
		return nil, err
	}
	return marshalCompact(map[string]any{"presets": map[string]any{name: raw}})
}

// validate checks the typed preset's semantics: positive reps and duration,
// known providers and payloads, valid compression and pacing, and consistent
// rate specs
func (p Preset) validate() error {
	if _, err := resolveMethod(methodSpec{}, p.Method); err != nil {
		return fmt.Errorf("preset %q: %w", p.Name, err)
	}
	// A missing reps/duration decodes to zero, which would run the cell zero
	// times (or for no measured window) and produce an empty report; reject it so
	// the misconfiguration surfaces instead of a silent no-op
	if p.Reps <= 0 {
		return fmt.Errorf("preset %q: reps must be > 0", p.Name)
	}
	if p.Duration <= 0 {
		return fmt.Errorf("preset %q: duration must be > 0", p.Name)
	}
	validPayload := map[string]bool{}
	for _, k := range payload.All {
		validPayload[string(k)] = true
	}
	validLib := map[string]bool{}
	for _, k := range srv.Keys() {
		validLib[k] = true
	}
	for _, l := range p.Libs {
		if !validLib[l] {
			return fmt.Errorf("preset %q: libs: unknown library %q (valid: %s)", p.Name, l, strings.Join(srv.Keys(), " "))
		}
	}
	// The report baselines are checked here like every other field: a typo caught at
	// load is a typo the operator sees now, instead of one that runs, is stamped into
	// a results dir, and only surfaces on some later run that happens to include that
	// group
	if err := report.ValidateBaselineFields(report.Options{
		BaseEpoll: p.BaseEpoll, BaseGPC: p.BaseGPC, BaseStream: p.BaseStream,
	}); err != nil {
		return fmt.Errorf("preset %q: %w", p.Name, err)
	}
	for wl, spec := range p.Workloads {
		if spec.Reps < 0 {
			return fmt.Errorf("preset %q: workload %q reps: must be non-negative (0 = inherit)", p.Name, wl)
		}
		if spec.Duration < 0 {
			return fmt.Errorf("preset %q: workload %q duration: must be non-negative (0 = inherit)", p.Name, wl)
		}
		if len(spec.Cells) > 0 {
			// cells is the explicit alternative to the swept grid; mixing the two
			// forms would leave the intended matrix ambiguous
			if len(spec.MessageSize) > 0 || len(spec.Connections) > 0 {
				return fmt.Errorf("preset %q: workload %q: cells replaces the message-size/connections axis lists; use one form", p.Name, wl)
			}
			if spec.Rate.BySize != nil {
				return fmt.Errorf("preset %q: workload %q: cells cannot combine with a per-size rate map; set rate per cell", p.Name, wl)
			}
			for i, c := range spec.Cells {
				if c.Connections < 0 {
					return fmt.Errorf("preset %q: workload %q cells[%d]: connections must be non-negative", p.Name, wl, i)
				}
				if c.Rate < 0 {
					return fmt.Errorf("preset %q: workload %q cells[%d]: rate must be non-negative", p.Name, wl, i)
				}
			}
		}
		for _, c := range spec.Payload {
			if !validPayload[c] {
				return fmt.Errorf("preset %q: workload %q payload: unknown payload %q", p.Name, wl, c)
			}
		}
		for _, v := range spec.Compression {
			if v != "raw" && v != "deflate" {
				return fmt.Errorf("preset %q: workload %q compression: %q invalid (want raw and/or deflate)", p.Name, wl, v)
			}
		}
		if !workload.ValidPacing(spec.Pacing) {
			return fmt.Errorf("preset %q: workload %q pacing: %q invalid (want spread or batch)", p.Name, wl, spec.Pacing)
		}
		// Scalar 0 = "unset, use the workload default"; a negative rate would name
		// a rate never offered (the driver clamps <=0)
		if spec.Rate.Scalar < 0 {
			return fmt.Errorf("preset %q: workload %q rate: %d invalid (want a positive rate)", p.Name, wl, spec.Rate.Scalar)
		}
		// The per-size rate map must cover the message-size list exactly with
		// positive rates, so no size silently falls back to the workload default
		if spec.Rate.BySize != nil {
			if len(spec.MessageSize) == 0 {
				return fmt.Errorf("preset %q: workload %q rate: per-size map requires an explicit message-size list", p.Name, wl)
			}
			listed := map[int]bool{}
			for _, s := range spec.MessageSize {
				listed[int(s)] = true
				if _, ok := spec.Rate.BySize[int(s)]; !ok {
					return fmt.Errorf("preset %q: workload %q rate: no entry for message-size %s", p.Name, wl, sizeLabel(int(s)))
				}
			}
			for sz, v := range spec.Rate.BySize {
				if !listed[sz] {
					return fmt.Errorf("preset %q: workload %q rate: entry %s matches no message-size", p.Name, wl, sizeLabel(sz))
				}
				if v <= 0 {
					return fmt.Errorf("preset %q: workload %q rate: %s: %d invalid (want a positive rate)", p.Name, wl, sizeLabel(sz), v)
				}
			}
		}
		if spec.MaxInflightBytes < 0 {
			return fmt.Errorf("preset %q: workload %q max-inflight-bytes: must be non-negative", p.Name, wl)
		}
	}
	return nil
}

func sizesToInts(ss []Size) []int {
	if len(ss) == 0 {
		return nil
	}
	out := make([]int, len(ss))
	for i, s := range ss {
		out[i] = int(s)
	}
	return out
}

// summary returns the one-line description shown by "bench presets"
func (p Preset) summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "reps=%d dur=%s", p.Reps, time.Duration(p.Duration))
	var wls []string
	for _, wl := range runWorkloadOrder {
		if _, ok := p.Workloads[wl]; ok {
			wls = append(wls, wl)
		}
	}
	if len(wls) > 0 {
		fmt.Fprintf(&b, " workloads=%s", strings.Join(wls, ","))
	}
	if len(p.Libs) == 0 {
		b.WriteString(" libs=all")
	} else {
		fmt.Fprintf(&b, " libs=%s", strings.Join(p.Libs, ","))
	}
	return b.String()
}
