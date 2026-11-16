package workload

import (
	"fmt"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type echoDiagnostic struct {
	noWireCount bool
	localCount  bool
	sequential  bool
	reuseRead   bool
}

func echoDiagnosticOptions(p Params) (echoDiagnostic, error) {
	var d echoDiagnostic
	for _, option := range []struct {
		name string
		set  *bool
	}{
		{"MAWS_DIAG_ECHO_NO_WIRE_COUNT", &d.noWireCount},
		{"MAWS_DIAG_ECHO_LOCAL_COUNT", &d.localCount},
		{"MAWS_DIAG_ECHO_SEQUENTIAL", &d.sequential},
		{"MAWS_DIAG_ECHO_REUSE_READ", &d.reuseRead},
	} {
		switch value := os.Getenv(option.name); value {
		case "", "0":
		case "1":
			*option.set = true
		default:
			return d, fmt.Errorf("%s must be 0 or 1", option.name)
		}
	}
	if p.Compress && (d.noWireCount || d.localCount || d.sequential || d.reuseRead) {
		return d, fmt.Errorf("echo diagnostics require raw messages")
	}
	if d.sequential && (p.Size < 1 || p.Size > 1024) {
		return d, fmt.Errorf("sequential echo diagnostic requires 1..1024-byte raw messages")
	}
	if d.reuseRead {
		if p.Size < 1 || p.Size > 1024 {
			return d, fmt.Errorf("reusable echo reader requires 1..1024-byte raw messages")
		}
		if LoadClient() != "gorilla" {
			return d, fmt.Errorf("reusable echo reader requires Gorilla client")
		}
	}
	return d, nil
}

func (d echoDiagnostic) loop(conns []loadConn, payload []byte, duration time.Duration, observe func(Phase)) (int64, int64, error) {
	if !d.localCount && !d.sequential {
		return echoLoop(conns, payload, duration, observe)
	}
	return echoDiagnosticLoop(conns, payload, duration, observe, d)
}

type echoCompletionCounts struct {
	inWindow int64
	total    int64
}

func echoDiagnosticLoop(conns []loadConn, payload []byte, duration time.Duration, observe func(Phase), diagnostic echoDiagnostic) (int64, int64, error) {
	deadline := time.Now().Add(duration)
	counts := make([]echoCompletionCounts, len(conns))
	var shared atomic.Int64
	var firstErr error
	var errOnce sync.Once
	fail := func(err error) {
		errOnce.Do(func() {
			firstErr = err
			closeAll(conns)
		})
	}
	var wg sync.WaitGroup
	for i, c := range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			counts[i] = echoDiagnosticConn(c, payload, deadline, diagnostic, &shared, fail)
		}()
	}
	drained := make(chan struct{})
	go func() {
		wg.Wait()
		close(drained)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-drained:
	}
	snapped := shared.Load()
	if observe != nil {
		observe(PhaseMeasureEnd)
		observe(PhaseDrain)
	}
	<-drained
	if !diagnostic.localCount {
		return snapped, shared.Load(), firstErr
	}
	var inWindow, total int64
	for _, c := range counts {
		inWindow += c.inWindow
		total += c.total
	}
	return inWindow, total, firstErr
}

func echoDiagnosticConn(c loadConn, payload []byte, deadline time.Time, diagnostic echoDiagnostic, shared *atomic.Int64, fail func(error)) echoCompletionCounts {
	var counts echoCompletionCounts
	var start chan struct{}
	var done chan echoRead
	if !diagnostic.sequential {
		start = make(chan struct{})
		done = make(chan echoRead)
		readerDone := make(chan struct{})
		go func() {
			defer close(readerDone)
			for range start {
				_, msg, err := c.ReadMessage()
				done <- echoRead{len(msg), err}
			}
		}()
		defer func() {
			close(start)
			<-readerDone
		}()
	}

	now := time.Now()
	for now.Before(deadline) {
		if start != nil {
			start <- struct{}{}
		}
		if err := c.WriteMessage(binaryMessage, payload); err != nil {
			_ = c.Close()
			if done != nil {
				<-done
			}
			fail(err)
			return counts
		}
		var res echoRead
		if done != nil {
			res = <-done
		} else {
			_, msg, err := c.ReadMessage()
			res = echoRead{len(msg), err}
		}
		if res.err != nil {
			fail(res.err)
			return counts
		}
		if res.n != len(payload) {
			fail(errLen(res.n, len(payload)))
			return counts
		}
		if diagnostic.localCount {
			counts.total++
			// Timestamp completed echoes rather than relying on timer scheduling
			now = time.Now()
			if now.Before(deadline) {
				counts.inWindow++
			}
		} else {
			shared.Add(1)
			now = time.Now()
		}
	}
	return counts
}

func dialEchoUncounted(wsURL string, compress bool, _ *inboundCounter, srcIP ...string) (loadConn, *http.Response, error) {
	return dial(wsURL, compress, srcIP...)
}
