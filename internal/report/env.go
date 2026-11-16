package report

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/cpuset"
)

// Env is the environment manifest recorded with a benchmark run, for reproducibility
type Env struct {
	RunSettings  map[string]string `json:"run_settings,omitempty"`
	CPUPlacement cpuset.Placement  `json:"cpu_placement"`
	Timestamp    string            `json:"timestamp"`        // when the run was collected
	GitSHA       string            `json:"git_sha"`          // benchmark harness revision
	GoVersion    string            `json:"go_version"`       // Go toolchain version
	GOOS         string            `json:"goos"`             // target OS
	GOARCH       string            `json:"goarch"`           // target architecture
	NumCPU       int               `json:"num_cpu"`          // logical CPUs available
	GOMAXPROCS   int               `json:"gomaxprocs"`       // GOMAXPROCS in effect
	Kernel       string            `json:"kernel"`           // kernel release string
	FDLimit      uint64            `json:"fd_limit"`         // soft file-descriptor limit
	LibVersions  map[string]string `json:"lib_versions"`     // module versions of the libraries under test
	Preset       string            `json:"preset,omitempty"` // preset the run was launched with
	// GOGC is the effective GC percent, negative when the collector is off. 0 means
	// the manifest predates the field
	GOGC int `json:"gogc,omitempty"`
	// GOMEMLIMIT is the effective soft memory limit in bytes, 0 when unset
	GOMEMLIMIT int64 `json:"gomemlimit,omitempty"`
	// Host is nil when the machine specs are unavailable (non-Linux, or a container
	// with no /proc)
	Host *Host `json:"host,omitempty"`
	// KernelNet is nil when /proc/sys/net is unavailable (non-Linux)
	KernelNet  *KernelNet `json:"kernel_net,omitempty"`
	Executable Executable `json:"executable"`
}

// Executable identifies the exact program that spawned every measured child
type Executable struct {
	Name         string            `json:"name"`
	SHA256       string            `json:"sha256"`
	GoVersion    string            `json:"go_version"`
	Main         BuildModule       `json:"main"`
	Modules      []BuildModule     `json:"modules"`
	Settings     map[string]string `json:"settings"`
	Revision     string            `json:"revision"`
	Dirty        bool              `json:"dirty"`
	Compressor   string            `json:"compressor_version,omitempty"`
	LocalSources map[string]Source `json:"local_sources,omitempty"`
}

// BuildModule records a module embedded in the executable and its effective replacement
type BuildModule struct {
	Path    string       `json:"path"`
	Version string       `json:"version,omitempty"`
	Sum     string       `json:"sum,omitempty"`
	Replace *BuildModule `json:"replace,omitempty"`
}

// Host records the machine specs an absolute figure is read against, each field zero when
// the host does not expose it
type Host struct {
	CPUModel    string `json:"cpu_model,omitempty"`
	CPUCores    int    `json:"cpu_cores,omitempty"`   // physical cores across all sockets
	CPUSockets  int    `json:"cpu_sockets,omitempty"` // populated packages
	SMT         string `json:"smt,omitempty"`         // "on" | "off"
	CPUMaxKHz   int    `json:"cpu_max_khz,omitempty"` // cpuinfo_max_freq of cpu0
	CPUGovernor string `json:"cpu_governor,omitempty"`
	MemTotal    uint64 `json:"mem_total_bytes,omitempty"`
	OSName      string `json:"os_name,omitempty"` // os-release PRETTY_NAME
	THP         string `json:"thp,omitempty"`     // selected transparent-hugepage mode
}

// KernelNet records network queue, conntrack and port-space settings at run start
type KernelNet struct {
	Somaxconn                     int    `json:"somaxconn"`
	NetdevMaxBacklog              int    `json:"netdev_max_backlog,omitempty"` // 0 when unobserved
	ConntrackActive               bool   `json:"conntrack_active"`
	NfConntrackMax                int    `json:"nf_conntrack_max"`
	NfConntrackCount              int    `json:"nf_conntrack_count"`
	NfConntrackTCPTimeoutClose    int    `json:"nf_conntrack_tcp_timeout_close"`
	NfConntrackTCPTimeoutTimeWait int    `json:"nf_conntrack_tcp_timeout_time_wait"`
	NfConntrackTCPTimeoutFinWait  int    `json:"nf_conntrack_tcp_timeout_fin_wait"`
	IPLocalPortRange              string `json:"ip_local_port_range"`
}

// CollectEnv builds an Env from the runtime and the exact executable being measured
func CollectEnv(ts, executablePath string) (Env, error) {
	executable, err := inspectExecutable(executablePath)
	if err != nil {
		return Env{}, err
	}
	if executable.Revision == "" {
		return Env{}, fmt.Errorf("executable build info has no vcs.revision; rebuild with VCS stamping enabled")
	}
	if err := validateLocalSources(executable); err != nil {
		return Env{}, err
	}
	return collectEnv(ts, executable), nil
}

func collectEnv(ts string, executable Executable) Env {
	gogc, memLimit := gcSettings()
	e := Env{CPUPlacement: cpuset.Discover(), RunSettings: RunSettings(),
		Timestamp:   ts,
		GitSHA:      executable.Revision,
		GoVersion:   executable.GoVersion,
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
		NumCPU:      runtime.NumCPU(),
		GOMAXPROCS:  runtime.GOMAXPROCS(0),
		FDLimit:     fdLimit(),
		LibVersions: executableVersions(executable),
		GOGC:        gogc,
		GOMEMLIMIT:  memLimit,
		Executable:  executable,
	}

	// /proc/version is the fallback source for the kernel release string
	ver, _ := os.ReadFile("/proc/version")
	if k, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		e.Kernel = strings.TrimSpace(string(k))
	} else if f := strings.Fields(string(ver)); len(f) >= 3 {
		e.Kernel = f[2]
	}
	e.Host = collectHost()
	e.KernelNet = collectKernelNet("/proc/sys/net")
	return e
}

func inspectExecutable(path string) (Executable, error) {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return Executable{}, fmt.Errorf("read executable build info: %w", err)
	}
	f, err := os.Open(path)
	if err != nil {
		return Executable{}, fmt.Errorf("open executable for sha256: %w", err)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		_ = f.Close()
		return Executable{}, fmt.Errorf("hash executable: %w", err)
	}
	if err := f.Close(); err != nil {
		return Executable{}, fmt.Errorf("close executable after sha256: %w", err)
	}
	e := Executable{Name: filepath.Base(path), SHA256: fmt.Sprintf("%x", h.Sum(nil)), GoVersion: info.GoVersion,
		Main: buildModule(info.Main), Settings: make(map[string]string, len(info.Settings))}
	for _, dep := range info.Deps {
		m := buildModule(*dep)
		e.Modules = append(e.Modules, m)
		if dep.Path == "github.com/klauspost/compress" {
			e.Compressor = effectiveModuleVersion(m)
		}
	}
	for _, setting := range info.Settings {
		e.Settings[setting.Key] = setting.Value
		switch setting.Key {
		case "vcs.revision":
			e.Revision = setting.Value
		case "vcs.modified":
			e.Dirty = setting.Value == "true"
		}
	}
	var stampErr error
	e.LocalSources, stampErr = localSources(e.Settings)
	if stampErr != nil {
		return Executable{}, stampErr
	}
	return e, nil
}

func buildModule(m debug.Module) BuildModule {
	out := BuildModule{Path: m.Path, Version: m.Version, Sum: m.Sum}
	if m.Replace != nil {
		r := buildModule(*m.Replace)
		out.Replace = &r
	}
	return out
}

func effectiveModuleVersion(m BuildModule) string {
	if m.Replace != nil {
		if m.Replace.Version != "" && m.Replace.Version != "(devel)" {
			return m.Replace.Version
		}
		return m.Replace.Path
	}
	return m.Version
}

func executableVersions(e Executable) map[string]string {
	out := map[string]string{}
	keyOf := map[string]string{
		"github.com/gorilla/websocket": "gorilla", "github.com/coder/websocket": "coder",
		"github.com/lxzan/gws": "gws", "github.com/lesismal/nbio": "nbio",
		"github.com/lesismal/fib": "fib",
		"github.com/gobwas/ws":    "gobwas", "github.com/null-enjoyer/maws": "maws",
	}
	for _, m := range append([]BuildModule{e.Main}, e.Modules...) {
		if key := keyOf[m.Path]; key != "" {
			out[key] = effectiveModuleVersion(m)
		}
	}
	return out
}

// gcSettings reads the GC knobs back: SetGCPercent(-1) returns the previous percent, written
// straight back, and SetMemoryLimit(-1) is a pure read. The no-limit sentinel normalizes to 0
// so an unset GOMEMLIMIT stays out of the report.
func gcSettings() (gogc int, memLimit int64) {
	gogc = debug.SetGCPercent(-1)
	debug.SetGCPercent(gogc)
	memLimit = debug.SetMemoryLimit(-1)
	if memLimit == math.MaxInt64 {
		memLimit = 0
	}
	return gogc, memLimit
}

// collectKernelNet reads knobs under root (normally /proc/sys/net). Unreadable
// entries stay zero; returns nil when nothing is readable, never an error
func collectKernelNet(root string) *KernelNet {
	k := &KernelNet{}
	found := false
	readInt := func(rel string, dst *int) {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return
		}
		v, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil {
			return
		}
		*dst = v
		found = true
	}
	readInt("core/somaxconn", &k.Somaxconn)
	readInt("core/netdev_max_backlog", &k.NetdevMaxBacklog)
	readInt("netfilter/nf_conntrack_max", &k.NfConntrackMax)
	readInt("netfilter/nf_conntrack_tcp_timeout_close", &k.NfConntrackTCPTimeoutClose)
	readInt("netfilter/nf_conntrack_tcp_timeout_time_wait", &k.NfConntrackTCPTimeoutTimeWait)
	readInt("netfilter/nf_conntrack_tcp_timeout_fin_wait", &k.NfConntrackTCPTimeoutFinWait)
	count := -1
	readInt("netfilter/nf_conntrack_count", &count)
	if count >= 0 {
		k.NfConntrackCount = count
		k.ConntrackActive = true
	}
	if data, err := os.ReadFile(filepath.Join(root, "ipv4/ip_local_port_range")); err == nil {
		if f := strings.Fields(string(data)); len(f) == 2 {
			k.IPLocalPortRange = f[0] + "-" + f[1]
			found = true
		}
	}
	if !found {
		return nil
	}
	return k
}

// readEnvFile loads an Env from a JSON manifest; false if missing or malformed
func readEnvFile(path string) (Env, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Env{}, false
	}
	var e Env
	if err := json.Unmarshal(data, &e); err != nil {
		return Env{}, false
	}
	return e, true
}
