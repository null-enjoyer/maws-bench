package control

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLiveCountAvailability(t *testing.T) {
	for _, available := range []bool{false, true} {
		t.Run(map[bool]string{false: "unavailable", true: "zero"}[available], func(t *testing.T) {
			p := Providers{}
			if available {
				p.Live = func() int { return 0 }
			}
			s, err := Serve("127.0.0.1:0", p)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			c := Dial(s.Addr())
			live, err := c.Live(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if live.Live != 0 || live.Available != available {
				t.Fatalf("live = %+v, available = %v", live, available)
			}
			snapshot, err := c.Snapshot(false)
			if err != nil {
				t.Fatal(err)
			}
			if snapshot.LiveUnavailable == available {
				t.Fatalf("snapshot = %+v, available = %v", snapshot, available)
			}
			resources, err := c.Resources(context.Background(), false)
			if err != nil {
				t.Fatal(err)
			}
			if resources.Live != 0 || resources.LiveAvailable != available || resources.Mem.Goroutines < 1 {
				t.Fatalf("resources = %+v, available = %v", resources, available)
			}
		})
	}
}

func TestControlReadErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "status", status: http.StatusServiceUnavailable, body: "unavailable"},
		{name: "malformed", status: http.StatusOK, body: "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer s.Close()
			c := Dial(strings.TrimPrefix(s.URL, "http://"))
			if _, err := c.Live(context.Background()); err == nil {
				t.Fatal("Live accepted an invalid response")
			}
			if _, err := c.Resources(context.Background(), true); err == nil {
				t.Fatal("Resources accepted an invalid response")
			}
		})
	}
}

func TestControlRequestDeadlineCancelsHandler(t *testing.T) {
	finished := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		close(finished)
	}))
	defer s.Close()
	c := Dial(strings.TrimPrefix(s.URL, "http://"))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := c.Live(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Live error = %v, want deadline exceeded", err)
	}
	if time.Since(started) > time.Second {
		t.Fatal("request exceeded its context budget")
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("canceled control handler did not exit")
	}
}

func TestWaitReadyHonorsTimeoutAndStatus(t *testing.T) {
	for _, stalled := range []bool{false, true} {
		t.Run(map[bool]string{false: "status", true: "stalled"}[stalled], func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if stalled {
					<-r.Context().Done()
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer s.Close()
			c := Dial(strings.TrimPrefix(s.URL, "http://"))
			started := time.Now()
			if err := c.WaitReady(50 * time.Millisecond); err == nil {
				t.Fatal("WaitReady accepted a failed control endpoint")
			}
			if time.Since(started) > time.Second {
				t.Fatal("WaitReady exceeded its readiness budget")
			}
		})
	}
}
