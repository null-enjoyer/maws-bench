package report

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func latencyMethodKey(c result.Cell) string {
	if c.LatencyMethod == nil {
		return ""
	}
	encoded, _ := json.Marshal(c.LatencyMethod)
	return "|" + string(encoded)
}

func latencyMethodLabel(c result.Cell) string {
	m := c.LatencyMethod
	if m == nil {
		return "legacy timing/client/placement unspecified"
	}
	return fmt.Sprintf("schedule v%d, %s warmup/%s window, %s buffers %d/%dB, %s", m.Version,
		time.Duration(m.WarmupNs), time.Duration(m.DurationNs), m.Client, m.ReadBufferBytes, m.WriteBufferBytes, m.PinPolicy)
}

func latencyScheduleComplete(r result.Result) bool {
	a := r.Latency
	return a == nil || a.ScheduleVersion == 0 || (a.Planned > 0 && a.Started == a.Planned && a.Written == a.Planned && a.Missed == 0)
}
