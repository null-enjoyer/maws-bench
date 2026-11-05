//go:build linux

package report

import (
	"path/filepath"
	"testing"
)

// fakeHostRoot builds a /proc + /sys + /etc tree shaped like a 2-socket, 4-core,
// 8-thread x86 host so the parsers can be exercised without the real machine
func fakeHostRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	// Two sockets, two cores each, two threads per core: 8 logical CPUs whose
	// (physical id, core id) pairs dedupe to 4 physical cores
	cpuinfo := ""
	for cpu := 0; cpu < 8; cpu++ {
		pkg := cpu / 4
		core := (cpu % 4) / 2
		cpuinfo += "processor\t: " + itoa(cpu) + "\n" +
			"vendor_id\t: AuthenticAMD\n" +
			"model name\t: AMD Ryzen 9 5950X 16-Core Processor\n" +
			"physical id\t: " + itoa(pkg) + "\n" +
			"core id\t: " + itoa(core) + "\n" +
			"flags\t\t: fpu vme de: pse\n\n"
	}
	writeProcFile(t, root, "proc/cpuinfo", cpuinfo)
	writeProcFile(t, root, "proc/meminfo", "MemTotal:       65784320 kB\nMemFree:         1234 kB\n")
	writeProcFile(t, root, "etc/os-release", "NAME=\"Arch Linux\"\nPRETTY_NAME=\"Arch Linux\"\nID=arch\n")
	writeProcFile(t, root, "sys/devices/system/cpu/smt/active", "1\n")
	writeProcFile(t, root, "sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq", "5083398\n")
	for cpu := 0; cpu < 8; cpu++ {
		writeProcFile(t, root, "sys/devices/system/cpu/cpu"+itoa(cpu)+"/cpufreq/scaling_governor", "performance\n")
	}
	writeProcFile(t, root, "sys/kernel/mm/transparent_hugepage/enabled", "always [madvise] never\n")
	return root
}

func TestCollectHostFull(t *testing.T) {
	h := collectHostAt(fakeHostRoot(t))
	if h == nil {
		t.Fatal("collectHostAt returned nil for a full tree")
	}
	want := Host{
		CPUModel:    "AMD Ryzen 9 5950X 16-Core Processor",
		CPUCores:    4,
		CPUSockets:  2,
		SMT:         "on",
		CPUMaxKHz:   5083398,
		CPUGovernor: "performance",
		MemTotal:    65784320 * 1024,
		OSName:      "Arch Linux",
		THP:         "madvise",
	}
	if *h != want {
		t.Errorf("collectHostAt =\n %+v\nwant\n %+v", *h, want)
	}
}

// A CPU without physical/core ids in /proc/cpuinfo (arm64, most VMs) must fall back
// to the sysfs topology directory for the core and socket counts
func TestCollectHostTopologyFallback(t *testing.T) {
	root := t.TempDir()
	writeProcFile(t, root, "proc/cpuinfo", "processor\t: 0\nModel name\t: Neoverse-N1\n\nprocessor\t: 1\nModel name\t: Neoverse-N1\n\n")
	for cpu := 0; cpu < 4; cpu++ {
		base := "sys/devices/system/cpu/cpu" + itoa(cpu) + "/topology/"
		writeProcFile(t, root, base+"core_id", itoa(cpu/2)+"\n")
		writeProcFile(t, root, base+"physical_package_id", "0\n")
	}
	h := collectHostAt(root)
	if h == nil {
		t.Fatal("collectHostAt returned nil")
	}
	if h.CPUModel != "Neoverse-N1" {
		t.Errorf("CPUModel = %q, want Neoverse-N1 (the arm64 \"Model name\" key)", h.CPUModel)
	}
	if h.CPUCores != 2 || h.CPUSockets != 1 {
		t.Errorf("cores/sockets = %d/%d, want 2/1 from the topology dir", h.CPUCores, h.CPUSockets)
	}
}

// Disagreeing governors read as "mixed": the run is not on a uniformly pinned CPU
func TestCollectHostMixedGovernor(t *testing.T) {
	root := fakeHostRoot(t)
	writeProcFile(t, root, "sys/devices/system/cpu/cpu3/cpufreq/scaling_governor", "powersave\n")
	h := collectHostAt(root)
	if h == nil {
		t.Fatal("collectHostAt returned nil")
	}
	if h.CPUGovernor != "mixed" {
		t.Errorf("CPUGovernor = %q, want mixed", h.CPUGovernor)
	}
}

// A partial tree keeps what it can read and leaves the rest zero, so each row can be
// omitted on its own
func TestCollectHostPartial(t *testing.T) {
	root := t.TempDir()
	writeProcFile(t, root, "proc/meminfo", "MemTotal:       1024 kB\n")
	h := collectHostAt(root)
	if h == nil {
		t.Fatal("collectHostAt returned nil despite a readable meminfo")
	}
	if h.MemTotal != 1024*1024 {
		t.Errorf("MemTotal = %d, want %d", h.MemTotal, 1024*1024)
	}
	if h.CPUModel != "" || h.CPUCores != 0 || h.THP != "" || h.OSName != "" || h.SMT != "" {
		t.Errorf("unreadable specs must stay zero, got %+v", *h)
	}
}

// No /proc, no /sys, no /etc (a stripped container): the manifest carries no host
// block at all rather than a struct full of blanks
func TestCollectHostMissingRoot(t *testing.T) {
	if h := collectHostAt(filepath.Join(t.TempDir(), "nonexistent")); h != nil {
		t.Errorf("collectHostAt = %+v for a missing root, want nil", h)
	}
}

func TestCollectHostMalformed(t *testing.T) {
	root := fakeHostRoot(t)
	writeProcFile(t, root, "proc/meminfo", "MemTotal:       not-a-number kB\n")
	writeProcFile(t, root, "sys/kernel/mm/transparent_hugepage/enabled", "always madvise never\n")
	writeProcFile(t, root, "sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq", "garbage\n")
	writeProcFile(t, root, "sys/devices/system/cpu/smt/active", "maybe\n")
	h := collectHostAt(root)
	if h == nil {
		t.Fatal("collectHostAt returned nil")
	}
	if h.MemTotal != 0 || h.THP != "" || h.CPUMaxKHz != 0 || h.SMT != "" {
		t.Errorf("malformed sources must read as unknown, got %+v", *h)
	}
	if h.CPUModel == "" || h.CPUCores != 4 {
		t.Errorf("a malformed source must not poison the others: %+v", *h)
	}
}

// The real host: CollectEnv must fill the manifest on Linux, not leave it nil
func TestCollectEnvHostOnLinux(t *testing.T) {
	e := collectEnv("2026-07-14T00:00:00Z", Executable{Revision: "deadbeef"})
	if e.Host == nil {
		t.Fatal("CollectEnv().Host = nil on linux")
	}
	if e.Host.CPUModel == "" && e.Host.CPUCores == 0 && e.Host.MemTotal == 0 {
		t.Errorf("Host carries no CPU or memory spec: %+v", *e.Host)
	}
	if e.GOGC == 0 {
		t.Error("GOGC = 0, want the effective GC percent (100 by default)")
	}
	// gcSettings reads the percent by writing -1 and putting the old value back: a
	// second read must see that value again, not the -1 (GC off) it briefly wrote
	if again, _ := gcSettings(); again != e.GOGC {
		t.Errorf("GOGC read back as %d after gcSettings, want it restored to %d", again, e.GOGC)
	}
}
