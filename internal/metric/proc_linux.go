//go:build linux

package metric

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// RSS returns process resident memory in bytes plus its source, preferring smaps_rollup Pss over status VmRSS
func RSS() (bytes uint64, source string, ok bool) {
	if pss, ok := readPss("/proc/self/smaps_rollup"); ok {
		return pss, "smaps_rollup.Pss", true
	}
	if rss, ok := readVMRSS("/proc/self/status"); ok {
		return rss, "status.VmRSS", true
	}
	return 0, "", false
}

// Pss field (kB) from a smaps-style file, returned in bytes
func readPss(path string) (uint64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "Pss:") {
			return kbField(line), true
		}
	}
	return 0, false
}

// VmRSS field (kB) from a /proc status file, returned in bytes
func readVMRSS(path string) (uint64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "VmRSS:") {
			return kbField(line), true
		}
	}
	return 0, false
}

// Parses a "Name: <value> kB" /proc line to bytes
func kbField(line string) uint64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	kb, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	return kb * 1024
}
