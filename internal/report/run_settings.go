package report

import (
	"os"
	"sort"
	"strings"
)

// RunSettings records explicit engine and load-generator overrides
func RunSettings() map[string]string {
	out := make(map[string]string)
	for _, name := range []string{
		"MAWS_DIAG_ADMISSION", "MAWS_DIAG_ACCEPTORS", "MAWS_DIAG_WORKERS", "MAWS_DIAG_SPIN",
		"MAWS_DIAG_ECHO_NO_WIRE_COUNT", "MAWS_DIAG_ECHO_LOCAL_COUNT",
		"MAWS_DIAG_ECHO_SEQUENTIAL", "MAWS_DIAG_ECHO_REUSE_READ",
	} {
		if value := os.Getenv(name); value != "" {
			out[name] = value
		}
	}
	for _, name := range []string{"WSBENCH_CPUPROFILE", "WSBENCH_MEMPROFILE", "WSBENCH_LOAD_CPUPROFILE"} {
		if os.Getenv(name) != "" {
			out[name] = "enabled"
		}
	}
	return out
}

func runSettingsText(settings map[string]string) string {
	keys := make([]string, 0, len(settings))
	for key := range settings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+settings[key])
	}
	return strings.Join(parts, ", ")
}
