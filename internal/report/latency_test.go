package report

import (
	"testing"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestLatencyIncompleteScheduleCannotSupplyBounds(t *testing.T) {
	r := result.Result{Cell: result.Cell{Lib: "maws-conn", Workload: "latency"}, Status: result.ClientBound, Ops: 1, E2EP99: 10,
		Latency: &result.LatencyAccounting{ScheduleVersion: 1, Planned: 2, Started: 1, Written: 1, Received: 1, Missed: 1}}
	s := aggregate([]result.Result{r})
	if len(s) != 1 || len(s[0].BoundMetrics) != 0 {
		t.Fatalf("missing scheduled message became a bound: %+v", s)
	}
}

func TestLatencyMethodSeparatesHistoricalRows(t *testing.T) {
	legacy := result.Cell{Lib: "maws-conn", Workload: "latency", Pinned: true}
	current := legacy
	current.LatencyMethod = &result.LatencyMethod{Version: 1, Client: "gorilla", PinPolicy: "physical-cores-v1"}
	other := current
	m := *current.LatencyMethod
	m.DurationNs = 16e9
	other.LatencyMethod = &m
	if cellKey(legacy) == cellKey(current) || rowKey(legacy) == rowKey(current) || rowKey(current) == rowKey(other) {
		t.Fatal("different latency methods merged")
	}
}
