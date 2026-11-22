package workload

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestKeepAliveProbeSumsInTrafficSamples(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"sampled":7,"enabled":0,"unresolved":2}`))
	}))
	defer srv.Close()
	ctrl := control.Dial(strings.TrimPrefix(srv.URL, "http://"))
	var k keepAliveProbe
	if k.schedule(ctrl, time.Now(), 100*time.Millisecond) {
		t.Fatal("short warmup scheduled a warmup probe")
	}
	k.start(ctrl, time.Now(), 40*time.Millisecond, "window")
	time.Sleep(100 * time.Millisecond)
	snaps := keepAliveObserved(control.Snap{KeepAlive: &metric.KeepAliveSample{}}, control.Snap{})
	got := k.merge(snaps)
	if got.Samples != keepAliveSamples || got.Sampled != 7*keepAliveSamples || got.Unresolved != 2*keepAliveSamples || !got.InWindow || got.Phase != "window" {
		t.Fatalf("%+v", got)
	}
	var late keepAliveProbe
	if !late.schedule(ctrl, time.Now().Add(time.Hour), time.Second) {
		t.Fatal("warmup probe not scheduled")
	}
	before := calls.Load()
	if got := late.merge(&result.ServerKeepAlive{Sampled: 3, Phase: "window_start"}); got.Sampled != 3 || calls.Load() != before {
		t.Fatalf("stopped probe ran or replaced snapshot sample: %+v", got)
	}
	var none keepAliveProbe
	if got := none.merge(nil); got != nil {
		t.Fatalf("unscheduled probe produced %+v", got)
	}
}
