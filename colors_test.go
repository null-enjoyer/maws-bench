package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/report"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/srv"
)

// paletteModel projects a model over every registered provider, so the palette is
// read exactly the way report.html reads it: through LibraryDef.Color, not through
// the config map the test just loaded
func paletteModel(t *testing.T, colors map[string]string) report.Model {
	t.Helper()
	subs := make([]report.CellSummary, 0, len(srv.Keys()))
	for _, key := range srv.Keys() {
		subs = append(subs, report.CellSummary{
			Cell:   result.Cell{Lib: key, Workload: "echo", Payload: "random", Size: 1 << 10, Conns: 1},
			Reps:   1,
			Status: "ok",
		})
	}
	m := report.Project(subs, report.Env{}, false, "", report.Options{Colors: colors})
	if len(m.Libraries) != len(srv.Keys()) {
		t.Fatalf("projected %d libraries, want %d", len(m.Libraries), len(srv.Keys()))
	}
	return m
}

// TestPaletteConfiguresEveryProvider pins that the shipped `colors:` block names
// every provider in the registry, so no provider silently falls back to gray
func TestPaletteConfiguresEveryProvider(t *testing.T) {
	colors := embeddedSet(t).Colors()
	for _, key := range srv.Keys() {
		if colors[key] == "" {
			t.Errorf("provider %q has no color in the `colors:` block", key)
		}
	}
	for key := range colors {
		if !hexColorRe.MatchString(colors[key]) {
			t.Errorf("provider %q: color %q is not a #rrggbb hex", key, colors[key])
		}
	}
}

// TestPaletteReachesLibraryDef pins the plumbing: the configured hex is what the
// model stamps on every library, which is the field the charts, swatches, and
// column headers read
func TestPaletteReachesLibraryDef(t *testing.T) {
	colors := embeddedSet(t).Colors()
	for _, l := range paletteModel(t, colors).Libraries {
		if l.Color != colors[l.Key] {
			t.Errorf("library %q: model color %s, configured %s", l.Key, l.Color, colors[l.Key])
		}
	}
}

// TestPaletteFamilyAndPanelDistinctness pins the two properties the shipped
// palette has to hold: a library family wears one color (the maws family is the
// constant visual reference across panels), and no two members of a concurrency
// group share a hex, since a chart panel holds exactly one group
func TestPaletteFamilyAndPanelDistinctness(t *testing.T) {
	m := paletteModel(t, embeddedSet(t).Colors())

	famColor := map[string]string{}
	famMember := map[string]string{}
	byGroup := map[string]map[string]string{}
	for _, l := range m.Libraries {
		if prev, ok := famColor[l.Family]; ok && prev != l.Color {
			t.Errorf("family %s: %q wears %s but %q wears %s; a family shares one color",
				l.Family, l.Key, l.Color, famMember[l.Family], prev)
		}
		famColor[l.Family], famMember[l.Family] = l.Color, l.Key
		if byGroup[l.Group] == nil {
			byGroup[l.Group] = map[string]string{}
		}
		if prev, dup := byGroup[l.Group][l.Color]; dup {
			t.Errorf("group %q: %q and %q both wear %s; a chart panel would collide",
				l.Group, prev, l.Key, l.Color)
		}
		byGroup[l.Group][l.Color] = l.Key
	}
}

// TestColorOverlayKeepsUnsetProviders pins the merge semantic: an external file may
// recolor one provider and the built-in color of every other survives, and the
// override lands on LibraryDef.Color
func TestColorOverlayKeepsUnsetProviders(t *testing.T) {
	dir := t.TempDir()
	ext := filepath.Join(dir, "p.yml")
	if err := os.WriteFile(ext, []byte("colors:\n  gws: \"#00ff00\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := loadPresets(ext)
	if err != nil {
		t.Fatal(err)
	}
	builtin := embeddedSet(t).Colors()
	colors := set.Colors()
	if colors["gws"] != "#00ff00" {
		t.Errorf("gws: got %s, want the external override #00ff00", colors["gws"])
	}
	for key, hex := range builtin {
		if key == "gws" {
			continue
		}
		if colors[key] != hex {
			t.Errorf("%s: overlay lost the built-in color (got %s, want %s)", key, colors[key], hex)
		}
	}
	if len(set.Names()) == 0 {
		t.Error("a colors-only external file dropped the built-in presets")
	}
	for _, l := range paletteModel(t, colors).Libraries {
		if l.Key == "gws" && l.Color != "#00ff00" {
			t.Errorf("gws LibraryDef.Color = %s, want the configured override #00ff00", l.Color)
		}
	}
}

// TestColorsRejectBadValues pins that a typo fails at load, naming the offender:
// an unknown provider key would otherwise color nothing, and a malformed hex would
// reach the chart spec as a broken color
func TestColorsRejectBadValues(t *testing.T) {
	cases := []struct {
		name, doc string
		want      []string
	}{
		{"bad hex", "colors:\n  gws: \"#zzz\"\n", []string{"gws", "#zzz", "#rrggbb"}},
		{"short hex", "colors:\n  maws-conn: \"#fff\"\n", []string{"maws", "#fff"}},
		{"no hash", "colors:\n  maws-conn: \"ef4444\"\n", []string{"maws", "ef4444"}},
		{"unknown provider", "colors:\n  gorila: \"#ef4444\"\n", []string{"gorila", "unknown provider"}},
		{"neither section", "reps: 1\n", []string{"no `presets:` or `colors:` section"}},
	}
	for _, tc := range cases {
		_, err := parsePresetsDoc([]byte(tc.doc))
		if err == nil {
			t.Errorf("%s: want an error, got nil", tc.name)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: error %q does not mention %q", tc.name, err, w)
			}
		}
	}
}
