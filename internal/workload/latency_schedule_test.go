package workload

import (
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestLatencyScheduleCountsPhasesAndBoundaries(t *testing.T) {
	for _, pacing := range []string{PacingSpread, PacingBatch} {
		for _, warmup := range []time.Duration{0, time.Nanosecond, 25 * time.Millisecond, time.Second} {
			p := Params{Rate: 7, Warmup: warmup, Duration: 1400 * time.Millisecond, Pacing: pacing}
			interval, _, err := latencySchedule(3, p)
			if err != nil {
				t.Fatal(err)
			}
			for i := range 3 {
				phase := latencyPhase(i, 3, interval, pacing)
				var want int64
				for at := phase; at < warmup+p.Duration; at += interval {
					if at >= warmup {
						want++
					}
				}
				got := gridCount(warmup+p.Duration, phase, interval) - gridCount(warmup, phase, interval)
				if got != want {
					t.Fatalf("%s warmup=%s phase=%s got=%d want=%d", pacing, warmup, phase, got, want)
				}
			}
		}
	}
}

func TestLatencyGraceSendsOnlyScheduledMessages(t *testing.T) {
	shortDrain(t, 100*time.Millisecond, 30*time.Millisecond)
	c := newFakeEchoConn(0, 0)
	res := runFakeLatency(t, []loadConn{c}, Params{Size: 64, Rate: 50, Warmup: 25 * time.Millisecond, Duration: 51 * time.Millisecond})
	if res.Status != result.OK || res.Latency.Planned != 2 || res.Latency.Written != 2 || res.Ops != 2 || c.n != 4 {
		t.Fatalf("warmup/grace schedule: writes=%d result=%+v accounting=%+v", c.n, res, res.Latency)
	}
}

type slowLatencyWrite struct {
	*fakeEchoConn
	delay time.Duration
	first bool
}

func (c *slowLatencyWrite) WriteMessage(typ int, msg []byte) error {
	if err := c.fakeEchoConn.WriteMessage(typ, msg); err != nil {
		return err
	}
	if !c.first {
		c.first = true
		time.Sleep(c.delay)
	}
	return nil
}

func TestLatencyMissedScheduleCannotPassWithOneEcho(t *testing.T) {
	shortDrain(t, 50*time.Millisecond, 50*time.Millisecond)
	c := &slowLatencyWrite{fakeEchoConn: newFakeEchoConn(0, 0), delay: 260 * time.Millisecond}
	res := runFakeLatency(t, []loadConn{c}, Params{Size: 64, Rate: 10, Duration: 200 * time.Millisecond})
	a := res.Latency
	if res.Status == result.OK || a.Planned != 2 || a.Started != 1 || a.Written != 1 || a.Received != 1 || a.Missed != 1 {
		t.Fatalf("missed schedule accepted: status=%s accounting=%+v", res.Status, a)
	}
}

func TestLatencyRejectsBudgetBeforeDial(t *testing.T) {
	var dials atomic.Int64
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { dials.Add(1); w.WriteHeader(500) }))
	defer peer.Close()
	for _, p := range []Params{
		{Conns: 1, Rate: 1000000, Duration: time.Hour},
		{Conns: 1, Rate: 2000000000, Duration: time.Second},
		{Conns: 1, Warmup: time.Duration(1<<63 - 1), Duration: time.Second},
	} {
		res, err := (latencyDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), nil, p)
		if err != nil || res.Status != result.Fail || dials.Load() != 0 {
			t.Fatalf("preflight result=%+v err=%v dials=%d", res, err, dials.Load())
		}
	}
}

func TestLatencyWireRejectsCorruptAndDuplicateEchoes(t *testing.T) {
	shortDrain(t, 20*time.Millisecond, 20*time.Millisecond)
	for _, client := range []string{"gorilla", "maws"} {
		for _, mode := range []string{"payload", "timestamp", "grid", "short", "type", "duplicate"} {
			t.Run(client+"/"+mode, func(t *testing.T) {
				previous := LoadClient()
				UseLoadClient(client)
				defer UseLoadClient(previous)
				peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var up maws.Upgrader
					c, err := up.Upgrade(w, r)
					if err != nil {
						return
					}
					defer c.CloseNow()
					for {
						typ, msg, err := c.ReadMessage()
						if err != nil {
							return
						}
						switch mode {
						case "payload":
							msg[len(msg)-1] ^= 1
						case "timestamp":
							binary.BigEndian.PutUint64(msg[:8], 1)
						case "grid":
							binary.BigEndian.PutUint64(msg[8:16], 1)
						case "short":
							msg = msg[:4]
						case "type":
							typ = maws.MessageType(textMessage)
							msg = []byte("different type")
						}
						if err := c.WriteMessage(typ, msg); err != nil {
							return
						}
						if mode == "duplicate" {
							if err := c.WriteMessage(typ, msg); err != nil {
								return
							}
						}
					}
				}))
				defer peer.Close()
				res, err := (latencyDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), testCtrlClient(t), Params{Conns: 1, Size: 64, Rate: 50, Duration: 40 * time.Millisecond})
				if err != nil || res.Status != result.Fail || res.Latency == nil {
					t.Fatalf("result=%+v err=%v", res, err)
				}
				if mode == "duplicate" {
					if res.Latency.DuplicateEchoes == 0 || res.Latency.Received > res.Latency.Written {
						t.Fatalf("duplicates counted: %+v", res.Latency)
					}
				} else if res.Latency.InvalidEchoes == 0 || res.Ops != 0 {
					t.Fatalf("corruption accepted: %+v", res)
				}
			})
		}
	}
}

func TestLatencySlowDialGetsFullWarmup(t *testing.T) {
	shortDrain(t, 20*time.Millisecond, 20*time.Millisecond)
	var upgradedAt atomic.Int64
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		var up maws.Upgrader
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		upgradedAt.Store(time.Now().UnixNano())
		for {
			typ, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if c.WriteMessage(typ, msg) != nil {
				return
			}
		}
	}))
	defer peer.Close()
	var measuredAt time.Time
	res, err := (latencyDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), testCtrlClient(t), Params{
		Conns: 1, Size: 64, Rate: 100, Warmup: 80 * time.Millisecond, Duration: 50 * time.Millisecond,
		ObservePhase: func(p Phase) error {
			if p == PhaseMeasureStart {
				measuredAt = time.Now()
			}
			return nil
		},
	})
	if err != nil || res.Status != result.OK || res.Latency.Planned != 5 || measuredAt.UnixNano()-upgradedAt.Load() < int64(80*time.Millisecond) {
		t.Fatalf("setup consumed warmup: %+v %v", res, err)
	}
}

func TestLatencyBlockedSocketStopsAtSendGrace(t *testing.T) {
	shortDrain(t, 20*time.Millisecond, 2*time.Second)
	client, peer := net.Pipe()
	defer peer.Close()
	c := &blockedLatencyConn{Conn: client}
	started := time.Now()
	res := runFakeLatency(t, []loadConn{c}, Params{Size: 64, Rate: 50, Duration: 40 * time.Millisecond})
	if time.Since(started) > time.Second || res.Status != result.Fail || res.Latency.WriteFailures == 0 {
		t.Fatalf("blocked writer survived grace: %+v", res)
	}
}

type blockedLatencyConn struct{ net.Conn }

func (c *blockedLatencyConn) ReadMessage() (int, []byte, error) {
	var b [1]byte
	_, err := c.Read(b[:])
	return 0, nil, err
}
func (c *blockedLatencyConn) WriteMessage(_ int, b []byte) error { _, err := c.Write(b); return err }
func (*blockedLatencyConn) SetReadLimit(int64)                   {}

func TestLatencyPreparedWorkersDoNotConsumeWindow(t *testing.T) {
	shortDrain(t, 20*time.Millisecond, 20*time.Millisecond)
	p := Params{Size: 64, Rate: 100, Warmup: 40 * time.Millisecond, Duration: 50 * time.Millisecond}
	c := newFakeEchoConn(0, 0)
	workers, interval, journal, err := prepareLatency([]loadConn{c}, p)
	if err != nil {
		t.Fatal(err)
	}
	// Delay after payload/journal preparation longer than the entire traffic window
	time.Sleep(120 * time.Millisecond)
	readyAt := time.Now()
	res, err := driveLatency(workers, interval, journal, "", testCtrlClient(t), p)
	if err != nil || res.Status != result.OK || res.Latency.StartedAtNs < readyAt.UnixNano() || res.Latency.Planned != 5 || res.Latency.Received != 5 || c.n != 9 {
		t.Fatalf("setup consumed window: result=%+v accounting=%+v err=%v writes=%d", res, res.Latency, err, c.n)
	}
}

func TestLatencyGraceSkipsDelayedWarmup(t *testing.T) {
	shortDrain(t, 100*time.Millisecond, 20*time.Millisecond)
	c := &slowLatencyWrite{fakeEchoConn: newFakeEchoConn(0, 0), delay: 260 * time.Millisecond}
	res := runFakeLatency(t, []loadConn{c}, Params{Size: 64, Rate: 20, Warmup: 200 * time.Millisecond, Duration: 50 * time.Millisecond})
	if c.n != 2 || res.Latency.Planned != 1 || res.Latency.Received != 1 || res.Status == result.OK {
		t.Fatalf("warmup sent during grace: writes=%d result=%+v accounting=%+v", c.n, res, res.Latency)
	}
}
