package workload

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	gorillaws "github.com/gorilla/websocket"
)

func TestEchoDiagnosticOptions(t *testing.T) {
	for _, name := range []string{"MAWS_DIAG_ECHO_NO_WIRE_COUNT", "MAWS_DIAG_ECHO_LOCAL_COUNT", "MAWS_DIAG_ECHO_SEQUENTIAL", "MAWS_DIAG_ECHO_REUSE_READ"} {
		t.Setenv(name, "")
	}
	base := Params{Size: 1024}
	if d, err := echoDiagnosticOptions(base); err != nil || d != (echoDiagnostic{}) {
		t.Fatalf("default = %+v, %v", d, err)
	}
	for _, name := range []string{"MAWS_DIAG_ECHO_NO_WIRE_COUNT", "MAWS_DIAG_ECHO_LOCAL_COUNT", "MAWS_DIAG_ECHO_SEQUENTIAL", "MAWS_DIAG_ECHO_REUSE_READ"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "1")
			if _, err := echoDiagnosticOptions(base); err != nil {
				t.Fatal(err)
			}
			if _, err := echoDiagnosticOptions(Params{Size: 1024, Compress: true}); err == nil {
				t.Fatal("accepted compressed diagnostic")
			}
			t.Setenv(name, "yes")
			if _, err := echoDiagnosticOptions(base); err == nil {
				t.Fatal("accepted invalid flag")
			}
		})
	}
	t.Setenv("MAWS_DIAG_ECHO_SEQUENTIAL", "1")
	for _, size := range []int{0, 1025, 64 << 10} {
		if _, err := echoDiagnosticOptions(Params{Size: size}); err == nil {
			t.Fatalf("accepted sequential size %d", size)
		}
	}
}

func TestEchoDiagnosticDrainAccounting(t *testing.T) {
	for _, d := range []echoDiagnostic{{localCount: true}, {sequential: true}, {localCount: true, sequential: true}} {
		t.Run(diagnosticName(d), func(t *testing.T) {
			c := newGatedEchoConn(8)
			var phases []Phase
			ops, total, err := echoDiagnosticLoop([]loadConn{c}, []byte("ping"), 100*time.Millisecond, func(p Phase) {
				phases = append(phases, p)
				if p == PhaseMeasureEnd {
					c.grants <- struct{}{}
				}
			}, d)
			if err != nil || ops != 8 || total != 9 || c.completed.Load() != 9 {
				t.Fatalf("ops=%d total=%d completed=%d err=%v", ops, total, c.completed.Load(), err)
			}
			if len(phases) != 2 || phases[0] != PhaseMeasureEnd || phases[1] != PhaseDrain {
				t.Fatalf("phases=%v", phases)
			}
		})
	}
}

func TestEchoDiagnosticLocalCountsJoinWorkers(t *testing.T) {
	for _, sequential := range []bool{false, true} {
		d := echoDiagnostic{localCount: true, sequential: sequential}
		t.Run(diagnosticName(d), func(t *testing.T) {
			var conns []loadConn
			var fakes []*fastEchoConn
			for range 4 {
				c := newFastEchoConn()
				conns = append(conns, c)
				fakes = append(fakes, c)
			}
			ops, total, err := echoDiagnosticLoop(conns, []byte("ping"), 25*time.Millisecond, nil, d)
			var completed int64
			for _, c := range fakes {
				completed += c.completed.Load()
			}
			if err != nil || ops <= 0 || total != completed || total < ops || total-ops > int64(len(conns)) {
				t.Fatalf("ops=%d total=%d completed=%d err=%v", ops, total, completed, err)
			}
		})
	}
}

type blockedDiagnosticConn struct {
	closed chan struct{}
	once   sync.Once
}

func (c *blockedDiagnosticConn) WriteMessage(int, []byte) error { return nil }
func (c *blockedDiagnosticConn) ReadMessage() (int, []byte, error) {
	<-c.closed
	return 0, nil, errors.New("closed")
}
func (c *blockedDiagnosticConn) SetReadLimit(int64) {}
func (c *blockedDiagnosticConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func TestEchoDiagnosticFailureCancelsPeers(t *testing.T) {
	for _, d := range []echoDiagnostic{{localCount: true}, {sequential: true}, {localCount: true, sequential: true}} {
		t.Run(diagnosticName(d), func(t *testing.T) {
			blocked := &blockedDiagnosticConn{closed: make(chan struct{})}
			conns := []loadConn{blocked, newFailWriteConn()}
			done := make(chan struct{})
			var ops, total int64
			var err error
			go func() {
				ops, total, err = echoDiagnosticLoop(conns, []byte("ping"), time.Minute, nil, d)
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(time.Second):
				_ = blocked.Close()
				t.Fatal("failed worker left another worker blocked")
			}
			if err == nil || ops != 0 || total != 0 {
				t.Fatalf("ops=%d total=%d err=%v", ops, total, err)
			}
		})
	}
}

type wrongLengthDiagnosticConn struct{}

func (wrongLengthDiagnosticConn) WriteMessage(int, []byte) error { return nil }
func (wrongLengthDiagnosticConn) ReadMessage() (int, []byte, error) {
	return binaryMessage, []byte("x"), nil
}
func (wrongLengthDiagnosticConn) SetReadLimit(int64) {}
func (wrongLengthDiagnosticConn) Close() error       { return nil }

func TestEchoDiagnosticRejectsWrongLength(t *testing.T) {
	for _, d := range []echoDiagnostic{{localCount: true}, {sequential: true}} {
		ops, total, err := echoDiagnosticLoop([]loadConn{wrongLengthDiagnosticConn{}}, []byte("ping"), time.Second, nil, d)
		if err == nil || ops != 0 || total != 0 {
			t.Fatalf("ops=%d total=%d err=%v", ops, total, err)
		}
	}
}

func TestEchoDiagnosticUncountedDial(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := gorillaws.Upgrader{}
		c, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			op, p, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err := c.WriteMessage(op, p); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http")
	for _, counted := range []bool{true, false} {
		var counter inboundCounter
		dialer := dialEchoUncounted
		if counted {
			dialer = dialCounting
		}
		c, resp, err := dialer(url, false, &counter)
		closeResp(resp)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if err := c.WriteMessage(binaryMessage, []byte("ping")); err != nil {
			t.Fatal(err)
		}
		_, msg, err := c.ReadMessage()
		_ = c.Close()
		if err != nil || string(msg) != "ping" {
			t.Fatalf("msg=%q err=%v", msg, err)
		}
		if (counter.Load() > 0) != counted {
			t.Fatalf("counted=%v bytes=%d", counted, counter.Load())
		}
	}
}

func diagnosticName(d echoDiagnostic) string {
	if d.localCount && d.sequential {
		return "local-sequential"
	}
	if d.localCount {
		return "local-duplex"
	}
	return "shared-sequential"
}
