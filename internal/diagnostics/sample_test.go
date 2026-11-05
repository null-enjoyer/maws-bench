package diagnostics

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHostDeltaDistinguishesZeroMissingAndReset(t *testing.T) {
	before := HostSample{Counters: map[string]uint64{"zero": 0, "up": 4, "reset": 9, "gone": 1}}
	after := HostSample{Counters: map[string]uint64{"zero": 0, "up": 7, "reset": 1, "new": 2}}
	deltas := HostDelta(before, after)
	for _, name := range []string{"gone", "new"} {
		if deltas[name].Status != "missing" || deltas[name].Value != nil {
			t.Fatalf("%s delta = %+v", name, deltas[name])
		}
	}
	if deltas["reset"].Status != "reset" || deltas["reset"].Value != nil {
		t.Fatalf("reset delta = %+v", deltas["reset"])
	}
	if deltas["zero"].Status != "ok" || deltas["zero"].Value == nil || *deltas["zero"].Value != 0 {
		t.Fatalf("zero delta = %+v", deltas["zero"])
	}
	if deltas["up"].Value == nil || *deltas["up"].Value != 3 {
		t.Fatalf("up delta = %+v", deltas["up"])
	}
	encoded, err := json.Marshal(deltas)
	if err != nil || !strings.Contains(string(encoded), `"value":0`) {
		t.Fatalf("zero lost in json: %s, %v", encoded, err)
	}
}
