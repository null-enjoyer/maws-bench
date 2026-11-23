package workload

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

// broadcastProbeHello is the text message a probe sends before the publisher
// connects. Its echo confirms the server dropped the probe from the membership.
var broadcastProbeHello = []byte("probe hello")

// dialBroadcastProbes connects n probes and waits for each hello echo
func dialBroadcastProbes(wsURL string, compress bool, srcIP string, n int) ([]loadConn, error) {
	probes := make([]loadConn, 0, n)
	for range n {
		c, resp, err := dial(wsURL, compress, srcIP)
		closeResp(resp)
		if err != nil {
			closeAll(probes)
			return nil, fmt.Errorf("probe dial: %w", err)
		}
		probes = append(probes, c)
		if err := c.WriteMessage(textMessage, broadcastProbeHello); err != nil {
			closeAll(probes)
			return nil, fmt.Errorf("probe hello: %w", err)
		}
		typ, msg, err := c.ReadMessage()
		if err == nil && (typ != textMessage || !bytes.Equal(msg, broadcastProbeHello)) {
			err = errors.New("server did not echo the probe hello")
		}
		if err != nil {
			closeAll(probes)
			return nil, fmt.Errorf("probe hello: %w", err)
		}
	}
	return probes, nil
}

// broadcastProbeSet times scheduled echoes on non-subscriber connections
type broadcastProbeSet struct {
	conns                        []loadConn
	interval                     time.Duration
	journals                     [][]int64 // one writer each, read after done
	sent, echoed, skipped, stray atomic.Int64
	failures                     failureStage
	stopping                     atomic.Bool
	done                         sync.WaitGroup
}

func newBroadcastProbeSet(conns []loadConn, window time.Duration) *broadcastProbeSet {
	s := &broadcastProbeSet{conns: conns, interval: result.BroadcastProbeInterval, journals: make([][]int64, len(conns))}
	entries := int(window/s.interval) + 2
	for i := range s.journals {
		s.journals[i] = make([]int64, 0, entries)
	}
	return s
}

// start runs each probe on its own schedule, staggered across one interval, and
// scores ticks scheduled in [measureStart, measureEnd). A probe stops scheduling
// at measureEnd but still waits for its outstanding echo.
func (s *broadcastProbeSet) start(t0, measureStart, measureEnd time.Time) {
	for i, c := range s.conns {
		s.done.Add(1)
		offset := s.interval * time.Duration(i) / time.Duration(len(s.conns))
		go s.run(i, c, t0.Add(offset), measureStart, measureEnd)
	}
}

func (s *broadcastProbeSet) run(i int, c loadConn, base, measureStart, measureEnd time.Time) {
	defer s.done.Done()
	msg := make([]byte, result.BroadcastProbeBytes)
	inWindow := func(t time.Time) bool { return !t.Before(measureStart) && t.Before(measureEnd) }
	for k := int64(0); ; k++ {
		target := base.Add(time.Duration(k) * s.interval)
		if !target.Before(measureEnd) {
			return
		}
		if d := time.Until(target); d > 0 {
			time.Sleep(d)
		}
		if s.stopping.Load() {
			return
		}
		fillProbe(msg, i, k)
		sentAt := time.Now()
		if err := c.WriteMessage(textMessage, msg); err != nil {
			if !s.stopping.Load() {
				s.failures.record(err)
			}
			return
		}
		scored := inWindow(target)
		if scored {
			s.sent.Add(1)
		}
		for {
			typ, echo, err := c.ReadMessage()
			if err != nil {
				if !s.stopping.Load() {
					s.failures.record(err)
				}
				return
			}
			if typ == textMessage && bytes.Equal(echo, msg) {
				break
			}
			s.stray.Add(1)
		}
		now := time.Now()
		if scored {
			s.echoed.Add(1)
			if len(s.journals[i]) < cap(s.journals[i]) {
				s.journals[i] = append(s.journals[i], int64(now.Sub(sentAt)))
			}
		}
		// Ticks that passed while the echo was outstanding are skipped, not sent
		// late. Each is still scored, from its scheduled time to this echo, which a
		// message sent on that tick could not have beaten, so a stall weighs by
		// its length rather than as one sample.
		for next := k + 1; base.Add(time.Duration(next) * s.interval).Before(now); next++ {
			if tick := base.Add(time.Duration(next) * s.interval); inWindow(tick) {
				s.skipped.Add(1)
				if len(s.journals[i]) < cap(s.journals[i]) {
					s.journals[i] = append(s.journals[i], int64(now.Sub(tick)))
				}
			}
			k = next
		}
	}
}

// fillProbe writes a unique ASCII message for probe i, tick k
func fillProbe(msg []byte, i int, k int64) {
	n := len(strconv.AppendInt(append(strconv.AppendInt(msg[:0], int64(i), 10), ' '), k, 10))
	for j := n; j < len(msg); j++ {
		msg[j] = '.'
	}
}

// wait joins the probes, closing them if they are still running after timeout
func (s *broadcastProbeSet) wait(timeout time.Duration) {
	finished := make(chan struct{})
	go func() {
		s.done.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(timeout):
	}
	s.close()
	<-finished
}

func (s *broadcastProbeSet) close() {
	if s.stopping.CompareAndSwap(false, true) {
		closeAll(s.conns)
	}
}

func (s *broadcastProbeSet) results() *result.BroadcastProbeResults {
	h := metric.NewHist(1, 60e9, 3)
	var samples int64
	for _, journal := range s.journals {
		samples += int64(len(journal))
		for _, latency := range journal {
			h.Record(max(latency, 1))
		}
	}
	return &result.BroadcastProbeResults{
		Conns: len(s.conns), IntervalNs: s.interval.Nanoseconds(), Size: result.BroadcastProbeBytes,
		Sent: s.sent.Load(), Echoed: s.echoed.Load(), Skipped: s.skipped.Load(), Samples: samples, Stray: s.stray.Load(),
		Errors: s.failures.count.Load(),
		P50:    h.Percentile(50), P99: h.Percentile(99), P999: h.Percentile(99.9), Max: h.Max(), Mean: int64(h.Mean()),
	}
}
