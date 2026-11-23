package workload

import (
	"encoding/binary"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/payload"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func init() { Register(broadcastDriver{}) }

// broadcastDriver measures fan-out: one publisher sends at a fixed rate to all subscribers, timing per-delivery latency
type broadcastDriver struct{}

func (broadcastDriver) Kind() string         { return "broadcast" }
func (broadcastDriver) Archetype() Archetype { return ArchBroadcast }

// Post-window drain: count late arrivals until quiet for broadcastDrainQuiet, bounded by broadcastDrainCap, so the slowest tail counts and a slow-shedding server isn't rewarded
var (
	broadcastDrainQuiet = 100 * time.Millisecond
	broadcastDrainCap   = 2 * time.Second
	broadcastDrainPoll  = 10 * time.Millisecond
)

const broadcastJournalLimit = 256 << 20

// broadcastJournal is written by one subscriber and read only after it joins
type broadcastJournal struct {
	samples  []int64
	overflow int64
}

func (j *broadcastJournal) record(latency int64) {
	if latency <= 0 {
		return
	}
	if len(j.samples) == cap(j.samples) {
		j.overflow++
		return
	}
	j.samples = append(j.samples, latency)
}

func broadcastJournalSize(subscribers int, p Params) (entries int, bytes int64, err error) {
	if subscribers < 1 || p.Duration <= 0 || p.Warmup < 0 || p.Warmup > 24*time.Hour || p.Duration > 24*time.Hour-p.Warmup {
		return 0, 0, fmt.Errorf("broadcast requires subscribers and a positive window, at most 24h including warmup")
	}
	if p.Rate < 1 || p.Rate > int(time.Second/time.Nanosecond) {
		return 0, 0, fmt.Errorf("broadcast publish rate must be between 1 and 1000000000/s")
	}
	// Delayed warmup publishes can catch up inside the measured window
	count := broadcastPublishesBefore(p.Warmup+p.Duration, p.Rate)
	if count > broadcastJournalLimit/8/int64(subscribers) {
		return 0, 0, fmt.Errorf("broadcast observation journal exceeds %d bytes; reduce subscribers, rate, warmup or duration", broadcastJournalLimit)
	}
	return int(count), count * int64(subscribers) * 8, nil
}

// Run connects p.Conns subscribers plus one publisher, paces publishes at the offered rate, and times deliveries from the payload timestamp
func (broadcastDriver) Run(wsURL string, ctrl *control.Client, p Params) (result.Result, error) {
	subN := p.Conns
	if subN < 1 {
		subN = 1
	}
	size := p.Size
	if size < 8 {
		size = 8
	}
	rate := p.Rate
	if rate <= 0 {
		rate = 100
	}
	if rate > int(time.Second/time.Nanosecond) {
		return result.Result{
			Status:    result.Fail,
			Reason:    fmt.Sprintf("publish rate %d/s exceeds nanosecond clock resolution", rate),
			Broadcast: &result.BroadcastAccounting{EffectiveRate: rate},
		}, nil
	}
	p.Conns, p.Size, p.Rate = subN, size, rate
	if _, _, err := broadcastJournalSize(subN, p); err != nil {
		return result.Result{Status: result.Fail, Reason: err.Error(), Broadcast: &result.BroadcastAccounting{
			EffectiveRate: rate, JournalLimitBytes: broadcastJournalLimit,
		}}, nil
	}

	subs := make([]loadConn, 0, subN)
	var negExt string
	srcIPs := loopbackSrcIPs(subN)
	for i := 0; i < subN; i++ {
		src := srcIPs[(i/connsPerSrcIP)%len(srcIPs)]
		c, resp, err := dial(wsURL, p.Compress, src)
		if err != nil {
			closeResp(resp)
			p.observePhase(PhaseTeardown)
			closeAll(subs)
			var failures failureStage
			failures.record(err)
			return result.Result{Status: result.Fail, Reason: "sub dial: " + err.Error(), Broadcast: &result.BroadcastAccounting{
				EffectiveRate:          rate,
				SubscriberDialFailures: failures.count.Load(),
				ErrorSamples:           failures.appendSamples(nil, "subscriber_dial"),
			}}, nil
		}
		if i == 0 {
			negExt = negotiatedExt(resp)
		}
		closeResp(resp)
		subs = append(subs, c)
	}
	var probes []loadConn
	if p.Probes > 0 {
		// Probes leave the membership before the publisher exists, so no publish can target them
		var err error
		probes, err = dialBroadcastProbes(wsURL, p.Compress, srcIPs[0], p.Probes)
		if err != nil {
			p.observePhase(PhaseTeardown)
			closeAll(subs)
			var failures failureStage
			failures.record(err)
			return result.Result{Status: result.Fail, Reason: err.Error(), Broadcast: &result.BroadcastAccounting{
				EffectiveRate: rate,
				ErrorSamples:  failures.appendSamples(nil, "probe_dial"),
			}}, nil
		}
	}
	pub, pubResp, err := dial(wsURL, p.Compress, srcIPs[0])
	if err != nil {
		closeResp(pubResp)
		p.observePhase(PhaseTeardown)
		closeAll(subs)
		closeAll(probes)
		var failures failureStage
		failures.record(err)
		return result.Result{Status: result.Fail, Reason: "pub dial: " + err.Error(), Broadcast: &result.BroadcastAccounting{
			EffectiveRate:         rate,
			PublisherDialFailures: failures.count.Load(),
			ErrorSamples:          failures.appendSamples(nil, "publisher_dial"),
		}}, nil
	}
	closeResp(pubResp)
	return runBroadcastProbed(subs, probes, pub, negExt, ctrl, p)
}

func runBroadcast(subs []loadConn, pub loadConn, negExt string, ctrl *control.Client, p Params) (result.Result, error) {
	return runBroadcastProbed(subs, nil, pub, negExt, ctrl, p)
}

// runBroadcastProbed owns the connected publisher, subscribers and probes until all I/O joins
func runBroadcastProbed(subs, probeConns []loadConn, pub loadConn, negExt string, ctrl *control.Client, p Params) (res result.Result, runErr error) {
	entries, journalBytes, err := broadcastJournalSize(len(subs), p)
	if err != nil {
		p.observePhase(PhaseTeardown)
		closeAll(subs)
		closeAll(probeConns)
		_ = pub.Close()
		return result.Result{Status: result.Fail, Reason: err.Error(), Broadcast: &result.BroadcastAccounting{
			EffectiveRate: p.Rate, JournalLimitBytes: broadcastJournalLimit,
		}}, nil
	}
	interval := time.Duration(int64(time.Second) / int64(p.Rate))

	var measureStart, measureEnd time.Time
	var startNanos, endNanos int64
	readersReady := make(chan struct{})

	journals := make([]broadcastJournal, len(subs))
	samples := make([]int64, int(journalBytes/8))
	var delivered atomic.Int64
	var deliveredInWindow atomic.Int64
	var deliveredDuringDrain atomic.Int64
	var readErrors, writeErrors failureStage
	var invalidDeliveries, duplicateDeliveries, reorderedDeliveries atomic.Int64
	receivedPerSub := make([]int64, len(subs))
	var wg sync.WaitGroup
	stop := make(chan struct{})
	stopSubscribers := sync.OnceFunc(func() {
		close(stop)
		closeAll(subs)
	})
	for i, c := range subs {
		start := i * entries
		journals[i].samples = samples[start : start : start+entries]
		wg.Add(1)
		go func(i int, c loadConn, journal *broadcastJournal) {
			defer wg.Done()
			<-readersReady
			var lastSent int64
			for {
				typ, msg, err := c.ReadMessage()
				if err != nil {
					select {
					case <-stop:
					default:
						readErrors.record(err)
					}
					return
				}
				select {
				case <-stop:
					return
				default:
				}
				if typ != binaryMessage || len(msg) != p.Size {
					invalidDeliveries.Add(1)
					continue
				}
				// Score only publishes sent inside the measured window
				sent := int64(binary.BigEndian.Uint64(msg[:8]))
				if sent < startNanos || sent >= endNanos {
					continue
				}
				if sent <= lastSent {
					invalidDeliveries.Add(1)
					if sent == lastSent {
						duplicateDeliveries.Add(1)
					} else {
						reorderedDeliveries.Add(1)
					}
					continue
				}
				lastSent = sent
				receivedPerSub[i]++
				now := time.Now()
				journal.record(now.UnixNano() - sent)
				if now.Before(measureEnd) {
					deliveredInWindow.Add(1)
				} else {
					deliveredDuringDrain.Add(1)
				}
				delivered.Add(1)
			}
		}(i, c, &journals[i])
	}
	payload := payload.Gen(p.Payload, p.Size)
	// Allocate subscriber state and payload before starting the warmup and publish schedule
	t0 := time.Now()
	measureStart = t0.Add(p.Warmup)
	measureEnd = measureStart.Add(p.Duration)
	startNanos, endNanos = measureStart.UnixNano(), measureEnd.UnixNano()
	scheduledPublishes := broadcastPublishesBefore(measureEnd.Sub(t0), p.Rate) - broadcastPublishesBefore(measureStart.Sub(t0), p.Rate)
	var probes *broadcastProbeSet
	if len(probeConns) > 0 {
		probes = newBroadcastProbeSet(probeConns, p.Duration)
		probes.start(t0, measureStart, measureEnd)
	}
	close(readersReady)

	// Single publisher goroutine so the main goroutine can snapshot at window edges without stalling the send grid
	var publishes int64
	var maxLag time.Duration
	var pubErr error
	pubStop := make(chan struct{})
	pubDone := make(chan struct{})
	pubClosing := make(chan struct{})
	stopPublishing := sync.OnceFunc(func() { close(pubStop) })
	closePublisher := sync.OnceFunc(func() {
		close(pubClosing)
		_ = pub.Close()
	})
	teardown := sync.OnceFunc(func() { p.observePhase(PhaseTeardown) })
	go func() {
		defer close(pubDone)
		timer := time.NewTimer(interval)
		timer.Stop()
		defer timer.Stop()
		var lastSent int64
		for i := int64(0); ; i++ {
			// Derive each target from its index so neither timer jitter nor interval rounding accumulates
			target := t0.Add(broadcastPublishOffset(i, p.Rate))
			if d := time.Until(target); d > 0 {
				timer.Reset(d)
				select {
				case <-timer.C:
				case <-pubStop:
					return
				}
			}
			select {
			case <-pubStop:
				return
			default:
			}
			now := time.Now()
			lag := now.Sub(target)
			if !now.Before(measureEnd) {
				return
			}
			sent := now.UnixNano()
			if sent <= lastSent {
				pubErr = fmt.Errorf("publisher timestamp %d did not follow %d", sent, lastSent)
				return
			}
			lastSent = sent
			binary.BigEndian.PutUint64(payload[:8], uint64(sent))
			if err := pub.WriteMessage(binaryMessage, payload); err != nil {
				select {
				case <-pubClosing:
				default:
					pubErr = err
					writeErrors.record(err)
				}
				return
			}
			// Count publishes and lag only inside the measured window; warmup sends warm the server but don't score
			if !now.Before(measureStart) {
				publishes++
				if lag > maxLag {
					maxLag = lag
				}
			}
		}
	}()
	defer func() {
		teardown()
		stopPublishing()
		closePublisher()
		stopSubscribers()
		if probes != nil {
			probes.close()
			probes.wait(0)
		}
		<-pubDone
		wg.Wait()
		if res.Broadcast == nil {
			res.Broadcast = &result.BroadcastAccounting{EffectiveRate: p.Rate, ScheduledPublishes: scheduledPublishes}
		}
		res.Broadcast.JournalBytes = journalBytes
		res.Broadcast.JournalLimitBytes = broadcastJournalLimit
		res.Broadcast.SubscriberReadErrors = readErrors.count.Load()
		res.Broadcast.PublisherWriteErrors = writeErrors.count.Load()
		res.Broadcast.ErrorSamples = readErrors.appendSamples(nil, "subscriber_read")
		res.Broadcast.ErrorSamples = writeErrors.appendSamples(res.Broadcast.ErrorSamples, "publisher_write")
		if probes != nil {
			res.Broadcast.ErrorSamples = probes.failures.appendSamples(res.Broadcast.ErrorSamples, "probe")
		}
	}()

	// Snapshot exactly at the measured-window start so memory/alloc deltas exclude server cold-start
	time.Sleep(time.Until(measureStart))
	s0, err := ctrl.Snapshot(false)
	if err != nil {
		return result.Result{Status: result.Fail, Reason: "ctrl start: " + err.Error()}, nil
	}
	p.observePhase(PhaseMeasureStart)
	time.Sleep(time.Until(measureEnd))
	p.observePhase(PhaseMeasureEnd)
	stopPublishing()
	p.observePhase(PhaseDrain)

	// Drain in-flight deliveries until quiet so the slowest late arrivals still count (cap broadcastDrainCap so a wedged consumer can't hang)
	drainStart := time.Now()
	drainDeadline := drainStart.Add(broadcastDrainCap)
	prev := delivered.Load()
	quietSince := drainStart
	var drainStop string
	for {
		select {
		case <-pubDone:
			if pubErr != nil {
				drainStop = "publish_error"
			} else if delivered.Load() >= publishes*int64(len(subs)) {
				drainStop = "complete"
			}
		default:
		}
		if drainStop != "" {
			break
		}
		time.Sleep(broadcastDrainPoll)
		now := time.Now()
		if cur := delivered.Load(); cur != prev {
			prev = cur
			quietSince = now
		}
		if !now.Before(drainDeadline) {
			drainStop = "cap"
			break
		}
		if now.Sub(quietSince) >= broadcastDrainQuiet {
			drainStop = "quiet"
			break
		}
	}
	drainDuration := time.Since(drainStart)

	var publishStalled bool
	select {
	case <-pubDone:
	default:
		publishStalled = true
		teardown()
		closePublisher()
		<-pubDone
	}
	// Probes finish their last in-window echo within the drain cap
	if probes != nil {
		probes.wait(max(time.Until(measureEnd.Add(broadcastDrainCap)), 0))
	}
	teardown()
	stopSubscribers()
	wg.Wait()
	s1, err := ctrl.Snapshot(false)
	if err != nil {
		return result.Result{Status: result.Fail, Reason: "ctrl end: " + err.Error()}, nil
	}

	deliveries := delivered.Load()
	var incompleteSubscribers int
	var lostDeliveries int64
	minReceived, maxReceived := int64(-1), int64(0)
	for _, received := range receivedPerSub {
		if received != publishes {
			incompleteSubscribers++
		}
		lostDeliveries += max(publishes-received, 0)
		if minReceived < 0 || received < minReceived {
			minReceived = received
		}
		maxReceived = max(maxReceived, received)
	}
	minReceived = max(minReceived, 0)

	merged := metric.NewHist(1, 60e9, 3)
	var journalOverflows int64
	for _, journal := range journals {
		journalOverflows += journal.overflow
		for _, latency := range journal.samples {
			merged.Record(latency)
		}
	}

	// Throughput counts arrivals inside the measured window. Ops retains the full cohort for delivery checks and allocation attribution.
	inWindow := deliveredInWindow.Load()
	res = result.Result{
		ServerRuntime:     &s1.Runtime,
		KeepAliveObserved: keepAliveObserved(s0, s1),
		Status:            result.OK,
		Ops:               deliveries,
		DurationNs:        p.Duration.Nanoseconds(),
		MBPerSec:          mbPerSec(inWindow, p.Size, p.Duration),
		MsgsPerSec:        float64(inWindow) / p.Duration.Seconds(),
		P50:               merged.Percentile(50),
		P90:               merged.Percentile(90),
		P99:               merged.Percentile(99),
		P999:              merged.Percentile(99.9),
		MaxLat:            merged.Max(),
		MeanLat:           int64(merged.Mean()),
		Goroutines:        s1.Mem.Goroutines,
		GCPauseP99:        s1.Mem.GCPauseP99,
		RSSStart:          s0.RSS,
		RSSEnd:            s1.RSS,
		RSSSource:         s0.RSSSource,
		NegotiatedExt:     negExt,
		Broadcast: &result.BroadcastAccounting{
			JournalOverflows:      journalOverflows,
			EffectiveRate:         p.Rate,
			ScheduledPublishes:    scheduledPublishes,
			MaxPublishLagNs:       maxLag.Nanoseconds(),
			Published:             publishes,
			ExpectedDeliveries:    publishes * int64(len(subs)),
			DeliveredInWindow:     inWindow,
			DeliveredDuringDrain:  deliveredDuringDrain.Load(),
			DrainDurationNs:       drainDuration.Nanoseconds(),
			DrainStop:             drainStop,
			SubscriberReadErrors:  readErrors.count.Load(),
			PublisherWriteErrors:  writeErrors.count.Load(),
			InvalidDeliveries:     invalidDeliveries.Load(),
			IncompleteSubscribers: incompleteSubscribers,
			DuplicateDeliveries:   duplicateDeliveries.Load(),
			ReorderedDeliveries:   reorderedDeliveries.Load(),
			LostDeliveries:        lostDeliveries,
			MinSubscriberReceived: minReceived,
			MaxSubscriberReceived: maxReceived,
		},
	}
	res.Broadcast.ServerFanout = s1.Fanout
	if probes != nil {
		res.Broadcast.Probe = probes.results()
	}
	attr := metric.Attribute(s0.Mem, s1.Mem, deliveries)
	res.BytesPerOp = attr.BytesPerOp
	res.AllocsPerOp = attr.AllocsPerOp
	recordServerHeap(&res, s0, s1)

	// If the publisher couldn't keep pace, the result reflects the load generator not the server, so mark it client-bound
	if publishes < scheduledPublishes {
		res.Status = result.ClientBound
		res.Reason = fmt.Sprintf("published %d of %d scheduled publishes (client-bound)", publishes, scheduledPublishes)
	} else if maxLag > 200*time.Millisecond {
		res.Status = result.ClientBound
		res.Reason = fmt.Sprintf("publisher lagged offered rate by %s (client-bound)", maxLag.Round(time.Millisecond))
	}
	// Delivery accounting gates every publisher outcome without assuming a missing delivery was dropped
	switch expected := res.Broadcast.ExpectedDeliveries; {
	case journalOverflows > 0:
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("broadcast observation journal overflowed by %d samples", journalOverflows)
	case publishStalled:
		res.Status = result.Fail
		res.Reason = "publisher write did not finish before drain stopped"
	case pubErr != nil:
		res.Status = result.Fail
		res.Reason = "publish: " + pubErr.Error()
	case res.Broadcast.InvalidDeliveries > 0:
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("received %d invalid broadcast deliveries", res.Broadcast.InvalidDeliveries)
	case deliveries != expected:
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("received %d of %d expected deliveries before drain stopped (%s)", deliveries, expected, drainStop)
	case incompleteSubscribers > 0:
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("%d subscribers did not receive the expected publish count", incompleteSubscribers)
	case res.Broadcast.SubscriberReadErrors > 0:
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("%d subscribers failed before teardown", res.Broadcast.SubscriberReadErrors)
	case probes != nil && (res.Broadcast.Probe.Errors > 0 || res.Broadcast.Probe.Stray > 0 || res.Broadcast.Probe.Echoed != res.Broadcast.Probe.Sent):
		pr := res.Broadcast.Probe
		res.Status = result.Fail
		res.Reason = fmt.Sprintf("probes: %d of %d echoes, %d stray messages, %d errors", pr.Echoed, pr.Sent, pr.Stray, pr.Errors)
	case deliveries == 0:
		res.Status = result.Fail
		res.Reason = "zero deliveries"
	}
	if res.Status == result.OK && res.Broadcast.ExceedsDrainBudget(len(subs)) {
		res.Status = result.ServerSaturated
		res.Reason = fmt.Sprintf("broadcast backlog exceeded drain budget: %d deliveries after window, drain %s", res.Broadcast.DeliveredDuringDrain, drainDuration.Round(time.Millisecond))
	}
	return res, nil
}

func broadcastPublishOffset(index int64, rate int) time.Duration {
	seconds, remainder := index/int64(rate), index%int64(rate)
	return time.Duration(seconds)*time.Second + time.Duration(remainder)*time.Second/time.Duration(rate)
}

func broadcastPublishesBefore(offset time.Duration, rate int) int64 {
	if offset <= 0 {
		return 0
	}
	seconds, remainder := offset/time.Second, offset%time.Second
	fraction := int64(remainder) * int64(rate)
	return int64(seconds)*int64(rate) + (fraction+int64(time.Second)-1)/int64(time.Second)
}
