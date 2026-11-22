package workload

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestKeepAliveProbePrefersInTrafficSample(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"sampled":7,"enabled":0}`))
	}))
	defer srv.Close()
	ctrl := control.Dial(strings.TrimPrefix(srv.URL, "http://"))
	var k keepAliveProbe
	timer := k.schedule(ctrl, time.Now(), 0, 0)
	time.Sleep(50 * time.Millisecond)
	snaps := keepAliveObserved(control.Snap{KeepAlive: &metric.KeepAliveSample{}}, control.Snap{})
	got := k.merge(timer, snaps)
	if got.Sampled != 7 || got.Phase != "window" {
		t.Fatalf("%+v", got)
	}
	var late keepAliveProbe
	timer = late.schedule(ctrl, time.Now().Add(time.Hour), time.Second, time.Second)
	if got := late.merge(timer, &result.ServerKeepAlive{Sampled: 3, Phase: "window_start"}); got.Sampled != 3 {
		t.Fatalf("unfired probe replaced snapshot sample: %+v", got)
	}
}
