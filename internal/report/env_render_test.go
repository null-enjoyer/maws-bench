package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fullEnv is a manifest with every field populated: the fixture that proves each
// host spec reaches both renderers
func fullEnv() Env {
	return Env{
		Timestamp:   "2026-07-14T00:00:00Z",
		RunSettings: map[string]string{"MAWS_DIAG_ADMISSION": "direct"},
		GitSHA:      "acb3252",
		GoVersion:   "go1.25.0",
		GOOS:        "linux",
		GOARCH:      "amd64",
		NumCPU:      32,
		GOMAXPROCS:  32,
		Kernel:      "7.1.3",
		FDLimit:     1048576,
		LibVersions: map[string]string{"gorilla": "v1.5.3"},
		Preset:      "full",
		GOGC:        100,
		GOMEMLIMIT:  4 << 30,
		Host: &Host{
			CPUModel:    "AMD Ryzen 9 5950X 16-Core Processor",
			CPUCores:    16,
			CPUSockets:  1,
			SMT:         "on",
			CPUMaxKHz:   5083398,
			CPUGovernor: "performance",
			MemTotal:    65784320 * 1024,
			OSName:      "Arch Linux",
			THP:         "madvise",
		},
		KernelNet: &KernelNet{
			Somaxconn: 4096, NetdevMaxBacklog: 8192, ConntrackActive: true,
			NfConntrackMax: 262144, NfConntrackCount: 55,
			NfConntrackTCPTimeoutClose: 10, NfConntrackTCPTimeoutTimeWait: 120,
			NfConntrackTCPTimeoutFinWait: 120,
			IPLocalPortRange:             "32768-60999",
		},
	}
}

func TestProjectEnvHostSpecs(t *testing.T) {
	e := projectEnv(fullEnv(), true)
	for _, tc := range []struct{ field, got, want string }{
		{"OSName", e.OSName, "Arch Linux"},
		{"CPUModel", e.CPUModel, "AMD Ryzen 9 5950X 16-Core Processor"},
		{"CPUTopology", e.CPUTopology, "16 cores / 32 threads / 1 socket, SMT on"},
		{"CPUMaxFreq", e.CPUMaxFreq, "5.08 GHz"},
		{"CPUGovernor", e.CPUGovernor, "performance"},
		{"MemTotal", e.MemTotal, "62.7 GiB"},
		{"THP", e.THP, "madvise"},
		{"GOGC", e.GOGC, "100"},
		{"GOMEMLIMIT", e.GOMEMLIMIT, "4.0 GiB"},
		{"Conntrack", e.Conntrack, "55 / 262144 in use"},
		{"ConntrackTimeouts", e.ConntrackTimeouts, "close 10s / time-wait 120s / fin-wait 120s"},
		{"PortRange", e.PortRange, "32768-60999"},
	} {
		if tc.got != tc.want {
			t.Errorf("EnvBlock.%s = %q, want %q", tc.field, tc.got, tc.want)
		}
	}
	if e.Somaxconn != 4096 {
		t.Errorf("EnvBlock.Somaxconn = %d, want 4096", e.Somaxconn)
	}
	if e.NetdevMaxBacklog != 8192 {
		t.Errorf("EnvBlock.NetdevMaxBacklog = %d, want 8192", e.NetdevMaxBacklog)
	}
}

// A GC that is off, an unset memory limit, and an unloaded conntrack module are
// facts, not blanks - but a spec the host never exposed stays empty
func TestProjectEnvDegradedSpecs(t *testing.T) {
	env := Env{GOGC: -1, GOMEMLIMIT: 0, Host: &Host{CPUModel: "Some CPU"}, KernelNet: &KernelNet{Somaxconn: 128}}
	e := projectEnv(env, true)
	if e.GOGC != "off" {
		t.Errorf("GOGC = %q for a disabled collector, want off", e.GOGC)
	}
	if e.GOMEMLIMIT != "" {
		t.Errorf("GOMEMLIMIT = %q for an unset limit, want empty", e.GOMEMLIMIT)
	}
	if e.Conntrack != "not loaded" {
		t.Errorf("Conntrack = %q with the module unloaded, want %q", e.Conntrack, "not loaded")
	}
	if e.ConntrackTimeouts != "" {
		t.Errorf("ConntrackTimeouts = %q with the module unloaded, want empty", e.ConntrackTimeouts)
	}
	if e.CPUTopology != "" {
		t.Errorf("CPUTopology = %q with no core count, want empty", e.CPUTopology)
	}
	if e.CPUMaxFreq != "" || e.MemTotal != "" {
		t.Errorf("unexposed specs must stay empty, got freq %q mem %q", e.CPUMaxFreq, e.MemTotal)
	}
}

// mdEnvLabels renders the manifest and returns the field column of every row, in
// order - the row list the Markdown reader actually sees
func mdEnvLabels(e EnvBlock) []string {
	var b strings.Builder
	mdEnvHeader(&b, e)
	var out []string
	for _, line := range strings.Split(b.String(), "\n") {
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "|---") {
			continue
		}
		f := strings.Split(strings.Trim(line, "| "), " | ")
		if f[0] == "field" {
			continue
		}
		out = append(out, f[0])
	}
	return out
}

func TestMDEnvHeaderHostSpecRows(t *testing.T) {
	want := []string{
		"host", "os", "go", "preset", "run settings", "cpu", "cpu topology", "cpu max freq", "cpu governor",
		"cpus / GOMAXPROCS", "memory", "transparent hugepages", "GOGC", "GOMEMLIMIT", "fd limit",
		"somaxconn", "netdev_max_backlog", "conntrack", "conntrack timeouts", "ephemeral ports", "lib versions",
		"generated", "harness git sha",
	}
	got := mdEnvLabels(projectEnv(fullEnv(), true))
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("md env rows =\n %v\nwant\n %v", got, want)
	}

	var b strings.Builder
	mdEnvHeader(&b, projectEnv(fullEnv(), true))
	for _, want := range []string{
		"| cpu | AMD Ryzen 9 5950X 16-Core Processor |",
		"| cpu topology | 16 cores / 32 threads / 1 socket, SMT on |",
		"| memory | 62.7 GiB |",
		"| transparent hugepages | madvise |",
		"| conntrack | 55 / 262144 in use |",
		"| netdev_max_backlog | 8192 |",
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("md env table missing row %q:\n%s", want, b.String())
		}
	}
}

// Manifests without host specifications omit unavailable rows rather than print blanks
func TestMDEnvHeaderOldManifest(t *testing.T) {
	old := Env{
		Timestamp: "2026-07-11T10:12:45Z", GitSHA: "2dfa611", GoVersion: "go1.25.0",
		GOOS: "linux", GOARCH: "amd64", NumCPU: 32, GOMAXPROCS: 32, Kernel: "7.1.3",
		FDLimit: 1048576, Preset: "full",
	}
	got := mdEnvLabels(projectEnv(old, true))
	want := []string{"host", "go", "preset", "cpus / GOMAXPROCS", "fd limit", "generated", "harness git sha"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("pre-host-spec manifest rows =\n %v\nwant\n %v", got, want)
	}
	var b strings.Builder
	mdEnvHeader(&b, projectEnv(old, true))
	for _, banned := range []string{"unknown", "| |", "|  |"} {
		if strings.Contains(b.String(), banned) {
			t.Errorf("old manifest rendered %q:\n%s", banned, b.String())
		}
	}
}

// The Markdown env table and the client's envRows() are two views of one manifest: every
// row the md fold emits must have a matching push in report.js, in the same order and label
func TestEnvRowsMatchClient(t *testing.T) {
	raw, err := assetsFS.ReadFile("assets/report.js")
	if err != nil {
		t.Fatalf("read report.js: %v", err)
	}
	src := stripJSComments(string(raw))
	start := strings.Index(src, "function envRows(")
	if start < 0 {
		t.Fatal("report.js has no envRows()")
	}
	body := src[start:]
	if end := strings.Index(body, "\n  }"); end > 0 {
		body = body[:end]
	}

	labels := mdEnvLabels(projectEnv(fullEnv(), true))
	if n := strings.Count(body, "rows.push([") - strings.Count(body, `rows.push(["source "`); n != len(labels) {
		t.Errorf("report.js envRows() pushes %d rows, the md fold emits %d", n, len(labels))
	}
	at := 0
	for _, label := range labels {
		i := strings.Index(body[at:], `["`+label+`"`)
		if i < 0 {
			t.Errorf("report.js envRows() has no %q row (or it sits out of md order)", label)
			continue
		}
		at += i + 1
	}
}

func TestBenchmarksCPUKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "benchmarks.txt")
	if err := writeBenchmarks(path, nil, fullEnv(), 32); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "cpu: AMD Ryzen 9 5950X 16-Core Processor\n") {
		t.Errorf("benchmarks.txt carries no benchstat cpu: key:\n%s", data)
	}
	// A manifest with no CPU model omits the key rather than emitting a bare "cpu:"
	if err := writeBenchmarks(path, nil, Env{GOOS: "linux", GOARCH: "amd64"}, 32); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "cpu:") {
		t.Errorf("benchmarks.txt emitted a cpu: key with no CPU model:\n%s", data)
	}
}

// TestEnvManifestAgreesOnASparseRun renders a manifest with the three omitempty scalars
// cleared through both surfaces and compares the rows. A fixture that populates every field
// cannot see either surface mishandling a cleared one - a row printed unconditionally on one
// side, dropped or filled with "undefined" on the other. CollectEnv always sets these, so the
// shape needs a foreign or hand-edited env.json - which is exactly the manifest a reader
// would be reading the report against.
func TestEnvManifestAgreesOnASparseRun(t *testing.T) {
	sparse := Env{
		Timestamp: "2026-07-11T10:12:45Z", GitSHA: "2dfa611",
		GOOS: "linux", GOARCH: "amd64", Kernel: "7.1.3", Preset: "full",
	}
	e := projectEnv(sparse, true)
	if e.GoVersion != "" || e.NumCPU != 0 || e.GOMAXPROCS != 0 {
		t.Fatal("fixture invariant broken: the three omitempty scalars must be unset")
	}
	var b strings.Builder
	mdEnvHeader(&b, e)
	md := b.String()
	for _, banned := range []string{"| go |", "cpus / GOMAXPROCS", "| |", "|  |", "0 / 0"} {
		if strings.Contains(md, banned) {
			t.Errorf("a manifest that carries no %q still renders it:\n%s", banned, md)
		}
	}

	// The client folds the same decided fields, so the two row lists are compared directly
	// rather than by re-deriving what each should drop
	want := mdEnvLabels(e)
	blob, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	m := Model{
		Kind: ModelKind, Version: ModelVersion, Env: e,
		Legend: []LegendEntry{}, Groups: []GroupDef{}, Libraries: []LibraryDef{},
		Glance: []GlanceRow{}, Workloads: []WorkloadView{},
		Footnotes: FootnotesBlock{Caveats: []string{}, Asymmetries: []string{}},
	}
	runClientAsserts(t, m, `
const want = `+string(blob)+`;
module.exports = function (T, MODEL, eq, cellsOf, page) {
  const t = page.q("table.env-table")[0];
  const rows = t.children[t.children.length - 1].children.map(tr => tr.children[0].textContent);
  eq(rows, want, "the sparse manifest renders the same rows in the browser as in report.md");
  const values = t.children[t.children.length - 1].children.map(tr => tr.children[1].textContent);
  eq(values.filter(v => v.indexOf("undefined") >= 0), [], "and no row states an unset field as undefined");
};
`)
}

// TestCPUCountTextSaysWhatIsRecorded pins the decided "cpus / GOMAXPROCS" text: a side the
// manifest did not carry says so, rather than reading as a machine with 0 CPUs
func TestCPUCountTextSaysWhatIsRecorded(t *testing.T) {
	for _, tc := range []struct {
		numCPU, gmp int
		want        string
	}{
		{32, 32, "32 / 32"},
		{32, 0, "32 / not recorded"},
		{0, 16, "not recorded / 16"},
		{0, 0, ""},
	} {
		if got := cpuCountText(tc.numCPU, tc.gmp); got != tc.want {
			t.Errorf("cpuCountText(%d, %d) = %q, want %q", tc.numCPU, tc.gmp, got, tc.want)
		}
	}
}
