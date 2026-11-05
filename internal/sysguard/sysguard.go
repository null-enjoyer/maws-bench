// Package sysguard protects benchmark measurements from netfilter conntrack table exhaustion
package sysguard

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// Netfilter conntrack sysctl paths; unreadable when nf_conntrack is not loaded
const (
	countPath        = "/proc/sys/net/netfilter/nf_conntrack_count"
	maxPath          = "/proc/sys/net/netfilter/nf_conntrack_max"
	timeoutClosePath = "/proc/sys/net/netfilter/nf_conntrack_tcp_timeout_close"
)

const (
	// defaultTimeoutClose stands in when the tcp_timeout_close sysctl is unreadable (10s kernel default)
	defaultTimeoutClose = 10 * time.Second
	// drainCapMargin pads the drain cap past tcp_timeout_close so a rep's CLOSE entries expire, bounding the wait
	drainCapMargin = 5 * time.Second
	// drainPoll is the interval between conntrack count reads while draining
	drainPoll = 200 * time.Millisecond
	// peakHandshakesPerSec is a conservative peak loopback churn rate for the per-rep flow estimate
	peakHandshakesPerSec = 165000
)

// Conntrack is the live netfilter conntrack config; with a loopback NOTRACK rule it may be Active but Count stays near zero
type Conntrack struct {
	Count        int           // live entry count at detection time
	Max          int           // nf_conntrack_max
	TimeoutClose time.Duration // nf_conntrack_tcp_timeout_close
	Active       bool          // conntrack sysctls present and readable
}

// DetectConntrack probes the conntrack sysctls, returning Active=false when the module is absent
func DetectConntrack() Conntrack {
	count, err := readProcInt(countPath)
	if err != nil {
		return Conntrack{}
	}
	maxEntries, err := readProcInt(maxPath)
	if err != nil || maxEntries <= 0 {
		return Conntrack{}
	}
	ct := Conntrack{Active: true, Count: count, Max: maxEntries, TimeoutClose: defaultTimeoutClose}
	if s, err := readProcInt(timeoutClosePath); err == nil && s > 0 {
		ct.TimeoutClose = time.Duration(s) * time.Second
	}
	return ct
}

// Barrier polls a count until it falls below Threshold, giving up after Cap so unrelated traffic can't deadlock a run
type Barrier struct {
	Read      func() (int, error) // current entry count
	Threshold int                 // proceed once count < Threshold
	Cap       time.Duration       // hard upper bound on the wait
	Poll      time.Duration       // interval between reads (0 = drainPoll)
	Sleep     func(time.Duration) // nil = time.Sleep; injected by tests
	Now       func() time.Time    // nil = time.Now; injected by tests
}

// Wait blocks until the count drops below Threshold or Cap elapses, returning the last count, wait time, and whether it drained
func (b Barrier) Wait() (last int, waited time.Duration, drained bool) {
	sleep, now := b.Sleep, b.Now
	if sleep == nil {
		sleep = time.Sleep
	}
	if now == nil {
		now = time.Now
	}
	poll := b.Poll
	if poll <= 0 {
		poll = drainPoll
	}
	start := now()
	for {
		n, err := b.Read()
		if err != nil {
			// Conntrack vanished mid-run (module unloaded): nothing to drain
			return 0, now().Sub(start), true
		}
		if n < b.Threshold {
			return n, now().Sub(start), true
		}
		elapsed := now().Sub(start)
		if elapsed >= b.Cap {
			return n, elapsed, false
		}
		d := poll
		if rem := b.Cap - elapsed; d > rem {
			d = rem
		}
		sleep(d)
	}
}

// DrainConntrack blocks until the conntrack table has room for a churn rep (count < 5% of max); no-op when absent
func DrainConntrack(w io.Writer) {
	drainConntrack(w, DetectConntrack(), func() (int, error) { return readProcInt(countPath) }, nil, nil)
}

// drainConntrack is DrainConntrack with the environment injected for tests
func drainConntrack(w io.Writer, ct Conntrack, read func() (int, error), sleep func(time.Duration), now func() time.Time) {
	if !ct.Active {
		return
	}
	b := Barrier{
		Read:      read,
		Threshold: maxInt(ct.Max/20, 1),
		Cap:       ct.TimeoutClose + drainCapMargin,
		Sleep:     sleep,
		Now:       now,
	}
	last, waited, drained := b.Wait()
	switch {
	case waited < drainPoll:
		// Table already below threshold: stay quiet on healthy reps
	case drained:
		_, _ = fmt.Fprintf(w, "conntrack drain: waited %s (count %d < threshold %d, max %d)\n",
			waited.Round(100*time.Millisecond), last, b.Threshold, ct.Max)
	default:
		_, _ = fmt.Fprintf(w, "conntrack drain: gave up after %s with count %d >= threshold %d (unrelated conntrack load?); proceeding\n",
			waited.Round(100*time.Millisecond), last, b.Threshold)
	}
}

// EstChurnFlowsPerRep estimates the loopback flows one churn rep inserts over its active window at peak rate
func EstChurnFlowsPerRep(active time.Duration) int {
	return int(peakHandshakesPerSec * active.Seconds())
}

// ConntrackPressureWarning returns a preflight warning when nf_conntrack_max can't absorb 2x a churn rep's flows
func ConntrackPressureWarning(expectedFlowsPerRep int) string {
	return pressureWarning(DetectConntrack(), expectedFlowsPerRep)
}

// pressureWarning is ConntrackPressureWarning with the detection injected
func pressureWarning(ct Conntrack, expectedFlowsPerRep int) string {
	if !ct.Active || expectedFlowsPerRep <= 0 || ct.Max >= 2*expectedFlowsPerRep {
		return ""
	}
	return fmt.Sprintf("WARNING: nf_conntrack_max=%d is below 2x the ~%d loopback flows a churn rep creates; "+
		"the table will fill and the kernel will drop SYNs (1/2/4/8s retransmit ladders in churn results). "+
		"Fix: NOTRACK loopback traffic (nft raw-table notrack rule on lo), raise nf_conntrack_max to >= %d, "+
		"or lower nf_conntrack_tcp_timeout_close (currently %s). "+
		"This check keys on nf_conntrack_max alone: if loopback is already NOTRACKed the table never fills "+
		"despite the low max - confirm nf_conntrack_count stays low during the first churn cell.",
		ct.Max, expectedFlowsPerRep, 2*expectedFlowsPerRep, ct.TimeoutClose)
}

// readProcInt parses a single integer from a /proc sysctl file
func readProcInt(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(data)))
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
