package workload

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/metric"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestBroadcastJournalPreservesHistogram(t *testing.T) {
	legacy := metric.NewHist(1, 60e9, 3)
	joined := metric.NewHist(1, 60e9, 3)
	for subscriber := range 3 {
		local := metric.NewHist(1, 60e9, 3)
		journal := broadcastJournal{samples: make([]int64, 0, 1000)}
		for i := range 1000 {
			latency := int64(i-2) * int64(i+subscriber) * 100003
			journal.record(latency)
			if latency > 0 {
				local.Record(latency)
			}
		}
		legacy.Merge(local)
		for _, latency := range journal.samples {
			joined.Record(latency)
		}
		if journal.overflow != 0 {
			t.Fatalf("subscriber %d overflowed", subscriber)
		}
	}
	if !reflect.DeepEqual(joined, legacy) {
		t.Fatal("joined journal changed histogram counts, extrema or precision")
	}
}

func TestBroadcastJournalBounds(t *testing.T) {
	journal := broadcastJournal{samples: make([]int64, 0, 2)}
	for _, latency := range []int64{-1, 0, 1, 2, 3, 4} {
		journal.record(latency)
	}
	if !reflect.DeepEqual(journal.samples, []int64{1, 2}) || cap(journal.samples) != 2 || journal.overflow != 2 {
		t.Fatalf("bounded journal changed samples or failed to count overflow: %+v", journal)
	}
}

func TestBroadcastJournalSize(t *testing.T) {
	for _, tc := range []struct {
		name       string
		subs, rate int
		warmup     time.Duration
		duration   time.Duration
		entries    int
		bytes      int64
	}{
		{"10k headline", 10000, 10, 3 * time.Second, 30 * time.Second, 330, 26_400_000},
		{"50k headline", 50000, 1, 3 * time.Second, 30 * time.Second, 33, 13_200_000},
		{"fractional warmup", 1, 3, 400 * time.Millisecond, 600 * time.Millisecond, 3, 24},
		{"inclusive start", 1, 1, 0, time.Nanosecond, 1, 8},
		{"exact limit", 1, broadcastJournalLimit / 8, 0, time.Second, broadcastJournalLimit / 8, broadcastJournalLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries, bytes, err := broadcastJournalSize(tc.subs, Params{Rate: tc.rate, Warmup: tc.warmup, Duration: tc.duration})
			if err != nil || entries != tc.entries || bytes != tc.bytes {
				t.Fatalf("size=%d entries/%d bytes, err=%v; want %d/%d", entries, bytes, err, tc.entries, tc.bytes)
			}
		})
	}
	for _, tc := range []struct {
		subs int
		p    Params
	}{
		{0, Params{Rate: 1, Duration: time.Second}},
		{1, Params{Rate: 0, Duration: time.Second}},
		{1, Params{Rate: 1, Duration: 0}},
		{1, Params{Rate: 1, Warmup: -1, Duration: time.Second}},
		{1, Params{Rate: 1_000_000_001, Duration: time.Second}},
		{1, Params{Rate: broadcastJournalLimit/8 + 1, Duration: time.Second}},
		{1, Params{Rate: 1, Warmup: 24 * time.Hour, Duration: 1}},
		{1, Params{Rate: 1_000_000_000, Duration: 24 * time.Hour}},
		{int(^uint(0) >> 1), Params{Rate: 1, Duration: time.Second}},
	} {
		if _, _, err := broadcastJournalSize(tc.subs, tc.p); err == nil {
			t.Fatalf("invalid journal plan accepted: subs=%d params=%+v", tc.subs, tc.p)
		}
	}
}

func TestBroadcastJournalLimitBeforeDial(t *testing.T) {
	var requests atomic.Int64
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer peer.Close()
	res, err := (broadcastDriver{}).Run("ws"+strings.TrimPrefix(peer.URL, "http"), nil, Params{
		Conns: 1000000, Rate: 100, Duration: time.Second,
	})
	if err != nil || res.Status != result.Fail || !strings.Contains(res.Reason, "observation journal exceeds") || requests.Load() != 0 {
		t.Fatalf("oversized journal reached dial: result=%+v requests=%d err=%v", res, requests.Load(), err)
	}
}

func TestBroadcastInvalidJournalClosesConnections(t *testing.T) {
	sub, pub := newBroadcastTestConn(), newBroadcastTestConn()
	res, err := runBroadcast([]loadConn{sub}, pub, "", nil, Params{Rate: 100, Duration: 0})
	if err != nil || res.Status != result.Fail || res.Broadcast == nil {
		t.Fatalf("invalid plan result=%+v err=%v", res, err)
	}
	for name, conn := range map[string]*broadcastTestConn{"subscriber": sub, "publisher": pub} {
		select {
		case <-conn.closed:
		default:
			t.Fatalf("invalid journal left %s open", name)
		}
	}
}
