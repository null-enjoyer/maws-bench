package workload

import (
	"context"
	"errors"
	"fmt"
	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/result"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestChurnAsymmetry verifies the failure and slow-cycle caveat thresholds
func TestChurnAsymmetry(t *testing.T) {
	cases := []struct {
		name               string
		hs, fails, slow    int64
		wantFail, wantSlow bool
	}{
		{"clean rep", 100000, 0, 0, false, false},
		{"fails at threshold", 1000, 100, 0, false, false}, // fails == hs/10: not over
		{"fails above threshold", 1000, 101, 0, true, false},
		{"slow at threshold", 1000, 0, 10, false, false}, // slow == 1%: not over
		{"slow above threshold, zero fails", 1000, 0, 11, false, true},
		{"slow-cycle rep", 6474, 0, 6400, false, true}, // nearly every cycle is slow
		{"both degraded", 1000, 200, 500, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			notes := churnAsymmetry(tc.hs, tc.fails, tc.slow)
			var gotFail, gotSlow bool
			for _, n := range notes {
				switch {
				case strings.Contains(n, "churn failure"):
					gotFail = true
				case strings.Contains(n, ">=500ms"):
					gotSlow = true
				}
			}
			if gotFail != tc.wantFail || gotSlow != tc.wantSlow {
				t.Errorf("churnAsymmetry(%d, %d, %d) = %q; want fail-note=%v slow-note=%v",
					tc.hs, tc.fails, tc.slow, notes, tc.wantFail, tc.wantSlow)
			}
			want := 0
			if tc.wantFail {
				want++
			}
			if tc.wantSlow {
				want++
			}
			if len(notes) != want {
				t.Errorf("churnAsymmetry(%d, %d, %d) = %d notes %q; want %d",
					tc.hs, tc.fails, tc.slow, len(notes), notes, want)
			}
		})
	}
}

// TestChurnAsymmetrySlowNoteCounts verifies that slow-cycle notes carry the counts
func TestChurnAsymmetrySlowNoteCounts(t *testing.T) {
	notes := churnAsymmetry(6474, 0, 6400)
	if len(notes) != 1 {
		t.Fatalf("notes = %q; want exactly one", notes)
	}
	for _, frag := range []string{"6400", "6474", "delayed stage"} {
		if !strings.Contains(notes[0], frag) {
			t.Errorf("slow-handshake note %q missing %q", notes[0], frag)
		}
	}
}

// TestSlowChurnCycleThreshold pins the boundary to 500ms; drifting it would silently change SlowHandshakes across runs
func TestSlowChurnCycleThreshold(t *testing.T) {
	if slowChurnCycleNanos != 500_000_000 {
		t.Errorf("slowChurnCycleNanos = %d; want 500ms in ns", slowChurnCycleNanos)
	}
}

func TestChurnProbeValidatesEcho(t *testing.T) {
	for _, client := range []string{"gorilla", "maws"} {
		t.Run(client, func(t *testing.T) {
			previous := LoadClient()
			UseLoadClient(client)
			defer UseLoadClient(previous)
			cases := []struct {
				name      string
				typ       maws.MessageType
				payload   string
				wantError bool
			}{
				{"correct", maws.Binary, "ping", false},
				{"wrong type", maws.Text, "ping", true},
				{"wrong payload", maws.Binary, "pong", true},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						var up maws.Upgrader
						c, err := up.Upgrade(w, r)
						if err != nil {
							return
						}
						defer c.CloseNow()
						if _, _, err = c.ReadMessage(); err == nil {
							_ = c.WriteMessage(tc.typ, []byte(tc.payload))
						}
					}))
					defer s.Close()
					deadline := time.Now().Add(time.Second)
					stage, err := churnProbe(context.Background(), "ws"+strings.TrimPrefix(s.URL, "http"), "127.0.0.2", []byte("ping"), deadline)
					if (err != nil) != tc.wantError {
						t.Fatalf("error=%v, wantError=%v", err, tc.wantError)
					}
					if tc.wantError && stage != churnEcho {
						t.Fatalf("stage=%s, want echo", stage)
					}
				})
			}
		})
	}
}

func TestChurnProbeBoundsMissingEcho(t *testing.T) {
	for _, client := range []string{"gorilla", "maws"} {
		t.Run(client, func(t *testing.T) {
			previous := LoadClient()
			UseLoadClient(client)
			defer UseLoadClient(previous)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var up maws.Upgrader
				c, err := up.Upgrade(w, r)
				if err != nil {
					return
				}
				defer c.CloseNow()
				if _, _, err = c.ReadMessage(); err == nil {
					_, _, _ = c.ReadMessage()
				}
			}))
			defer s.Close()
			start := time.Now()
			stage, err := churnProbe(context.Background(), "ws"+strings.TrimPrefix(s.URL, "http"), "127.0.0.2", []byte("ping"), start.Add(50*time.Millisecond))
			var ne net.Error
			if stage != churnRead || !errors.As(err, &ne) || !ne.Timeout() {
				t.Fatalf("stage=%s error=%v, want read timeout", stage, err)
			}
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("missing echo returned after %s", elapsed)
			}
		})
	}
}

func TestChurnProbeCancellationClosesReader(t *testing.T) {
	received := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var up maws.Upgrader
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if _, _, err = c.ReadMessage(); err == nil {
			close(received)
			_, _, _ = c.ReadMessage()
		}
	}))
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-received:
			cancel()
		case <-ctx.Done():
		}
	}()
	stage, err := churnProbe(ctx, "ws"+strings.TrimPrefix(s.URL, "http"), "127.0.0.2", []byte("ping"), time.Now().Add(time.Second))
	if stage != churnRead || err == nil || ctx.Err() == nil {
		t.Fatalf("stage=%s error=%v context=%v", stage, err, ctx.Err())
	}
}

func TestChurnFailureAccountingKeepsEveryFailedStage(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var up maws.Upgrader
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if _, _, err = c.ReadMessage(); err == nil {
			_ = c.WriteMessage(maws.Binary, []byte("pong"))
		}
	}))
	defer s.Close()
	ctrlServer, err := control.Serve("127.0.0.1:0", control.Providers{})
	if err != nil {
		t.Fatal(err)
	}
	defer ctrlServer.Close()
	res, err := (churnDriver{}).Run("ws"+strings.TrimPrefix(s.URL, "http"), control.Dial(ctrlServer.Addr()), Params{Conns: 1, Duration: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != result.Fail || res.Ops != 0 || res.Fails == 0 || res.Churn == nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Churn.Attempts != res.Ops+res.Fails || res.Churn.EchoFailures != res.Fails {
		t.Fatalf("lost failed-cycle accounting: %+v", res.Churn)
	}
	if len(res.Churn.ErrorSamples) == 0 || res.Churn.ErrorSamples[0].Stage != "echo" {
		t.Fatalf("error samples=%+v", res.Churn.ErrorSamples)
	}
}

func TestChurnFailureSamplesAreBounded(t *testing.T) {
	var failures churnCounters
	for stage := churnDial; stage < churnStageCount; stage++ {
		for n := 0; n < 10; n++ {
			failures.record(stage, fmt.Errorf("%d %s", n, strings.Repeat("x", 1000)))
		}
	}
	accounting := failures.accounting()
	if len(accounting.ErrorSamples) != int(churnStageCount)*errorSamplesPerStage {
		t.Fatalf("error samples=%d", len(accounting.ErrorSamples))
	}
	for _, sample := range accounting.ErrorSamples {
		if len(sample.Message) > errorSampleBytes {
			t.Fatalf("sample size=%d", len(sample.Message))
		}
	}
	for stage := churnDial; stage < churnStageCount; stage++ {
		if failures.stages[stage].count.Load() != 10 {
			t.Fatalf("%s failures=%d", stage, failures.stages[stage].count.Load())
		}
	}
}

func TestChurnRunCancelsWorkersOnControlFailure(t *testing.T) {
	for _, client := range []string{"gorilla", "maws"} {
		t.Run(client, func(t *testing.T) {
			previous := LoadClient()
			UseLoadClient(client)
			defer UseLoadClient(previous)
			received := make(chan struct{})
			closed := make(chan struct{})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(closed)
				var up maws.Upgrader
				c, err := up.Upgrade(w, r)
				if err != nil {
					return
				}
				defer c.CloseNow()
				if _, _, err = c.ReadMessage(); err == nil {
					close(received)
					_, _, _ = c.ReadMessage()
				}
			}))
			defer s.Close()
			ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-received:
				case <-time.After(time.Second):
				}
				http.Error(w, "snapshot failed", http.StatusInternalServerError)
			}))
			defer ctrl.Close()
			start := time.Now()
			res, err := (churnDriver{}).Run("ws"+strings.TrimPrefix(s.URL, "http"), control.Dial(strings.TrimPrefix(ctrl.URL, "http://")), Params{Conns: 1, Duration: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != result.Fail || !strings.Contains(res.Reason, "ctrl start") {
				t.Fatalf("result=%+v", res)
			}
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Fatalf("control failure returned after %s", elapsed)
			}
			if res.Churn == nil || res.Churn.Attempts != 1 || res.Churn.ReadFailures != 0 || res.Fails != 0 || len(res.Churn.ErrorSamples) != 0 {
				t.Fatalf("control cancellation counted as a workload failure: %+v", res)
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("worker left its WebSocket open")
			}
		})
	}
}
