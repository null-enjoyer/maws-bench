package report

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestLocalSourcesFromBuildSettings(t *testing.T) {
	want := map[string]Source{mawsModule: {Revision: "0123456789abcdef", Dirty: true, SHA256: strings.Repeat("ab", 32)}}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	stamp := sourceStampFlag + base64.StdEncoding.EncodeToString(data)
	got, err := localSources(map[string]string{"-ldflags": "-s " + stamp + " -w"})
	if err != nil || got[mawsModule] != want[mawsModule] {
		t.Fatalf("sources=%v err=%v", got, err)
	}
	for _, bad := range []string{"not-base64", base64.StdEncoding.EncodeToString([]byte(`{"github.com/null-enjoyer/maws":{"revision":"abc","sha256":"short"}}`))} {
		if _, err := localSources(map[string]string{"-ldflags": sourceStampFlag + bad}); err == nil {
			t.Fatal("accepted invalid source stamp")
		}
	}
}

func TestLocalReplacementRequiresSourceStamp(t *testing.T) {
	e := Executable{Modules: []BuildModule{{Path: mawsModule, Version: "v0.1.0", Replace: &BuildModule{Path: "../maws"}}}}
	if err := validateLocalSources(e); err == nil {
		t.Fatal("unstamped local library accepted")
	}
	e.LocalSources = map[string]Source{mawsModule: {Revision: "dirty-source", SHA256: strings.Repeat("ab", 32)}}
	if err := validateLocalSources(e); err != nil {
		t.Fatal(err)
	}
	e.Modules[0].Replace = nil
	e.LocalSources = nil
	if err := validateLocalSources(e); err != nil {
		t.Fatal("published module rejected:", err)
	}
}

func TestWorkspaceDependencyRequiresSourceStamp(t *testing.T) {
	for _, version := range []string{"", "(devel)"} {
		e := Executable{Modules: []BuildModule{{Path: mawsModule, Version: version}}}
		if err := validateLocalSources(e); err == nil {
			t.Fatalf("unstamped workspace dependency accepted: version=%q", version)
		}
		e.LocalSources = map[string]Source{mawsModule: {Revision: "workspace-source", SHA256: strings.Repeat("ab", 32)}}
		if err := validateLocalSources(e); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLocalSourceProvenanceInReport(t *testing.T) {
	e := Env{GitSHA: "harness", Executable: Executable{Dirty: true, LocalSources: map[string]Source{mawsModule: {Revision: "library", Dirty: true, SHA256: strings.Repeat("ab", 32)}}}}
	projected := projectEnv(e, true)
	var b strings.Builder
	mdEnvHeader(&b, projected)
	for _, want := range []string{"harness git sha | harness (dirty)", "source " + mawsModule + " | library (dirty), sha256 " + strings.Repeat("ab", 32)} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %q in %s", want, b.String())
		}
	}
}
