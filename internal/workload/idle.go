package workload

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(idleDriver{}) }

// idleDriver measures per-connection memory cost from RSS/heap/goroutine deltas across TargetConns idle conns
type idleDriver struct{}

func (idleDriver) Kind() string         { return "idle" }
func (idleDriver) Archetype() Archetype { return ArchIdle }

// connsPerSrcIP is how many connections to dial per loopback source IP before rotating, staying within the ephemeral-port range
const connsPerSrcIP = 20000

// Run snapshots settled server memory before and after establishing the idle connections and derives per-conn costs
func (idleDriver) Run(wsURL string, ctrl *control.Client, p Params) (result.Result, error) {
	n := p.TargetConns
	if n <= 0 {
		n = p.Conns
	}
	if n <= 0 {
		return result.Result{Status: result.Fail, Reason: "idle: no target conn count"}, nil
	}

	// Request GC and an attempt to return unused memory before the baseline snapshot
	base, err := ctrl.Snapshot(true)
	if err != nil {
		return result.Result{Status: result.Fail, Reason: "ctrl base: " + err.Error()}, nil
	}

	srcIPs := loopbackSrcIPs(n)
	conns := make([]loadConn, 0, n)
	var mu sync.Mutex
	var dialFailures failureStage
	// Bound concurrent dials so the load host's accept backlog and fd churn stay manageable
	sem := make(chan struct{}, 256)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			src := srcIPs[(i/connsPerSrcIP)%len(srcIPs)]
			c, err := dialFrom(wsURL, src)
			if err != nil {
				dialFailures.record(err)
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	got := len(conns)
	accounting := result.IdleAccounting{
		Requested:       n,
		Established:     got,
		LiveUnavailable: true,
		DialFailures:    dialFailures.count.Load(),
		ErrorSamples:    dialFailures.appendSamples(nil, "dial"),
	}
	if got == 0 {
		return result.Result{
			Status: result.Fail,
			Idle:   &accounting,
			Reason: fmt.Sprintf("idle: established 0 of %d requested connections (%d dial failures)", n, accounting.DialFailures),
		}, nil
	}
	defer func() {
		p.observePhase(PhaseTeardown)
		for _, c := range conns {
			_ = c.Close()
		}
	}()

	// Wait for the server to accept all connections, then hold them open so memory stabilises before the post-snapshot
	reached := waitLive(ctrl, got, 15*time.Second)
	accounting.ReachedLive = reached
	hold := p.Duration
	if hold <= 0 {
		hold = 2 * time.Second
	}
	p.observePhase(PhaseMeasureStart)
	time.Sleep(hold)
	p.observePhase(PhaseMeasureEnd)

	full, err := ctrl.Snapshot(true)
	if err != nil {
		return result.Result{
			Status:    result.Fail,
			Ops:       int64(got),
			IdleConns: got,
			Reason: fmt.Sprintf("ctrl full: %v; established %d of %d requested idle connections (%d dial failures, reached live=%t)",
				err, got, n, accounting.DialFailures, reached),
			Idle: &accounting,
		}, nil
	}

	accounting.Live = full.Live
	accounting.LiveUnavailable = full.LiveUnavailable
	return idleResult(base, full, accounting, hold), nil
}

func idleResult(base, full control.Snap, accounting result.IdleAccounting, hold time.Duration) result.Result {
	got := accounting.Established
	stackPerConn := ratio(int64(full.Mem.StackInuse)-int64(base.Mem.StackInuse), got)
	res := result.Result{
		ServerRuntime:     &full.Runtime,
		KeepAliveObserved: keepAliveObserved(full, control.Snap{}),
		Status:            result.OK,
		Ops:               int64(got),
		IdleConns:         got,
		Idle:              &accounting,
		BytesPerConn:      ratio(int64(full.RSS)-int64(base.RSS), got),
		StackInusePerConn: &stackPerConn,
		HeapInusePerConn:  ratio(int64(full.Mem.HeapInuse)-int64(base.Mem.HeapInuse), got),
		GoroutinesPerConn: ratio(int64(full.Mem.Goroutines-base.Mem.Goroutines), got),
		Goroutines:        full.Mem.Goroutines,
		GCPauseP99:        full.Mem.GCPauseP99,
		RSSStart:          base.RSS,
		RSSEnd:            full.RSS,
		RSSSource:         full.RSSSource,
	}
	if got != accounting.Requested || accounting.DialFailures > 0 {
		res.MaxConnsReached = got
		res.Asymmetry = append(res.Asymmetry, fmt.Sprintf(
			"established %d of %d requested idle connections (%d dial failures)",
			got, accounting.Requested, accounting.DialFailures))
	}
	if !accounting.ReachedLive {
		res.Asymmetry = append(res.Asymmetry, fmt.Sprintf(
			"server never reported all %d established connections live within 15s", got))
	}
	if accounting.LiveUnavailable {
		res.Asymmetry = append(res.Asymmetry, "server live population was unavailable after the idle hold")
	} else if accounting.Live != got {
		res.Asymmetry = append(res.Asymmetry, fmt.Sprintf(
			"server reported %d of %d established idle connections live after the %s hold",
			accounting.Live, got, hold))
	}
	if len(res.Asymmetry) > 0 {
		res.Status = result.Fail
		res.Reason = "idle: " + strings.Join(res.Asymmetry, "; ") + "; memory figures are diagnostic"
	}
	return res
}

// ratio divides a resource delta by the connection count, guarding against n==0
func ratio(delta int64, n int) float64 {
	if n == 0 {
		return 0
	}
	return float64(delta) / float64(n)
}

// loopbackSrcIPs returns enough distinct 127.0.0.x source addresses to exceed one IP's ephemeral-port limit
func loopbackSrcIPs(n int) []string {
	count := n/connsPerSrcIP + 1
	if count < 1 {
		count = 1
	}
	ips := make([]string, 0, count)
	for i := 0; i < count; i++ {
		ips = append(ips, fmt.Sprintf("127.0.0.%d", 1+i))
	}
	return ips
}

// dialFrom opens an uncompressed connection bound to the given loopback source IP
func dialFrom(wsURL, srcIP string) (loadConn, error) {
	nd, err := baseDialer(srcIP)
	if err != nil {
		return nil, err
	}
	nd.KeepAlive = -1
	c, resp, err := dialWith(wsURL, false, nd.DialContext)
	closeResp(resp)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// waitLive polls until the server reports at least want live connections; false on timeout so the caller can disclose the accept shortfall
func waitLive(ctrl *control.Client, want int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s, err := ctrl.Snapshot(false)
		if err == nil && s.LiveUnavailable {
			return false
		}
		if err == nil && s.Live >= want {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}
