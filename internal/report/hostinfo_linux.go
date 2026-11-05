//go:build linux

package report

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// collectHost reads the machine specs of the running host
func collectHost() *Host {
	return collectHostAt("/")
}

// collectHostAt reads the host specs under root (normally "/") so parsers can run against a
// fake tree. An unreadable source leaves its field zero; nil when nothing was readable.
func collectHostAt(root string) *Host {
	cpuDir := filepath.Join(root, "sys/devices/system/cpu")
	h := &Host{}
	h.CPUModel, h.CPUCores, h.CPUSockets = readCPUInfo(filepath.Join(root, "proc/cpuinfo"))
	if h.CPUCores == 0 {
		// arm64 and most VMs expose no physical/core id in /proc/cpuinfo; the
		// topology directory carries the same pair
		h.CPUCores, h.CPUSockets = readCPUTopology(cpuDir)
	}
	h.SMT = readSMT(filepath.Join(cpuDir, "smt/active"))
	h.CPUGovernor = readGovernor(cpuDir)
	h.CPUMaxKHz = readIntFile(filepath.Join(cpuDir, "cpu0/cpufreq/cpuinfo_max_freq"))
	h.MemTotal = readMemTotal(filepath.Join(root, "proc/meminfo"))
	h.OSName = readOSRelease(filepath.Join(root, "etc/os-release"))
	h.THP = readTHP(filepath.Join(root, "sys/kernel/mm/transparent_hugepage/enabled"))
	if *h == (Host{}) {
		return nil
	}
	return h
}

// readCPUInfo parses /proc/cpuinfo for the CPU model and the physical core/socket counts,
// deduplicating on the (physical id, core id) pair. arm64 carries no ids, so the counts come
// back zero and the caller falls back to the topology directory
func readCPUInfo(path string) (model string, cores, sockets int) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, 0
	}
	type coreKey struct{ pkg, core string }
	seenCore := map[coreKey]bool{}
	seenPkg := map[string]bool{}
	var pkg, core string
	// A blank line ends one processor block: its (physical id, core id) pair is
	// complete and a block missing either id contributes nothing
	commit := func() {
		if pkg != "" && core != "" {
			seenCore[coreKey{pkg, core}] = true
			seenPkg[pkg] = true
		}
		pkg, core = "", ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			commit()
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		switch key {
		case "model name":
			if model == "" {
				model = val
			}
		case "physical id":
			pkg = val
		case "core id":
			core = val
		}
	}
	commit()
	return model, len(seenCore), len(seenPkg)
}

// readCPUTopology counts physical cores and sockets from the per-CPU topology
// directory, the source that still exists when /proc/cpuinfo carries no ids
func readCPUTopology(cpuDir string) (cores, sockets int) {
	paths, err := filepath.Glob(filepath.Join(cpuDir, "cpu[0-9]*", "topology", "core_id"))
	if err != nil {
		return 0, 0
	}
	type coreKey struct{ pkg, core string }
	seenCore := map[coreKey]bool{}
	seenPkg := map[string]bool{}
	for _, p := range paths {
		core, ok := readStringFile(p)
		if !ok {
			continue
		}
		pkg, ok := readStringFile(filepath.Join(filepath.Dir(p), "physical_package_id"))
		if !ok {
			continue
		}
		seenCore[coreKey{pkg, core}] = true
		seenPkg[pkg] = true
	}
	return len(seenCore), len(seenPkg)
}

// readSMT maps the sysfs smt/active flag to on/off, empty when the host does not
// expose it (no SMT-capable CPU, or an older kernel)
func readSMT(path string) string {
	v, ok := readStringFile(path)
	if !ok {
		return ""
	}
	switch v {
	case "1":
		return "on"
	case "0":
		return "off"
	default:
		return ""
	}
}

// readGovernor returns the scaling governor every CPU shares, or "mixed" when they
// disagree. Empty when no cpufreq driver is loaded
func readGovernor(cpuDir string) string {
	paths, err := filepath.Glob(filepath.Join(cpuDir, "cpu[0-9]*", "cpufreq", "scaling_governor"))
	if err != nil {
		return ""
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if v, ok := readStringFile(p); ok {
			seen[v] = true
		}
	}
	if len(seen) == 0 {
		return ""
	}
	if len(seen) == 1 {
		for v := range seen {
			return v
		}
	}
	return "mixed"
}

// readMemTotal parses the MemTotal line of /proc/meminfo (reported in kB) into bytes
func readMemTotal(path string) uint64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		rest, ok := strings.CutPrefix(line, "MemTotal:")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			return 0
		}
		kb, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			return 0
		}
		return kb * 1024
	}
	return 0
}

// readOSRelease returns the PRETTY_NAME of /etc/os-release, unquoted
func readOSRelease(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_NAME=")
		if !ok {
			continue
		}
		return strings.Trim(strings.TrimSpace(rest), `"'`)
	}
	return ""
}

// readTHP returns the selected transparent-hugepage mode: the bracketed token of
// "always [madvise] never"
func readTHP(path string) string {
	v, ok := readStringFile(path)
	if !ok {
		return ""
	}
	i := strings.Index(v, "[")
	j := strings.Index(v, "]")
	if i < 0 || j <= i+1 {
		return ""
	}
	return v[i+1 : j]
}

// readStringFile returns the trimmed contents of a procfs/sysfs file; false when it
// is unreadable or empty
func readStringFile(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(data))
	if s == "" {
		return "", false
	}
	return s, true
}

// readIntFile returns the integer contents of a sysfs file, 0 when unreadable
func readIntFile(path string) int {
	s, ok := readStringFile(path)
	if !ok {
		return 0
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return v
}
