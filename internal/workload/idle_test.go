package workload

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gorillaws "github.com/gorilla/websocket"
	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestIdleResultRequiresCompleteRetention(t *testing.T) {
	base := control.Snap{RSS: 1000, Mem: metric.MemSample{HeapInuse: 2000, StackInuse: 1000, Goroutines: 5}}
	full := control.Snap{RSS: 101000, RSSSource: "test", Mem: metric.MemSample{HeapInuse: 202000, StackInuse: 31000, Goroutines: 10005}}
	for _, tc := range []struct {
		name       string
		accounting result.IdleAccounting
		status     result.Status
		reason     string
	}{
		{
			name:       "all held",
			accounting: result.IdleAccounting{Requested: 10000, Established: 10000, Live: 10000, ReachedLive: true},
			status:     result.OK,
		},
		{
			name:       "one lost connection",
			accounting: result.IdleAccounting{Requested: 10000, Established: 10000, Live: 9999, ReachedLive: true},
			status:     result.Fail,
			reason:     "9999 of 10000 established idle connections live",
		},
		{
			name:       "dial shortfall",
			accounting: result.IdleAccounting{Requested: 10001, Established: 10000, Live: 10000, ReachedLive: true, DialFailures: 1},
			status:     result.Fail,
			reason:     "10000 of 10001 requested idle connections (1 dial failures)",
		},
		{
			name:       "accept shortfall",
			accounting: result.IdleAccounting{Requested: 10000, Established: 10000, Live: 10000},
			status:     result.Fail,
			reason:     "never reported all 10000 established connections live",
		},
		{
			name:       "live overcount",
			accounting: result.IdleAccounting{Requested: 10000, Established: 10000, Live: 10001, ReachedLive: true},
			status:     result.Fail,
			reason:     "10001 of 10000 established idle connections live",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := idleResult(base, full, tc.accounting, time.Second)
			if res.Status != tc.status || !strings.Contains(res.Reason, tc.reason) {
				t.Fatalf("status=%s reason=%q, want %s containing %q", res.Status, res.Reason, tc.status, tc.reason)
			}
			if res.Idle == nil || !reflect.DeepEqual(*res.Idle, tc.accounting) || res.IdleConns != 10000 || res.Ops != 10000 {
				t.Fatalf("lost connection accounting: %+v", res)
			}
			if res.StackInusePerConn == nil || *res.StackInusePerConn != 3 {
				t.Fatalf("stack metric: %+v", res.StackInusePerConn)
			}
			if res.BytesPerConn != 10 || res.HeapInusePerConn != 20 || res.GoroutinesPerConn != 1 {
				t.Fatalf("raw diagnostic metrics changed: %+v", res)
			}
			if tc.status == result.OK {
				if res.Reason != "" || len(res.Asymmetry) != 0 {
					t.Fatalf("healthy result has failure diagnostics: %+v", res)
				}
			} else if len(res.Asymmetry) == 0 || !strings.Contains(res.Reason, "memory figures are diagnostic") {
				t.Fatalf("incomplete measurement lacks failure diagnostics: %+v", res)
			}
		})
	}
}

func TestIdleSuccessfulSnapshotWithoutLiveCounterStaysUnavailable(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var up maws.Upgrader
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, _, _ = c.ReadMessage()
	}))
	defer peer.Close()
	res, err := (idleDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), testCtrlClient(t), Params{TargetConns: 1, Duration: time.Millisecond})
	if err != nil || res.Status != result.Fail || res.Idle == nil || !res.Idle.LiveUnavailable {
		t.Fatalf("unknown live population became observed: result=%+v err=%v", res, err)
	}
	if !strings.Contains(res.Reason, "live population was unavailable") || strings.Contains(res.Reason, "reported 0 of") {
		t.Fatalf("unknown live population became a zero observation: %s", res.Reason)
	}
}

func TestIdleRunClosesConnectionsOnSnapshotFailure(t *testing.T) {
	for _, client := range []string{"gorilla", "maws"} {
		t.Run(client, func(t *testing.T) {
			previous := LoadClient()
			UseLoadClient(client)
			t.Cleanup(func() { UseLoadClient(previous) })

			closed := make(chan struct{}, 1)
			up := gorillaws.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := up.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				t.Cleanup(func() { _ = c.Close() })
				_, _, _ = c.ReadMessage()
				_ = c.Close()
				closed <- struct{}{}
			}))
			defer ws.Close()

			var settles atomic.Int32
			ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/settle" && settles.Add(1) > 1 {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				_ = json.NewEncoder(w).Encode(control.Snap{Live: 1})
			}))
			defer ctrl.Close()

			res, err := (idleDriver{}).Run("ws"+strings.TrimPrefix(ws.URL, "http"), control.Dial(strings.TrimPrefix(ctrl.URL, "http://")), Params{TargetConns: 1, Duration: time.Millisecond})
			if err != nil || res.Status != result.Fail || !strings.HasPrefix(res.Reason, "ctrl full:") {
				t.Fatalf("result=%+v err=%v", res, err)
			}
			if res.Ops != 1 || res.IdleConns != 1 || res.Idle == nil || !res.Idle.LiveUnavailable || res.Idle.Established != 1 || res.Idle.Requested != 1 || !strings.Contains(res.Reason, "established 1 of 1 requested") {
				t.Fatalf("snapshot failure fabricated live population or lost established counts: %+v", res)
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("client connection remained open after the control snapshot failed")
			}
		})
	}
}

func TestIdleRunRecordsAllDialFailures(t *testing.T) {
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer ws.Close()
	ctrl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(control.Snap{})
	}))
	defer ctrl.Close()

	res, err := (idleDriver{}).Run("ws"+strings.TrimPrefix(ws.URL, "http"), control.Dial(strings.TrimPrefix(ctrl.URL, "http://")), Params{TargetConns: 2, Duration: time.Millisecond})
	if err != nil || res.Status != result.Fail || res.Idle == nil || !res.Idle.LiveUnavailable || res.Idle.DialFailures != 2 || len(res.Idle.ErrorSamples) != 1 || res.Idle.ErrorSamples[0].Stage != "dial" {
		t.Fatalf("result=%+v err=%v", res, err)
	}
	if !strings.Contains(res.Reason, "established 0 of 2 requested connections (2 dial failures)") {
		t.Fatalf("zero successful connections lost accounting: %+v", res)
	}
}
