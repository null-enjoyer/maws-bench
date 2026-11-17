package report

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRunSettingsWhitelistAndProfilePrivacy(t *testing.T) {
	t.Setenv("WSBENCH_LOAD_CPUPROFILE", "/private/profile.pprof")
	t.Setenv("PRIVATE_TOKEN", "secret")
	got := RunSettings()
	if got["WSBENCH_LOAD_CPUPROFILE"] != "enabled" {
		t.Fatal(got)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "/private") || strings.Contains(string(data), "secret") {
		t.Fatal(string(data))
	}
}
