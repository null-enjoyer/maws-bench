package workload

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestSmallBufferedDrainAccounting(t *testing.T) {
	c := newGatedEchoConn(8)
	var phases []Phase
	ops, total, err := echoLoop([]loadConn{c}, []byte("ping"), 100*time.Millisecond, func(p Phase) {
		phases = append(phases, p)
		if p == PhaseMeasureEnd {
			c.grants <- struct{}{}
		}
	}, smallBufferedEchoConn)
	if err != nil || ops != 8 || total != 9 || c.completed.Load() != 9 {
		t.Fatalf("ops=%d total=%d completed=%d err=%v", ops, total, c.completed.Load(), err)
	}
	if len(phases) != 2 || phases[0] != PhaseMeasureEnd || phases[1] != PhaseDrain {
		t.Fatalf("phases=%v", phases)
	}
}

type blockedSmallBufferedConn struct {
	closed chan struct{}
	once   sync.Once
}

func (c *blockedSmallBufferedConn) WriteMessage(int, []byte) error { return nil }
func (c *blockedSmallBufferedConn) ReadMessage() (int, []byte, error) {
	<-c.closed
	return 0, nil, errors.New("closed")
}
func (c *blockedSmallBufferedConn) SetReadLimit(int64) {}
func (c *blockedSmallBufferedConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func TestEchoSmallBufferedFailureCancelsPeers(t *testing.T) {
	blocked := &blockedSmallBufferedConn{closed: make(chan struct{})}
	conns := []loadConn{blocked, newFailWriteConn()}
	done := make(chan struct{})
	var ops, total int64
	var err error
	go func() {
		ops, total, err = echoLoop(conns, []byte("ping"), time.Minute, nil, smallBufferedEchoConn)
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
}

type wrongLengthSmallBufferedConn struct{}

func (wrongLengthSmallBufferedConn) WriteMessage(int, []byte) error { return nil }
func (wrongLengthSmallBufferedConn) ReadMessage() (int, []byte, error) {
	return binaryMessage, []byte("x"), nil
}
func (wrongLengthSmallBufferedConn) SetReadLimit(int64) {}
func (wrongLengthSmallBufferedConn) Close() error       { return nil }

func TestEchoSmallBufferedRejectsWrongLength(t *testing.T) {
	ops, total, err := echoLoop([]loadConn{wrongLengthSmallBufferedConn{}}, []byte("ping"), time.Second, nil, smallBufferedEchoConn)
	if err == nil || ops != 0 || total != 0 {
		t.Fatalf("ops=%d total=%d err=%v", ops, total, err)
	}
}
