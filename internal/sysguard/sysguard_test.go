package sysguard

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// fakeClock provides an injected Now/Sleep pair where sleeping advances time
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time        { return c.t }
func (c *fakeClock) sleep(d time.Duration) { c.t = c.t.Add(d) }

// seqReader returns a count reader that yields counts in order, repeating the final value
func seqReader(counts ...int) func() (int, error) {
	i := 0
	return func() (int, error) {
		n := counts[i]
		if i < len(counts)-1 {
			i++
		}
		return n, nil
	}
}

func TestBarrierImmediateWhenBelowThreshold(t *testing.T) {
	clk := &fakeClock{}
	slept := false
	b := Barrier{
		Read:      seqReader(100),
		Threshold: 13107,
		Cap:       15 * time.Second,
		Poll:      time.Second,
		Sleep:     func(d time.Duration) { slept = true; clk.sleep(d) },
		Now:       clk.now,
	}
	last, waited, drained := b.Wait()
	if !drained || last != 100 || waited != 0 {
		t.Fatalf("Wait() = (%d, %s, %v), want (100, 0s, true)", last, waited, drained)
	}
	if slept {
		t.Error("slept although the first read was already below threshold")
	}
}

func TestBarrierWaitsForDecay(t *testing.T) {
	clk := &fakeClock{}
	b := Barrier{
		// A churn rep's CLOSE entries expiring on the 10s timer
		Read:      seqReader(250000, 180000, 90000, 5000),
		Threshold: 13107, // 5% of 262144
		Cap:       15 * time.Second,
		Poll:      time.Second,
		Sleep:     clk.sleep,
		Now:       clk.now,
	}
	last, waited, drained := b.Wait()
	if !drained {
		t.Fatal("Wait() reported not drained for a decaying count")
	}
	if last != 5000 {
		t.Errorf("last = %d, want 5000 (the first count below threshold)", last)
	}
	if waited != 3*time.Second {
		t.Errorf("waited = %s, want 3s (three 1s polls)", waited)
	}
}

func TestBarrierCapBoundsWait(t *testing.T) {
	// unrelated conntrack traffic keeps the count pinned; the barrier must give up at the cap, not deadlock
	clk := &fakeClock{}
	b := Barrier{
		Read:      seqReader(200000),
		Threshold: 13107,
		Cap:       15 * time.Second,
		Poll:      time.Second,
		Sleep:     clk.sleep,
		Now:       clk.now,
	}
	last, waited, drained := b.Wait()
	if drained {
		t.Fatal("Wait() reported drained for a pinned count")
	}
	if waited != 15*time.Second {
		t.Errorf("waited = %s, want exactly the 15s cap", waited)
	}
	if last != 200000 {
		t.Errorf("last = %d, want 200000", last)
	}
}

func TestBarrierPollClampedToCap(t *testing.T) {
	// The final poll must shrink so the total wait never overshoots the cap
	clk := &fakeClock{}
	b := Barrier{
		Read:      seqReader(200000),
		Threshold: 13107,
		Cap:       2500 * time.Millisecond,
		Poll:      time.Second,
		Sleep:     clk.sleep,
		Now:       clk.now,
	}
	_, waited, drained := b.Wait()
	if drained || waited != 2500*time.Millisecond {
		t.Errorf("Wait() = (_, %s, %v), want (2.5s, false)", waited, drained)
	}
}

func TestBarrierReadErrorMeansNothingToDrain(t *testing.T) {
	clk := &fakeClock{}
	b := Barrier{
		Read:      func() (int, error) { return 0, errors.New("module unloaded") },
		Threshold: 13107,
		Cap:       15 * time.Second,
		Poll:      time.Second,
		Sleep:     clk.sleep,
		Now:       clk.now,
	}
	_, waited, drained := b.Wait()
	if !drained || waited != 0 {
		t.Errorf("Wait() = (_, %s, %v), want an immediate (0s, true) on read error", waited, drained)
	}
}

func TestDrainConntrackNoopWhenAbsent(t *testing.T) {
	// NOTRACK machine / module unloaded: no reads, no waits, no output
	var out strings.Builder
	reads := 0
	read := func() (int, error) { reads++; return 0, nil }
	drainConntrack(&out, Conntrack{Active: false}, read, nil, nil)
	if reads != 0 {
		t.Errorf("read called %d times for inactive conntrack, want 0", reads)
	}
	if out.Len() != 0 {
		t.Errorf("unexpected output for inactive conntrack: %q", out.String())
	}
}

func TestDrainConntrackLogsWait(t *testing.T) {
	clk := &fakeClock{}
	var out strings.Builder
	ct := Conntrack{Active: true, Max: 262144, TimeoutClose: 10 * time.Second}
	// Decays across polls (200ms each): logging must report the drained wait
	counts := make([]int, 0, 32)
	for i := 0; i < 10; i++ {
		counts = append(counts, 250000-i*30000)
	}
	drainConntrack(&out, ct, seqReader(counts...), clk.sleep, clk.now)
	got := out.String()
	if !strings.Contains(got, "conntrack drain: waited") {
		t.Errorf("log = %q, want a 'conntrack drain: waited' line", got)
	}
	if !strings.Contains(got, "threshold 13107") {
		t.Errorf("log = %q, want the 5%%-of-max threshold 13107", got)
	}
}

func TestDrainConntrackQuietWhenAlreadyDrained(t *testing.T) {
	clk := &fakeClock{}
	var out strings.Builder
	ct := Conntrack{Active: true, Max: 262144, TimeoutClose: 10 * time.Second}
	drainConntrack(&out, ct, seqReader(48), clk.sleep, clk.now)
	if out.Len() != 0 {
		t.Errorf("unexpected log for an already-drained table: %q", out.String())
	}
}

func TestDrainConntrackLogsGiveUpAtCap(t *testing.T) {
	clk := &fakeClock{}
	var out strings.Builder
	ct := Conntrack{Active: true, Max: 262144, TimeoutClose: 10 * time.Second}
	drainConntrack(&out, ct, seqReader(200000), clk.sleep, clk.now)
	got := out.String()
	if !strings.Contains(got, "gave up after 15s") {
		t.Errorf("log = %q, want a 'gave up after 15s' line (timeout_close 10s + 5s margin)", got)
	}
	if !strings.Contains(got, "proceeding") {
		t.Errorf("log = %q, want 'proceeding' so the run is known to continue", got)
	}
}

func TestEstChurnFlowsPerRep(t *testing.T) {
	// Full-preset churn rep: 1s warmup + 3s window at ~165k handshakes/s
	if got := EstChurnFlowsPerRep(4 * time.Second); got != 660000 {
		t.Errorf("EstChurnFlowsPerRep(4s) = %d, want 660000", got)
	}
}

func TestPressureWarning(t *testing.T) {
	active := Conntrack{Active: true, Max: 262144, TimeoutClose: 10 * time.Second}
	cases := []struct {
		name     string
		ct       Conntrack
		expected int
		want     []string // all must appear; empty slice = warning must be empty
	}{
		{"inactive conntrack", Conntrack{}, 660000, nil},
		{"headroom", Conntrack{Active: true, Max: 2000000}, 660000, nil},
		{"no churn planned", active, 0, nil},
		{"under pressure", active, 660000,
			[]string{"nf_conntrack_max=262144", "660000", "NOTRACK", "1320000", "10s",
				// NOTRACK-remediated machines trip this max-only check forever; the warning must say how to confirm it's stale
				"if loopback is already NOTRACKed", "nf_conntrack_count stays low"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pressureWarning(tc.ct, tc.expected)
			if len(tc.want) == 0 {
				if got != "" {
					t.Fatalf("pressureWarning = %q, want empty", got)
				}
				return
			}
			if got == "" {
				t.Fatal("pressureWarning = empty, want a warning")
			}
			for _, frag := range tc.want {
				if !strings.Contains(got, frag) {
					t.Errorf("warning %q missing %q", got, frag)
				}
			}
		})
	}
}
