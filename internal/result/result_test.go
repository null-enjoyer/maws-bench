package result

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestDiagnosticFieldsMarshal: started_at_ns appears on every row, churn-only fails/slow_handshakes omitted when zero
func TestDiagnosticFieldsMarshal(t *testing.T) {
	full, err := json.Marshal(Result{StartedAtNs: 123, Fails: 4, SlowHandshakes: 5})
	if err != nil {
		t.Fatal(err)
	}
	for _, frag := range []string{`"started_at_ns":123`, `"fails":4`, `"slow_handshakes":5`} {
		if !strings.Contains(string(full), frag) {
			t.Errorf("marshaled result missing %s: %s", frag, full)
		}
	}

	empty, err := json.Marshal(Result{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(empty), `"started_at_ns":0`) {
		t.Errorf("started_at_ns must appear on every row, even unset: %s", empty)
	}
	for _, key := range []string{`"fails"`, `"slow_handshakes"`} {
		if strings.Contains(string(empty), key) {
			t.Errorf("churn-only field %s must be omitted when zero: %s", key, empty)
		}
	}
}

func TestAccountingPreservesObservedZeros(t *testing.T) {
	r := Result{
		Idle:      &IdleAccounting{},
		Broadcast: &BroadcastAccounting{},
		Churn:     &ChurnAccounting{},
		Latency:   &LatencyAccounting{},
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Result
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Idle == nil || decoded.Broadcast == nil || decoded.Churn == nil || decoded.Latency == nil {
		t.Fatalf("observed zero accounting disappeared: %s", data)
	}
	for _, fragment := range []string{`"live":0`, `"delivered_in_window":0`, `"invalid_deliveries":0`, `"incomplete_subscribers":0`, `"read_failures":0`} {
		if !strings.Contains(string(data), fragment) {
			t.Errorf("observed zero missing %s: %s", fragment, data)
		}
	}
}

func TestLiveUnavailablePreservesLegacyTypedIdle(t *testing.T) {
	var legacy Result
	if err := json.Unmarshal([]byte(`{"workload":"idle","status":"ok","idle":{"requested":2,"established":2,"live":2,"reached_live":true,"dial_failures":0}}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Idle == nil || legacy.Idle.LiveUnavailable || legacy.Idle.Live != 2 {
		t.Fatalf("legacy observed population changed: %+v", legacy.Idle)
	}
	partial := Result{Idle: &IdleAccounting{Requested: 2, Established: 1, LiveUnavailable: true, DialFailures: 1, ErrorSamples: []ErrorSample{{Stage: "dial", Message: "connection refused"}}}}
	data, err := json.Marshal(partial)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Result
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Idle == nil || !decoded.Idle.LiveUnavailable || decoded.Idle.DialFailures != 1 || len(decoded.Idle.ErrorSamples) != 1 {
		t.Fatalf("partial population/error evidence lost: %s", data)
	}
	data, err = json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "live_unavailable") {
		t.Fatalf("legacy observed population gained an unavailable flag: %s", data)
	}
}

func TestLegacyAccountingRemainsUnavailable(t *testing.T) {
	var r Result
	if err := json.Unmarshal([]byte(`{"workload":"churn","status":"ok","ops":100,"fails":3}`), &r); err != nil {
		t.Fatal(err)
	}
	if r.Idle != nil || r.Broadcast != nil || r.Churn != nil || r.Fails != 3 {
		t.Fatalf("legacy accounting was invented: %+v", r)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"idle":`, `"broadcast":`, `"churn":`} {
		if strings.Contains(string(data), key) {
			t.Errorf("unavailable accounting %s was emitted: %s", key, data)
		}
	}
}
