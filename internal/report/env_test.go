package report

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInspectExecutableNeedsNoCheckout(t *testing.T) {
	built := filepath.Join(t.TempDir(), "bench-built")
	cmd := exec.Command("python3", "../../scripts/build.py", "--output", built)
	if flags := testBuildFlags(); flags != "" {
		cmd.Env = append(os.Environ(), "GOFLAGS="+strings.TrimSpace(os.Getenv("GOFLAGS")+" "+flags))
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build benchmark executable: %v\n%s", err, out)
	}
	src, err := os.Open(built)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "old-bench")
	dst, err := os.Create(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(dst, h), src); err != nil {
		t.Fatal(err)
	}
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Chdir(outside); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })
	e, err := inspectExecutable(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	if e.SHA256 != fmt.Sprintf("%x", h.Sum(nil)) {
		t.Errorf("sha256 = %q, want copied executable digest", e.SHA256)
	}
	if e.Revision == "" {
		t.Error("revision empty for a VCS-stamped executable")
	}
	if e.GoVersion == "" || e.Settings["vcs.revision"] != e.Revision {
		t.Errorf("embedded build metadata incomplete: go=%q settings=%v", e.GoVersion, e.Settings)
	}
	if err := validateLocalSources(e); err != nil {
		t.Fatal(err)
	}
	for _, module := range e.Modules {
		if module.Path == mawsModule && isLocalSource(module) {
			if source := e.LocalSources[mawsModule]; source.Revision == "" || len(source.SHA256) != 64 {
				t.Fatal("copied executable lost local source provenance")
			}
		}
	}
	if e.Name != "old-bench" {
		t.Errorf("name = %q, want old-bench", e.Name)
	}
}

func TestExecutableVersionsUseEmbeddedReplacements(t *testing.T) {
	e := Executable{Main: BuildModule{Path: "example/main", Version: "v1.0.0"}, Modules: []BuildModule{
		{Path: "github.com/gorilla/websocket", Version: "v1.5.2", Replace: &BuildModule{Path: "../gorilla"}},
		{Path: "github.com/null-enjoyer/maws", Version: "v0.0.0", Replace: &BuildModule{Path: "../"}},
	}}
	got := executableVersions(e)
	if got["gorilla"] != "../gorilla" || got["maws"] != "../" {
		t.Fatalf("embedded replacement versions = %#v", got)
	}
}

func writeProcFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fakeProcSysNet(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeProcFile(t, root, "core/somaxconn", "4096\n")
	writeProcFile(t, root, "core/netdev_max_backlog", "8192\n")
	writeProcFile(t, root, "netfilter/nf_conntrack_max", "262144\n")
	writeProcFile(t, root, "netfilter/nf_conntrack_count", "55\n")
	writeProcFile(t, root, "netfilter/nf_conntrack_tcp_timeout_close", "10\n")
	writeProcFile(t, root, "netfilter/nf_conntrack_tcp_timeout_time_wait", "120\n")
	writeProcFile(t, root, "netfilter/nf_conntrack_tcp_timeout_fin_wait", "120\n")
	writeProcFile(t, root, "ipv4/ip_local_port_range", "32768\t60999\n")
	return root
}

func TestCollectKernelNetFull(t *testing.T) {
	k := collectKernelNet(fakeProcSysNet(t))
	if k == nil {
		t.Fatal("collectKernelNet returned nil for a full tree")
	}
	if k.Somaxconn != 4096 {
		t.Errorf("Somaxconn = %d, want 4096", k.Somaxconn)
	}
	if k.NetdevMaxBacklog != 8192 {
		t.Errorf("NetdevMaxBacklog = %d, want 8192", k.NetdevMaxBacklog)
	}
	if !k.ConntrackActive {
		t.Error("ConntrackActive = false, want true")
	}
	if k.NfConntrackMax != 262144 {
		t.Errorf("NfConntrackMax = %d, want 262144", k.NfConntrackMax)
	}
	if k.NfConntrackCount != 55 {
		t.Errorf("NfConntrackCount = %d, want 55", k.NfConntrackCount)
	}
	if k.NfConntrackTCPTimeoutClose != 10 {
		t.Errorf("NfConntrackTCPTimeoutClose = %d, want 10", k.NfConntrackTCPTimeoutClose)
	}
	if k.NfConntrackTCPTimeoutTimeWait != 120 {
		t.Errorf("NfConntrackTCPTimeoutTimeWait = %d, want 120", k.NfConntrackTCPTimeoutTimeWait)
	}
	if k.NfConntrackTCPTimeoutFinWait != 120 {
		t.Errorf("NfConntrackTCPTimeoutFinWait = %d, want 120", k.NfConntrackTCPTimeoutFinWait)
	}
	if k.IPLocalPortRange != "32768-60999" {
		t.Errorf("IPLocalPortRange = %q, want %q", k.IPLocalPortRange, "32768-60999")
	}
}

func TestCollectKernelNetZeroConntrackCount(t *testing.T) {
	root := fakeProcSysNet(t)
	writeProcFile(t, root, "netfilter/nf_conntrack_count", "0\n")
	k := collectKernelNet(root)
	if k == nil {
		t.Fatal("collectKernelNet returned nil")
	}
	if !k.ConntrackActive {
		t.Error("ConntrackActive = false for readable count=0, want true")
	}
	if k.NfConntrackCount != 0 {
		t.Errorf("NfConntrackCount = %d, want 0", k.NfConntrackCount)
	}
}

func TestCollectKernelNetConntrackUnloaded(t *testing.T) {
	root := t.TempDir()
	writeProcFile(t, root, "core/somaxconn", "4096\n")
	writeProcFile(t, root, "ipv4/ip_local_port_range", "32768\t60999\n")
	k := collectKernelNet(root)
	if k == nil {
		t.Fatal("collectKernelNet returned nil despite readable core/ipv4 knobs")
	}
	if k.ConntrackActive {
		t.Error("ConntrackActive = true with no netfilter dir, want false")
	}
	if k.NfConntrackMax != 0 || k.NfConntrackCount != 0 || k.NfConntrackTCPTimeoutClose != 0 {
		t.Errorf("conntrack fields not zero: max=%d count=%d close=%d",
			k.NfConntrackMax, k.NfConntrackCount, k.NfConntrackTCPTimeoutClose)
	}
	if k.Somaxconn != 4096 {
		t.Errorf("Somaxconn = %d, want 4096", k.Somaxconn)
	}
	if k.IPLocalPortRange != "32768-60999" {
		t.Errorf("IPLocalPortRange = %q, want %q", k.IPLocalPortRange, "32768-60999")
	}
}

func TestCollectKernelNetMissingRoot(t *testing.T) {
	if k := collectKernelNet(filepath.Join(t.TempDir(), "nonexistent")); k != nil {
		t.Errorf("collectKernelNet = %+v for missing root, want nil", k)
	}
}

func TestCollectKernelNetMalformed(t *testing.T) {
	root := fakeProcSysNet(t)
	writeProcFile(t, root, "core/somaxconn", "not-a-number\n")
	writeProcFile(t, root, "core/netdev_max_backlog", "not-a-number\n")
	writeProcFile(t, root, "ipv4/ip_local_port_range", "onlyonefield\n")
	k := collectKernelNet(root)
	if k == nil {
		t.Fatal("collectKernelNet returned nil")
	}
	if k.Somaxconn != 0 {
		t.Errorf("Somaxconn = %d for malformed file, want 0", k.Somaxconn)
	}
	if k.NetdevMaxBacklog != 0 {
		t.Errorf("NetdevMaxBacklog = %d for malformed file, want 0", k.NetdevMaxBacklog)
	}
	if k.IPLocalPortRange != "" {
		t.Errorf("IPLocalPortRange = %q for malformed file, want empty", k.IPLocalPortRange)
	}
	if k.NfConntrackMax != 262144 {
		t.Errorf("NfConntrackMax = %d, want 262144 (other knobs unaffected)", k.NfConntrackMax)
	}
}

func TestEnvJSONKernelNetKeys(t *testing.T) {
	e := Env{KernelNet: &KernelNet{Somaxconn: 4096, NetdevMaxBacklog: 8192, ConntrackActive: true,
		NfConntrackMax: 262144, NfConntrackCount: 55, NfConntrackTCPTimeoutClose: 10,
		NfConntrackTCPTimeoutTimeWait: 120, NfConntrackTCPTimeoutFinWait: 120,
		IPLocalPortRange: "32768-60999"}}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		`"kernel_net"`, `"somaxconn":4096`, `"netdev_max_backlog":8192`, `"conntrack_active":true`,
		`"nf_conntrack_max":262144`, `"nf_conntrack_count":55`,
		`"nf_conntrack_tcp_timeout_close":10`, `"nf_conntrack_tcp_timeout_time_wait":120`,
		`"nf_conntrack_tcp_timeout_fin_wait":120`, `"ip_local_port_range":"32768-60999"`,
	} {
		if !strings.Contains(string(data), key) {
			t.Errorf("marshaled env.json missing %s: %s", key, data)
		}
	}
	var back Env
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.KernelNet == nil || *back.KernelNet != *e.KernelNet {
		t.Errorf("round-trip mismatch: %+v", back.KernelNet)
	}
}

func TestEnvJSONOmitsNilKernelNet(t *testing.T) {
	data, err := json.Marshal(Env{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "kernel_net") {
		t.Errorf("nil KernelNet leaked into JSON: %s", data)
	}
}

func TestLegacyEnvLeavesNetdevBacklogUnobserved(t *testing.T) {
	var env Env
	if err := json.Unmarshal([]byte(`{"kernel_net":{"somaxconn":4096}}`), &env); err != nil {
		t.Fatal(err)
	}
	if env.KernelNet == nil || env.KernelNet.Somaxconn != 4096 || env.KernelNet.NetdevMaxBacklog != 0 {
		t.Fatalf("legacy network manifest changed: %+v", env.KernelNet)
	}
	data, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "netdev_max_backlog") {
		t.Fatalf("unobserved backlog emitted as an observation: %s", data)
	}
	projected := projectEnv(env, true)
	if projected.NetdevMaxBacklog != 0 {
		t.Fatalf("legacy projected backlog invented: %+v", projected)
	}
	for _, label := range mdEnvLabels(projected) {
		if label == "netdev_max_backlog" {
			t.Fatal("legacy environment rendered an unobserved backlog")
		}
	}
}

func TestCollectEnvKernelNetOnLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("real /proc/sys/net only on linux")
	}
	e := collectEnv("2026-07-04T00:00:00Z", Executable{Revision: "deadbeef"})
	if e.KernelNet == nil {
		t.Fatal("CollectEnv().KernelNet = nil on linux")
	}
	if e.KernelNet.Somaxconn <= 0 {
		t.Errorf("Somaxconn = %d, want > 0", e.KernelNet.Somaxconn)
	}
	if e.KernelNet.IPLocalPortRange == "" {
		t.Error("IPLocalPortRange empty on linux")
	}
}
