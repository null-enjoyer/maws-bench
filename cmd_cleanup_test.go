package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/srv"
)

func cleanupEchoServer(t *testing.T) (string, string) {
	t.Helper()
	a, err := srv.Get("maws-conn")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h, err := a.ServeEcho(ln, srv.Options{MaxMessageSize: 1 << 20})
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	c, err := control.Serve("127.0.0.1:0", control.Providers{Live: h.Live})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return "ws://" + ln.Addr().String() + "/", c.Addr()
}

func cleanupDial(t *testing.T, wsURL string) *websocket.Conn {
	t.Helper()
	c, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.WriteMessage(websocket.BinaryMessage, []byte("probe")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCleanupAfterPublicSocketChurn(t *testing.T) {
	t.Parallel()
	wsURL, ctrlAddr := cleanupEchoServer(t)
	base, err := observeBaseline(ctrlAddr)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		c := cleanupDial(t, wsURL)
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var observations []cleanupObservation
	var final cleanupOutcome
	out, err := observeCleanup(ctrlAddr, &base, func(kind string, value any) {
		switch kind {
		case "cleanup_resources":
			observations = append(observations, value.(cleanupObservation))
		case "cleanup_outcome":
			final = value.(cleanupOutcome)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.LiveAvailable || !out.LiveDrained || out.TimedOut || out.LastLive != 0 {
		t.Fatalf("cleanup outcome = %+v", out)
	}
	if out.Settled == nil || out.Delta == nil || len(observations) != 4 || !observations[3].Settled {
		t.Fatalf("missing resource observations: outcome %+v, observations %+v", out, observations)
	}
	if observations[3].ElapsedNs < cleanupWaitTimeout.Nanoseconds() || !final.LiveDrained {
		t.Fatalf("early observation or missing outcome: %+v, %+v", observations[3], final)
	}
}

func TestCleanupReportsLiveConnectionDeadline(t *testing.T) {
	t.Parallel()
	wsURL, ctrlAddr := cleanupEchoServer(t)
	base, err := observeBaseline(ctrlAddr)
	if err != nil {
		t.Fatal(err)
	}
	c := cleanupDial(t, wsURL)
	defer func() { _ = c.Close() }()
	started := time.Now()
	out, err := observeCleanup(ctrlAddr, &base, func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	if !out.LiveAvailable || out.LiveDrained || !out.TimedOut || out.LastLive != 1 || out.Reason == "" {
		t.Fatalf("cleanup outcome = %+v, want explicit live timeout", out)
	}
	if time.Since(started) < cleanupWaitTimeout || time.Since(started) > cleanupWaitTimeout+cleanupReadTimeout+time.Second {
		t.Fatalf("cleanup elapsed %s exceeds bounded observation window", time.Since(started))
	}
}

func TestCleanupUnavailableLiveCount(t *testing.T) {
	s, err := control.Serve("127.0.0.1:0", control.Providers{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err := observeBaseline(s.Addr()); err == nil {
		t.Fatal("baseline accepted an unavailable live count")
	}
	var final cleanupOutcome
	out, err := observeCleanup(s.Addr(), nil, func(kind string, value any) {
		if kind == "cleanup_outcome" {
			final = value.(cleanupOutcome)
		}
	})
	if err == nil || out.LiveAvailable || out.LiveDrained || final.Reason == "" {
		t.Fatalf("unavailable outcome = %+v, final %+v, error %v", out, final, err)
	}
}

func TestCleanupControlFailureCancelsRequest(t *testing.T) {
	t.Parallel()
	finished := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/live" {
			<-r.Context().Done()
			close(finished)
			return
		}
		_ = json.NewEncoder(w).Encode(control.Resources{Snap: control.Snap{Live: 1}, LiveAvailable: true})
	}))
	defer s.Close()
	started := time.Now()
	out, err := observeCleanup(strings.TrimPrefix(s.URL, "http://"), nil, func(string, any) {})
	if !errors.Is(err, context.DeadlineExceeded) || out.LiveDrained || out.Reason == "" {
		t.Fatalf("stalled cleanup outcome = %+v, error %v", out, err)
	}
	if time.Since(started) > cleanupReadTimeout+time.Second {
		t.Fatalf("control failure exceeded request budget: %s", time.Since(started))
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("canceled control handler did not exit")
	}
}

func TestResourceDeltaRequiresComparableSources(t *testing.T) {
	base := control.Resources{
		Snap: control.Snap{RSS: 100, RSSOk: true, RSSSource: "Pss", Mem: metric.MemSample{HeapInuse: 1000, HeapObjects: 10, Goroutines: 5}},
		FDs:  4, FDsAvailable: true,
	}
	end := control.Resources{
		Snap: control.Snap{RSS: 80, RSSOk: true, RSSSource: "Pss", Mem: metric.MemSample{HeapInuse: 800, HeapObjects: 8, Goroutines: 3}},
		FDs:  3, FDsAvailable: true,
	}
	d := resourceDelta(&base, end)
	if d.FDs == nil || *d.FDs != -1 || d.ResidentBytes == nil || *d.ResidentBytes != -20 || d.HeapInuse != -200 || d.HeapObjects != -2 || d.Goroutines != -2 {
		t.Fatalf("delta = %+v", d)
	}
	end.RSSSource = "VmRSS"
	end.FDsAvailable = false
	d = resourceDelta(&base, end)
	if d.FDs != nil || d.ResidentBytes != nil || d.ResidentSource != "" {
		t.Fatalf("delta compares unavailable or different sources: %+v", d)
	}
	if resourceDelta(nil, end) != nil {
		t.Fatal("resource delta accepted an unavailable baseline")
	}
}
