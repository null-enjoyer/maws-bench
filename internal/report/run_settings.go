package report

import (
	"os"
	"sort"
	"strings"
)

// RunSettings records which process profiles were enabled without exposing file paths
func RunSettings() map[string]string {
	out := make(map[string]string)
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
