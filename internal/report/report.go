// Package report aggregates benchmark records into summaries, reports, and regression checks
package report

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/stat"
)

// workloadOrder is the preferred section order for workloads in the report
var workloadOrder = []string{"echo", "broadcast", "latency", "idle", "churn"}

// Options configures a report build; the zero value renders relative values and
// resolves no baseline
type Options struct {
	// BaseEpoll, BaseGPC and BaseStream name the per-group baseline library: the subject
	// of the Results cell and the denominator of every relative value in that group. A
	// group with a present member and no baseline is a build error.
	BaseEpoll  string
	BaseGPC    string
	BaseStream string
	// Absolute renders raw values instead of multiples of the baseline
	Absolute bool
	// Colors is the chart palette (library key -> "#rrggbb") from presets.yml's
	// `colors:` block; a missing key falls back to defaultLibColor
	Colors map[string]string
}

// baselineFor returns the configured baseline library of a group
func (o Options) baselineFor(label string) string {
	switch label {
	case groupEpoll:
		return o.BaseEpoll
	case groupGPC:
		return o.BaseGPC
	case groupStream:
		return o.BaseStream
	}
	return ""
}

// Build reads raw.jsonl from dir, aggregates it, and writes summary.json,
// summary.csv, benchmarks.txt and report.md alongside it (using env.json if present)
func Build(dir string, opts Options) error {
	raw, err := readRaw(filepath.Join(dir, "raw.jsonl"))
	if err != nil {
		return err
	}
	history := readArchivedMethods(dir)
	for i := range raw {
		history.recover(&raw[i].Cell, raw[i].Asymmetry)
		recoverChurnDuration(&raw[i])
		history.recoverChurn(&raw[i].Cell)
	}
	summaries := aggregate(raw)

	env, haveEnv := readEnvFile(filepath.Join(dir, "env.json"))
	presetSpec, _ := os.ReadFile(filepath.Join(dir, "preset.yml"))
	gmp := runtime.GOMAXPROCS(0)
	if haveEnv && env.GOMAXPROCS > 0 {
		gmp = env.GOMAXPROCS
	}

	if err := writeSummaryJSON(filepath.Join(dir, "summary.json"), summaries); err != nil {
		return err
	}
	if err := writeSummaryCSV(filepath.Join(dir, "summary.csv"), summaries); err != nil {
		return err
	}
	if err := writeBenchmarks(filepath.Join(dir, "benchmarks.txt"), summaries, env, gmp); err != nil {
		return err
	}
	// A group that ran needs an explicit reference point, and a report anchored on a
	// guess would be worse than none. The check sits after the machine artifacts are
	// written: they are measurement output and must not be withheld over a
	// presentation setting.
	if _, err := resolveBaselines(presentLibs(summaries), opts); err != nil {
		return err
	}
	// Project makes every ranking/honesty decision once; RenderMarkdown lays the
	// decided model out as Markdown with no stat access
	model := Project(summaries, env, haveEnv, string(presetSpec), opts)
	if err := os.WriteFile(filepath.Join(dir, "report.md"), RenderMarkdown(model), 0o644); err != nil {
		return err
	}
	// report.html is the rich, self-contained offline primary: the same model
	// plus the inlined runtimes and Go-built chart specs
	html, err := RenderHTML(model)
	if err != nil {
		return err
	}
	if len(html) > htmlSizeTripwire {
		// Warn, don't fail: exceeding the size bound is a signal, not an error
		fmt.Fprintf(os.Stderr, "warning: report.html is %d bytes, exceeding the %d-byte self-contained size tripwire\n", len(html), htmlSizeTripwire)
	}
	return os.WriteFile(filepath.Join(dir, "report.html"), html, 0o644)
}

// ValidateBaselineFields checks a preset's declared baselines the way every other preset
// field is checked - at load, against the live grouping - so a typo surfaces to the
// operator who wrote it rather than to a later run that happens to include that group.
// It says nothing about presence: which libraries actually run is a per-run question,
// answered by ValidateBaselines. It takes Options rather than one string per group so a
// caller cannot swap two of them.
func ValidateBaselineFields(opts Options) error {
	for _, grp := range comparisonGroups {
		lib := strings.TrimSpace(opts.baselineFor(grp.label))
		if lib == "" || memberOf(grp, lib) {
			continue
		}
		return fmt.Errorf("%s: %q is not in the %s group%s; %s group members are: %s",
			grp.presetKey, lib, grp.label, otherGroupNote(lib), grp.label, strings.Join(grp.members, ", "))
	}
	return nil
}

// ValidateBaselines checks the baseline options against the libraries a run will
// produce, so a missing or misrouted reference point fails at startup instead of
// after the matrix has run
func ValidateBaselines(libs []string, opts Options) error {
	present := make(map[string]bool, len(libs))
	for _, l := range libs {
		present[l] = true
	}
	_, err := resolveBaselines(present, opts)
	return err
}

// resolveBaselines maps each group with a present member to its baseline library.
// The named library must belong to that group and must have run; there is no
// silent default, so an unresolved group is an error naming its present members.
//
// Which group a named library belongs to is checked before presence is looked at, so a
// misrouted flag or preset field is rejected whether or not that group ran. Skipping the
// check for an absent group would let "bench run" stamp a value into the results dir's
// preset.yml that the preset loader then refuses to read back.
func resolveBaselines(present map[string]bool, opts Options) (map[string]string, error) {
	out := map[string]string{}
	for _, grp := range comparisonGroups {
		lib := strings.TrimSpace(opts.baselineFor(grp.label))
		if lib != "" && !memberOf(grp, lib) {
			return nil, fmt.Errorf("baseline %q (%s / %s) is not in the %s group%s; %s group members are: %s",
				lib, grp.presetKey, grp.flag, grp.label, otherGroupNote(lib), grp.label, strings.Join(grp.members, ", "))
		}
		var members []string
		for _, m := range grp.members {
			if present[m] {
				members = append(members, m)
			}
		}
		if len(members) == 0 {
			continue // a group nobody ran needs no reference point
		}
		// Every branch names both ways the value can be set and what to set it to: the
		// operator who hits this usually never typed the flag it comes from
		set := fmt.Sprintf("set %s: in the preset or pass %s LIB", grp.presetKey, grp.flag)
		switch {
		case lib == "":
			return nil, fmt.Errorf("no baseline for the %s group (members present: %s): %s",
				grp.label, strings.Join(members, ", "), set)
		case !present[lib]:
			return nil, fmt.Errorf("baseline %q (%s / %s) did not run: %s group members this run has are %s; %s",
				lib, grp.presetKey, grp.flag, grp.label, strings.Join(members, ", "), set)
		}
		out[grp.label] = lib
	}
	return out, nil
}

// otherGroupNote names the group a misrouted baseline actually belongs to, so the
// error says where the library went rather than only where it is not
func otherGroupNote(lib string) string {
	if grp, ok := groupOf(lib); ok {
		return fmt.Sprintf(" (it is in %s)", grp.label)
	}
	return " (it is in no group)"
}

// memberOf reports whether a library belongs to a group
func memberOf(grp libGroup, lib string) bool {
	for _, m := range grp.members {
		if m == lib {
			return true
		}
	}
	return false
}

// groupOf returns the group a library key belongs to
func groupOf(lib string) (libGroup, bool) {
	for _, grp := range comparisonGroups {
		for _, m := range grp.members {
			if m == lib {
				return grp, true
			}
		}
	}
	return libGroup{}, false
}

func writeSummaryJSON(path string, summaries []CellSummary) error {
	data, err := json.MarshalIndent(summaries, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// writeSummaryCSV writes one CSV row per (cell, metric), or one bare row per
// cell that produced no metrics
func writeSummaryCSV(path string, summaries []CellSummary) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	w := csv.NewWriter(f)
	defer w.Flush()

	header := []string{
		"lib", "workload", "payload", "size", "conns", "rate", "compress", "pacing", "compression_settings", "latency_method", "idle_tcp_keepalive", "engine_method", "echo_method", "churn_method", "placement", "broadcast_method", "broadcast_fanout", "broadcast_probes",
		"status", "reps", "n_skip", "n_fail", "n_client_bound", "n_server_saturated",
		"metric", "n", "dropped", "median", "mean", "stddev",
		"min", "max", "iqr", "ci_lo", "ci_hi", "cv", "noisy",
	}
	if err := w.Write(header); err != nil {
		return err
	}
	for _, s := range summaries {
		base := []string{
			s.Cell.Lib, s.Cell.Workload, s.Cell.Payload, itoa(s.Cell.Size),
			itoa(s.Cell.Conns), itoa(s.Cell.Rate), strconv.FormatBool(s.Cell.Compress), s.Cell.Pacing, compressionKey(s.Cell), strings.TrimPrefix(latencyMethodKey(s.Cell), "|"),
			s.Cell.IdleTCPKeepAlive, engineMethod(s.Cell), echoMethod(s.Cell), churnMethodLabel(s.Cell), placementMethod(s.Cell), s.Cell.BroadcastMethod, broadcastFanout(s.Cell), itoa(s.Cell.BroadcastProbes),
			s.Status, itoa(s.Reps), itoa(s.NSkip), itoa(s.NFail), itoa(s.NClientBound), itoa(s.NServerSat),
		}
		if len(s.Metrics) == 0 {
			// Blank per metric-section column so the row width matches the header
			row := append(append([]string{}, base...), "", "", "", "", "", "", "", "", "", "", "", "", "")
			if err := w.Write(row); err != nil {
				return err
			}
			continue
		}
		for _, m := range sortedKeys(s.Metrics) {
			su := s.Metrics[m]
			row := append(append([]string{}, base...),
				m, itoa(su.N), itoa(su.Dropped),
				g(su.Median), g(su.Mean), g(su.Stddev), g(su.Min), g(su.Max),
				g(su.IQR), g(su.CILo), g(su.CIHi), g(su.CV), strconv.FormatBool(su.Noisy))
			if err := w.Write(row); err != nil {
				return err
			}
		}
	}
	return nil
}

// marginPct returns the gap between a subject and a rival, always measured from the
// leading side, with the sign saying which side that is: +40% means the subject leads by
// 40%, -40% means the rival does. Measuring from the leader keeps the two directions
// symmetric, so a 1.4x gap reads as 40% whichever library happens to be the subject - a
// deficit stated as a share of the leader would compress every large gap towards -100%
// and understate exactly the cases the baseline loses. ok=false when either side is
// non-positive: no ratio exists there, and a view must say nothing rather than print a 0
// that reads as a dead heat.
func marginPct(subjectVal, targetVal float64, lowerBetter bool) (float64, bool) {
	if subjectVal <= 0 || targetVal <= 0 {
		return 0, false
	}
	lead := subjectVal / targetVal
	if lowerBetter {
		lead = targetVal / subjectVal
	}
	if lead >= 1 {
		return (lead - 1) * 100, true
	}
	return -(1/lead - 1) * 100, true
}

// pctText renders a gap with an explicit sign ("+30%", "-18%"). A gap that would round to
// a whole zero keeps a decimal rather than becoming a signed zero: the sign is the whole
// content of the cell, so "+0%" must mean a genuine dead heat and nothing else.
//
// The rounding is spelled out in double arithmetic rather than left to a format verb
// because the browser's chart tooltip states the same gap and must reproduce it exactly.
// Two formatters (Go's %f and a hand-rolled JS one) would agree on most values and drift
// at the rounding boundary, which is precisely where a gap changes its printed size.
func pctText(pct float64) string {
	if pct == 0 {
		return "+0%"
	}
	sign, mag := "+", pct
	if pct < 0 {
		sign, mag = "-", -pct
	}
	if mag <= 0.5 {
		// One decimal, whole part 0 by construction, so the conversion is bounded
		return sign + "0." + itoa(int(roundHalfUp(mag*10))) + "%"
	}
	return sign + strconv.FormatFloat(roundHalfUp(mag), 'f', -1, 64) + "%"
}

// roundHalfUp rounds a non-negative magnitude to a whole number, halves away from zero
func roundHalfUp(v float64) float64 { return math.Floor(v + 0.5) }

// relText renders a value as a multiple of a baseline value ("x1.30"), plus the
// cell's own bound tag; ok=false when the baseline cannot anchor a ratio
func relText(v, base float64, tag string) (string, bool) {
	if base <= 0 {
		return "", false
	}
	return "x" + relFormat(v/base) + tag, true
}

// relFormat renders a ratio the way "x1.30" states one: two decimals between x0.10 and
// x100, no more than three significant digits outside that range (%g drops a trailing
// zero, so 240000 prints "2.4e+05"). Two decimals carry about three digits only inside
// that window. Above x100 they would claim digits nothing supports (a 22934.65 known to
// three figures at best); below x0.10 they carry one, so "x0.03" would cover every ratio
// from 0.025 to 0.035 - a 29x gap and a 40x one printed alike, with the rounding free to
// flatter either side - and "x0.00" would read as a zero, colliding with the report's own
// below-floor notation.
func relFormat(ratio float64) string {
	if ratio >= 0.1 && ratio < 100 {
		return ftoa(ratio, 2)
	}
	return strconv.FormatFloat(ratio, 'g', 3, 64)
}

// belowStatedResolution reports whether a positive value rounds to nothing at its column's
// ordinary precision - 0.4 against a bytes/conn column that counts whole bytes. formatMetric
// widens such a figure rather than hide it, and the reader-facing reason says "at its
// column's ordinary precision" for that reason: the figure is stated, just not resolved by
// the precision its column is read at, and everything divided by it would inherit that
// rounding as a multiplier
func belowStatedResolution(metric string, v float64) bool {
	return v > 0 && metricText(metric, v) == metricText(metric, 0)
}

// ratioBlocker rejects missing, non-positive, bimodal, below-floor and
// sub-resolution operands. It governs table denominators and both Results operands.
// Callers handle sound bounds: tables reject bound denominators, while Results
// qualifies a bound rival's gap with "or worse".
func ratioBlocker(s CellSummary, metric string) string {
	v, _, ok := rankValue(s, metric)
	if !ok {
		return "produced no value"
	}
	if v <= 0 {
		return "measures 0"
	}
	if su, has := metricSummary(s, metric); has {
		if su.Bimodal {
			return "bimodal"
		}
		if belowMeasurementFloor(s, metric, su) {
			return "below the measurement floor"
		}
	}
	if belowStatedResolution(metric, v) {
		return "rounds to nothing at its column's ordinary precision"
	}
	return ""
}

// relBaseValue applies ratioBlocker and rejects bound denominators.
// Numerators retain their own annotations and remain visible in absolute notation,
// so these denominator restrictions do not apply to them.
func relBaseValue(r rowEntry, base, metric string) (float64, bool) {
	s, present := r.byLib[base]
	if !present || ratioBlocker(s, metric) != "" {
		return 0, false
	}
	v, bound, _ := rankValue(s, metric)
	if bound {
		return 0, false
	}
	return v, true
}

// relTexts renders a cell's value against every candidate baseline of its own
// group (cross-group ratios are not comparable, so they are not offered)
func relTexts(r rowEntry, lib, metric string, v float64, tag string, cols []string) map[string]string {
	grp, ok := groupOf(lib)
	if !ok {
		return nil
	}
	present := map[string]bool{}
	for _, l := range cols {
		present[l] = true
	}
	var out map[string]string
	for _, base := range grp.members {
		if !present[base] {
			continue
		}
		bv, ok := relBaseValue(r, base, metric)
		if !ok {
			continue
		}
		txt, ok := relText(v, bv, tag)
		if !ok {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(grp.members))
		}
		out[base] = txt
	}
	return out
}

// metricPres describes how to present a supporting metric in a table
type metricPres struct {
	metric      string
	label       string
	lowerBetter bool
}

// supportingMetrics returns the secondary metrics shown beneath a workload's
// headline table; the per-workload lists live in workloadCatalog
func supportingMetrics(wl string) []metricPres {
	return catalogEntry(wl).supporting
}

// anyMetricPresent reports whether any cell measured the metric at all, so a table no
// cell produced is skipped. A measured 0 counts as present: idle's goroutines/conn is 0
// exactly where the event-loop runtimes win, and suppressing that table would hide the
// result rather than an absence.
func anyMetricPresent(rows []rowEntry, cols []string, metric string) bool {
	for _, r := range rows {
		for _, lib := range cols {
			if _, _, ok := rankValue(r.byLib[lib], metric); ok {
				return true
			}
		}
	}
	return false
}

// rowEntry is one report row: a parameter combination and the per-library
// summaries that share it
type rowEntry struct {
	cell  result.Cell
	byLib map[string]CellSummary
}

// buildRows groups summaries into sorted rows by non-library parameters and
// reports which parameters vary (so labels can show only the varying ones)
func buildRows(subs []CellSummary) (rows []rowEntry, varying map[string]bool) {
	profiles := map[string]string{}
	ambiguous := map[string]bool{}
	for _, s := range subs {
		key := rowKey(s.Cell)
		libKey := key + "|" + s.Cell.Lib
		profile := compressionKey(s.Cell)
		if previous, ok := profiles[libKey]; ok && previous != profile {
			ambiguous[key] = true
		}
		profiles[libKey] = profile
	}
	// An Engine-only option does not change another provider's method. Keep the
	// ordinary side-by-side row while Engine adapters share one policy at that
	// workload coordinate.
	engines := map[string]string{}
	engineModes := map[string]bool{}
	ambiguousEngine := map[string]bool{}
	for _, s := range subs {
		if !result.EngineProvider(s.Cell.Lib) {
			continue
		}
		rk := rowKey(s.Cell)
		method := engineMethod(s.Cell)
		engineModes[method] = true
		if previous, ok := engines[rk]; ok && method != previous {
			ambiguousEngine[rk] = true
		}
		engines[rk] = method
	}
	idx := map[string]int{}
	for _, s := range subs {
		base := rowKey(s.Cell)
		rk := base
		if ambiguousEngine[base] {
			rk += engineAxis(s.Cell)
		}
		if ambiguous[base] {
			rk += "|" + compressionKey(s.Cell)
		}
		pos, ok := idx[rk]
		if !ok {
			rows = append(rows, rowEntry{cell: s.Cell, byLib: map[string]CellSummary{}})
			pos = len(rows) - 1
			idx[rk] = pos
		}
		rows[pos].byLib[s.Cell.Lib] = s
		if len(engineModes) > 1 && result.EngineProvider(s.Cell.Lib) {
			rows[pos].cell = s.Cell
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, c := rows[i].cell, rows[j].cell
		if a.Size != c.Size {
			return a.Size < c.Size
		}
		if a.Conns != c.Conns {
			return a.Conns < c.Conns
		}
		if a.Payload != c.Payload {
			return a.Payload < c.Payload
		}
		if a.Rate != c.Rate {
			return a.Rate < c.Rate
		}
		if a.Compress != c.Compress {
			return boolLess(a.Compress, c.Compress)
		}
		if a.IdleTCPKeepAlive != c.IdleTCPKeepAlive {
			return a.IdleTCPKeepAlive < c.IdleTCPKeepAlive
		}
		return rowKey(a)+engineAxis(a)+compressionKey(a) < rowKey(c)+engineAxis(c)+compressionKey(c)
	})

	varying = map[string]bool{"engine_method": len(engineModes) > 1}
	if len(ambiguous) > 0 {
		varying["compression_exact"] = true
	}
	payload, size, conns, rate, comp := map[string]bool{}, map[int]bool{}, map[int]bool{}, map[int]bool{}, map[bool]bool{}
	pacing := map[string]bool{}
	compression := map[string]bool{}
	compressionClients := map[string]bool{}
	pinned := map[bool]bool{}
	methods := map[string]bool{}
	idlePolicies := map[string]bool{}
	echoMethods := map[string]bool{}
	churnMethods := map[string]bool{}
	placements := map[string]bool{}
	keepAlives := map[string]bool{}
	broadcasts := map[string]bool{}
	for _, r := range rows {
		payload[r.cell.Payload] = true
		size[r.cell.Size] = true
		conns[r.cell.Conns] = true
		rate[r.cell.Rate] = true
		comp[r.cell.Compress] = true
		compression[compressionCohort(r.cell)] = true
		if client := compressionClientKey(r.cell); client != "" {
			compressionClients[client] = true
		}
		pacing[r.cell.Pacing] = true
		pinned[r.cell.Pinned] = true
		methods[latencyMethodKey(r.cell)] = true
		idlePolicies[idleTransportKey(r.cell)] = true
		echoMethods[echoMethod(r.cell)] = true
		churnMethods[churnMethodKey(r.cell)] = true
		placements[placementMethod(r.cell)] = true
		keepAlives[r.cell.ServerTCPKeepAlive] = true
		broadcasts[broadcastMethod(r.cell)] = true
	}
	if len(payload) > 1 {
		varying["payload"] = true
	}
	if len(size) > 1 {
		varying["size"] = true
	}
	if len(conns) > 1 {
		varying["conns"] = true
	}
	if len(rate) > 1 {
		varying["rate"] = true
	}
	if len(comp) > 1 {
		varying["compress"] = true
	}
	if len(compression) > 1 {
		varying["compression_settings"] = true
	}
	if len(compressionClients) > 1 {
		varying["compression_client"] = true
	}
	if len(pacing) > 1 {
		varying["pacing"] = true
	}
	if len(methods) > 1 {
		varying["latency_method"] = true
	}
	varying["echo_method"] = len(echoMethods) > 1
	varying["churn_method"] = len(churnMethods) > 1
	if len(idlePolicies) > 1 {
		varying["idle_tcp_keepalive"] = true
	}
	if len(pinned) > 1 {
		varying["pinned"] = true
	}
	varying["placement"] = len(placements) > 1
	varying["server_keepalive"] = len(keepAlives) > 1
	varying["broadcast_method"] = len(broadcasts) > 1
	return rows, varying
}

// rowKey identifies a row by every parameter except the library
func rowKey(c result.Cell) string {
	return fmt.Sprintf("%s|%d|%d|%d|%t|%s|%t|%s", c.Payload, c.Size, c.Conns, c.Rate, c.Compress, c.Pacing, c.Pinned, compressionCohort(c)) + latencyMethodKey(c) + idleTransportKey(c) + echoAxis(c) + churnMethodKey(c) + placementAxis(c) + keepAliveAxis(c) + broadcastAxis(c)
}

// fixedParamsCaption describes the parameters held constant across all rows, for
// the "All cells: ..." caption above a multi-row table
func fixedParamsCaption(rows []rowEntry, varying map[string]bool) string {
	if len(rows) == 0 {
		return ""
	}
	c := rows[0].cell
	var parts []string
	if c.Workload == "churn" && !varying["churn_method"] {
		parts = append(parts, churnMethodLabel(c))
	}
	if m := echoMethod(c); m != "" && !varying["echo_method"] {
		parts = append(parts, m)
	}
	if m := broadcastMethod(c); m != "" && !varying["broadcast_method"] {
		parts = append(parts, m)
	}
	if c.LatencyMethod != nil && !varying["latency_method"] {
		parts = append(parts, latencyMethodLabel(c))
	}
	if c.IdleTCPKeepAlive != "" && !varying["idle_tcp_keepalive"] {
		parts = append(parts, idleTransportLabel(c))
	}
	if c.Placement != nil && !varying["placement"] {
		parts = append(parts, placementLabel(c))
	}
	if c.ServerTCPKeepAlive != "" && !varying["server_keepalive"] {
		parts = append(parts, keepAliveLabel(c))
	}
	if !varying["payload"] && c.Payload != "" {
		parts = append(parts, c.Payload)
	}
	if !varying["size"] && c.Size > 0 {
		parts = append(parts, sizeLabel(c.Size))
	}
	if !varying["conns"] && c.Conns > 0 {
		parts = append(parts, fmt.Sprintf("%d conns", c.Conns))
	}
	if !varying["rate"] && c.Rate > 0 {
		parts = append(parts, fmt.Sprintf("%d/s", c.Rate))
	}
	if !varying["compress"] && !varying["compression_settings"] {
		parts = append(parts, compressionLabel(c))
	}
	// Spread is the default and stays silent; only call out fixed batch pacing
	if !varying["pacing"] && c.Pacing == "batch" {
		parts = append(parts, "batch")
	}
	return strings.Join(parts, " · ")
}

// rowLabel builds the leftmost cell of a row from only the varying parameters,
// falling back to payload/size when nothing varies
func rowLabel(c result.Cell, varying map[string]bool) string {
	var parts []string
	if varying["churn_method"] {
		parts = append(parts, churnMethodLabel(c))
	}
	if varying["echo_method"] {
		m := echoMethod(c)
		if m == "" {
			m = "echo method unspecified"
		}
		parts = append(parts, m)
	}
	if varying["broadcast_method"] {
		m := broadcastMethod(c)
		if m == "" {
			m = "broadcast method unrecorded"
		}
		parts = append(parts, m)
	}
	if varying["engine_method"] {
		m := engineMethod(c)
		if result.EngineProvider(c.Lib) && m == "" {
			m = "Engine method unspecified"
		}
		if m != "" {
			parts = append(parts, m)
		}
	}
	if varying["payload"] {
		parts = append(parts, c.Payload)
	}
	if varying["size"] {
		parts = append(parts, sizeLabel(c.Size))
	}
	if varying["conns"] {
		parts = append(parts, fmt.Sprintf("%d conns", c.Conns))
	}
	if varying["rate"] {
		parts = append(parts, fmt.Sprintf("%d/s", c.Rate))
	}
	if varying["compress"] || varying["compression_settings"] {
		parts = append(parts, compressionLabel(c))
	}
	if varying["compression_exact"] && c.Compress {
		parts = append(parts, compressionExactLabel(c))
	}
	if varying["compression_client"] && c.Compress {
		parts = append(parts, compressionClientLabel(c))
	}
	if varying["pacing"] && c.Pacing != "" {
		parts = append(parts, c.Pacing)
	}
	if varying["latency_method"] {
		parts = append(parts, latencyMethodLabel(c))
	}
	if varying["idle_tcp_keepalive"] {
		parts = append(parts, idleTransportLabel(c))
	}
	if varying["placement"] {
		parts = append(parts, placementLabel(c))
	}
	if varying["server_keepalive"] {
		parts = append(parts, keepAliveLabel(c))
	}
	if varying["pinned"] {
		if c.Pinned {
			parts = append(parts, "pinned")
		} else {
			parts = append(parts, "unpinned")
		}
	}
	if len(parts) == 0 {
		parts = append(parts, c.Payload, sizeLabel(c.Size))
		if c.Compress {
			parts = append(parts, compressionLabel(c))
		}
	}
	return strings.Join(parts, " / ")
}

// rowVerdict captures who wins a row and the context needed to qualify the win
// (a client-bound entrant's value is a one-sided bound, not a measured point)
type rowVerdict struct {
	best      string // argbest library across OK and client-bound entrants
	bestBound bool   // the winner's value is a client-bound (lag-pessimistic) bound
	okCount   int    // entrants with a usable OK value
	cbCount   int    // entrants with a usable client-bound bound value
	nonOk     int    // entrants present but unusable (skipped/failed)
}

// rankValue returns a library's ranking value for a metric (OK median, or the
// retained client-bound bound median with bound=true); ok=false means unusable
func rankValue(s CellSummary, metric string) (v float64, bound, ok bool) {
	switch s.Status {
	case "ok":
		if m, has := s.Metrics[metric]; has {
			return m.Median, false, true
		}
	case "client_bound":
		if m, has := s.BoundMetrics[metric]; has {
			return m.Median, true, true
		}
	}
	return 0, false, false
}

// bestOf finds the winning library for a metric across cols, ranking OK and
// client-bound entrants together (a bound is one-sided: truth at least as good)
func bestOf(r rowEntry, cols []string, metric string, lowerBetter bool) rowVerdict {
	var v rowVerdict
	bestVal := 0.0
	for _, lib := range cols {
		s, present := r.byLib[lib]
		if !present {
			continue
		}
		val, bound, ok := rankValue(s, metric)
		if !ok {
			v.nonOk++
			continue
		}
		if bound {
			v.cbCount++
		} else {
			v.okCount++
		}
		if v.best == "" || better(val, bestVal, lowerBetter) {
			bestVal, v.best, v.bestBound = val, lib, bound
		}
	}
	return v
}

// repsAttempted returns how many repetitions the cell recorded across all
// statuses - the denominator for the effective-n annotation
func repsAttempted(s CellSummary) int {
	return s.Reps + s.NSkip + s.NFail + s.NClientBound + s.NServerSat
}

// effNote renders the effective-sample annotation whenever kept-n is below the
// cell's attempted reps (MAD drops and/or non-OK repetitions); empty otherwise
func effNote(su stat.Summary, total int) string {
	if total <= 0 || su.N >= total {
		return ""
	}
	if su.Dropped > 0 {
		if su.N+su.Dropped == total {
			return fmt.Sprintf(" [%d/%d reps filtered]", su.Dropped, total)
		}
		// Filtered outliers and non-OK reps: the filtered count alone would hide the latter
		return fmt.Sprintf(" [%d filtered, n=%d/%d reps]", su.Dropped, su.N, total)
	}
	return fmt.Sprintf(" [n=%d/%d]", su.N, total)
}

// ciSuffix renders the ± half-width with a label honest about the CI method:
// order-statistic CIs at n<=5 are simply the kept-sample min-max range
func ciSuffix(su stat.Summary) string {
	hw := ciHalfWidthPct(su)
	if hw < 1 {
		return ""
	}
	if su.CIKind == stat.CIKindOrderStat {
		return fmt.Sprintf(" ±%.0f%% (range)", hw)
	}
	return fmt.Sprintf(" ±%.0f%%", hw)
}

// Display-only floors for control-plane overhead inside the per-op window
const (
	bPerOpFloorBytes    = 100_000 // ~max observed overhead bytes (2-3x typical)
	allocsPerOpFloorCnt = 600     // ~2x max observed overhead allocs
)

// allocFloorPerOp returns the per-op display floor for a per-op allocation
// metric (window floor / median ops); ok=false for other metrics or without ops
func allocFloorPerOp(s CellSummary, metric string) (float64, bool) {
	var floor float64
	switch metric {
	case "b_per_op":
		floor = bPerOpFloorBytes
	case "allocs_per_op":
		floor = allocsPerOpFloorCnt
	default:
		return 0, false
	}
	ops, ok := s.Metrics["ops"]
	if !ok {
		ops, ok = s.UnderLoadMetrics["ops"] // client-bound cells keep ops here
	}
	if !ok || ops.Median <= 0 {
		return 0, false
	}
	return floor / ops.Median, true
}

// belowMeasurementFloor reports whether a per-op allocation median reconstructs
// to a per-window numerator within control-plane overhead
func belowMeasurementFloor(s CellSummary, metric string, su stat.Summary) bool {
	f, ok := allocFloorPerOp(s, metric)
	return ok && su.Median < f
}

// modeText renders one bimodal mode value, floor-checked individually so a
// mode within control-plane overhead reads ≈0 rather than a noise figure
func modeText(s CellSummary, metric string, v float64) string {
	if f, ok := allocFloorPerOp(s, metric); ok && v < f {
		return flooredMetricText(metric)
	}
	return formatMetric(metric, v)
}

// flooredMetricText renders a below-floor per-op allocation value
func flooredMetricText(metric string) string {
	if metric == "b_per_op" {
		return "≈0 B"
	}
	return "≈0"
}

// metricSummary returns the Summary backing the value rankValue would use (OK
// metrics, or the retained client-bound bound), and whether one was found
func metricSummary(s CellSummary, metric string) (stat.Summary, bool) {
	switch s.Status {
	case "ok":
		m, ok := s.Metrics[metric]
		return m, ok
	case "client_bound":
		m, ok := s.BoundMetrics[metric]
		return m, ok
	}
	return stat.Summary{}, false
}

// ciHalfWidthPct returns the median-CI half-width as a percentage of the median,
// or 0 when the median is non-positive or the CI is degenerate
func ciHalfWidthPct(su stat.Summary) float64 {
	if su.Median <= 0 || su.CIHi < su.CILo {
		return 0
	}
	return (su.CIHi - su.CILo) / 2 / su.Median * 100
}

// trustInterval returns the CI-overlap interval for winner/margin decisions: the
// median CI, widened to span both modes when bimodal. Absent CI collapses to median
func trustInterval(su stat.Summary, median float64) (lo, hi float64) {
	lo, hi = su.CILo, su.CIHi
	if hi < lo || (lo == 0 && hi == 0) {
		lo, hi = median, median
	}
	if su.Bimodal {
		lo = math.Min(lo, su.ModeLo)
		hi = math.Max(hi, su.ModeHi)
	}
	// A drop narrows the kept-only order-statistic CI; widen back to the pre-filter
	// range so a benign drop cannot manufacture a disjoint-interval sole winner
	if su.Dropped > 0 {
		lo = math.Min(lo, su.RawMin)
		hi = math.Max(hi, su.RawMax)
	}
	return lo, hi
}

// rankInterval returns the trust interval on the summary backing a library's
// ranking value; ok=false mirrors rankValue's unusable case
func rankInterval(s CellSummary, metric string) (lo, hi float64, ok bool) {
	v, _, ok := rankValue(s, metric)
	if !ok {
		return 0, 0, false
	}
	su, _ := metricSummary(s, metric)
	lo, hi = trustInterval(su, v)
	return lo, hi, true
}

// rankNoisy reports whether the summary backing a library's ranking value is
// noisy - such a value must never present as a sole winner or clean margin.
//
// Bimodality counts on its own, exactly as stat.Summarize counts it (Noisy = CV over the
// threshold, or bimodal): a mixture median is the least stable value the report holds, and
// asking about the two flags separately would let a summary with one set and not the other
// crown a sole winner the stat layer cannot produce.
func rankNoisy(s CellSummary, metric string) bool {
	su, ok := metricSummary(s, metric)
	return ok && (su.Noisy || su.Bimodal)
}

// rankBounds returns the interval a library's ranking value supports, which is what a tie
// is decided on. A measured cell is its two-sided trust interval. A sound one-sided bound
// is open on the side its truth can move to - a floor can only rise, a ceiling can only
// fall - so that end is unbounded: reading a bound as two-sided would declare a leader's
// interval disjoint from a value the run never measured, only bounded.
func rankBounds(s CellSummary, metric string, lowerBetter bool) (lo, hi float64, ok bool) {
	lo, hi, ok = rankInterval(s, metric)
	if !ok {
		return 0, 0, false
	}
	if _, bound, _ := rankValue(s, metric); bound {
		if lowerBetter {
			lo = math.Inf(-1)
		} else {
			hi = math.Inf(1)
		}
	}
	return lo, hi, true
}

// intervalsOverlap is the one tie test in this report. Both the bold in a table and the
// ~tie in the Results overview go through it over rankBounds intervals, so the two
// sections can never disagree about whether one pair is separated.
func intervalsOverlap(aLo, aHi, bLo, bHi float64) bool {
	return aLo <= bHi && bLo <= aHi
}

// tiedWith returns the leader plus every member whose interval overlaps it - the CI-aware
// tie set; a sole winner's interval is disjoint from all
func tiedWith(r rowEntry, members []string, leader, metric string, lowerBetter bool) []string {
	ties := []string{leader}
	lLo, lHi, ok := rankBounds(r.byLib[leader], metric, lowerBetter)
	if !ok {
		return ties
	}
	for _, lib := range members {
		if lib == leader {
			continue
		}
		s, present := r.byLib[lib]
		if !present {
			continue
		}
		lo, hi, ok := rankBounds(s, metric, lowerBetter)
		if !ok {
			continue
		}
		if intervalsOverlap(lLo, lHi, lo, hi) {
			ties = append(ties, lib)
		}
	}
	return ties
}

// groupBests returns the per-group bolded libraries for a metric: the median
// argbest plus every CI-tie; a noisy sole leader gets no bold, ungrouped never
func groupBests(r rowEntry, cols []string, metric string, lowerBetter bool) map[string]bool {
	present := map[string]bool{}
	for _, l := range cols {
		present[l] = true
	}
	best := map[string]bool{}
	for _, grp := range comparisonGroups {
		var members []string
		for _, l := range grp.members {
			if present[l] {
				members = append(members, l)
			}
		}
		if len(members) == 0 {
			continue
		}
		v := bestOf(r, members, metric, lowerBetter)
		if v.best == "" {
			continue
		}
		ties := tiedWith(r, members, v.best, metric, lowerBetter)
		if len(ties) == 1 && rankNoisy(r.byLib[v.best], metric) {
			continue
		}
		for _, lib := range ties {
			best[lib] = true
		}
	}
	return best
}

// absSigDigits is the significant-digit floor the absolute notation states a figure at, and
// it is relFormat's own ceiling: two decimals at x99.99 is four digits. Four digits on each
// operand is what lets a reader recompute a printed multiple from the two absolutes the
// report points them at and land on the same figure. A column's ordinary precision states
// fewer whenever a value is small for its unit, and then the two notations of one report
// disagree: a server b/op of 3.734158 reads "4 B", and a reader dividing the 9994075 B beside
// it by that 4 gets 2.50e+06 against the x2.68e+06 the relative notation printed - 6.8% out,
// in the direction that flatters the baseline, with nothing on the page to say which figure
// is the rounded one.
const absSigDigits = 4

// absMaxDec caps the widening's decimals: nine is four significant digits down to 1e-6 in a
// metric's display unit, far below anything this harness resolves, and a cap is what keeps the
// widening from printing a 300-digit string for a denormal
const absMaxDec = 9

// formatMetric renders a metric value with its unit for the absolute notation: the precision
// that metric is ordinarily stated at, widened to absSigDigits significant digits wherever
// that precision carries fewer. The widening never narrows a column, so a figure the ordinary
// precision already states to four digits is untouched.
//
// Whether such a figure may anchor a ratio is a separate question, answered by
// belowStatedResolution against the ordinary precision: the widening is what a value is
// printed as, not what the report is willing to divide by.
func formatMetric(metric string, v float64) string {
	f := metricFigureOf(metric, v)
	if f.v > 0 {
		if need := absSigDigits - 1 - orderOfMagnitude(f.v); need > f.dec {
			f.dec = min(need, absMaxDec)
		}
	}
	return f.text()
}

// metricText renders a metric value at the unit and precision that metric is stated at
func metricText(metric string, v float64) string {
	return metricFigureOf(metric, v).text()
}

// metricFigure is one value as its metric states it: the number in the unit that metric is
// printed in, the unit suffix, and the decimals that unit is ordinarily read to
type metricFigure struct {
	v    float64
	unit string
	dec  int
}

func (f metricFigure) text() string { return ftoa(f.v, f.dec) + f.unit }

// metricFigureOf picks the unit and the ordinary precision a metric states one value at. It
// is the single source of both, so the widened path and the ordinary one cannot disagree
// about which unit a figure is in - a widened latency stays in the unit its column reads in
// rather than falling back to raw ns. The unit ladders are per value, not per column, so one
// row can hold "850ns" beside "1.23ms"
func metricFigureOf(metric string, v float64) metricFigure {
	switch metric {
	case "mb_per_sec":
		return metricFigure{v: v, unit: " MB/s", dec: 1}
	case "msgs_per_sec":
		f := countFigure(v)
		f.unit += "/s"
		return f
	case "p50_ns", "p90_ns", "p99_ns", "p999_ns", "mean_ns", "max_ns",
		"e2e_p50_ns", "e2e_p99_ns", "e2e_p999_ns", "send_lag_p99_ns":
		return nsFigure(v)
	case "bytes_per_conn", "heap_inuse_per_conn", "b_per_op", "heap_inuse_end", "heap_alloc_end", "heap_goal_end":
		return metricFigure{v: v, unit: " B", dec: 0}
	case "goroutines_per_conn":
		return metricFigure{v: v, unit: "", dec: 2}
	case "allocs_per_op":
		return metricFigure{v: v, unit: "", dec: 1}
	case "server_gcs":
		return metricFigure{v: v, unit: "", dec: 0}
	default:
		return metricFigure{v: v, unit: "", dec: 2}
	}
}

// orderOfMagnitude is the exponent of a positive value's leading digit (4200 -> 3), which is
// what turns a significant-digit floor into a decimal count
func orderOfMagnitude(v float64) int {
	return int(math.Floor(math.Log10(v)))
}

// annotate renders a non-OK status (with optional reason) as a table cell
func annotate(status, reason string) string {
	switch status {
	case "skip":
		if reason != "" {
			return "✗ skip (" + reason + ")"
		}
		return "✗ skip"
	case "fail":
		if reason != "" {
			return "✗ fail (" + reason + ")"
		}
		return "✗ fail"
	case "client_bound":
		return "~ client_bound"
	case "server_saturated":
		// Distinct from "-": the cell ran, but every rep measured queue depth
		if reason != "" {
			return "▲ server_saturated (" + reason + ")"
		}
		return "▲ server_saturated"
	default:
		return "-"
	}
}

// better reports whether v beats best given the metric's direction
func better(v, best float64, lowerBetter bool) bool {
	if lowerBetter {
		return v < best
	}
	return v > best
}

func presentLibs(subs []CellSummary) map[string]bool {
	out := map[string]bool{}
	for _, s := range subs {
		out[s.Cell.Lib] = true
	}
	return out
}

// groupedLibs returns present libraries in group order, with libraries in no group
// appended sorted as an ungrouped trailer
func groupedLibs(present map[string]bool) []string {
	var out []string
	seen := map[string]bool{}
	for _, grp := range comparisonGroups {
		for _, l := range grp.members {
			if present[l] {
				out = append(out, l)
				seen[l] = true
			}
		}
	}
	var extra []string
	for l := range present {
		if !seen[l] {
			extra = append(extra, l)
		}
	}
	sort.Strings(extra)
	return append(out, extra...)
}

// libLabel renders a library key for display; the empty key shows as "-"
func libLabel(lib string) string {
	if lib == "" {
		return "-"
	}
	return lib
}

// libLabels maps a slice of library keys to display names
func libLabels(libs []string) []string {
	out := make([]string, len(libs))
	for i, l := range libs {
		out[i] = libLabel(l)
	}
	return out
}

// workloadNoun capitalizes a workload key for a per-metric chart title ("echo" ->
// "Echo"); unlike titleFor it is not headline-branded, so it suits any metric
func workloadNoun(wl string) string {
	if wl == "" {
		return ""
	}
	return strings.ToUpper(wl[:1]) + wl[1:]
}

// titleFor returns the section heading for a workload
func titleFor(wl string) string {
	switch wl {
	case "echo":
		return "Echo throughput"
	case "broadcast":
		return "Broadcast fan-out"
	case "latency":
		return "Latency under load"
	case "idle":
		return "Idle connection memory"
	case "churn":
		return "Connection churn"
	default:
		return wl
	}
}

// sizeLabel renders a byte size with the largest exact binary unit (KiB/MiB/GiB)
func sizeLabel(size int) string {
	switch {
	case size <= 0:
		return "0B"
	case size%(1<<30) == 0:
		return fmt.Sprintf("%dGiB", size>>30)
	case size%(1<<20) == 0:
		return fmt.Sprintf("%dMiB", size>>20)
	case size%(1<<10) == 0:
		return fmt.Sprintf("%dKiB", size>>10)
	default:
		return fmt.Sprintf("%dB", size)
	}
}

// countFigure states a count in the largest k/M suffix it fills, at that suffix's own precision
func countFigure(v float64) metricFigure {
	switch {
	case v >= 1e6:
		return metricFigure{v: v / 1e6, unit: "M", dec: 2}
	case v >= 1e3:
		return metricFigure{v: v / 1e3, unit: "k", dec: 1}
	default:
		return metricFigure{v: v, unit: "", dec: 0}
	}
}

// nsFigure states a nanosecond duration in the most readable unit, at that unit's own precision
func nsFigure(ns float64) metricFigure {
	switch {
	case ns >= 1e6:
		return metricFigure{v: ns / 1e6, unit: "ms", dec: 2}
	case ns >= 1e3:
		return metricFigure{v: ns / 1e3, unit: "µs", dec: 1}
	default:
		return metricFigure{v: ns, unit: "ns", dec: 0}
	}
}

// cellDesc renders a one-line human description of a cell for regression output
func cellDesc(c result.Cell) string {
	s := fmt.Sprintf("%s/%s %s %s", c.Lib, c.Workload, c.Payload, sizeLabel(c.Size))
	if c.Workload == "churn" {
		s += " " + churnMethodLabel(c)
	}
	if c.Conns > 0 {
		s += fmt.Sprintf(" c=%d", c.Conns)
	}
	if c.Compress {
		s += " +deflate"
	}
	if c.Placement != nil {
		s += " placed " + c.Placement.ServerCPUs + "/" + c.Placement.LoadCPUs
	}
	return s
}

func mdRow(cells []string) string {
	return "| " + strings.Join(cells, " | ") + " |\n"
}

func mdSep(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = "---"
	}
	return "| " + strings.Join(parts, " | ") + " |\n"
}

func sortedKeys(m map[string]stat.Summary) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedStrKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func itoa(n int) string { return strconv.Itoa(n) }

func ftoa(v float64, prec int) string { return strconv.FormatFloat(v, 'f', prec, 64) }

// g formats a float compactly ('g' format) for machine-readable CSV cells
func g(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
