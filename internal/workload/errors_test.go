package workload

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestFailureStageBoundsConcurrentEvidence(t *testing.T) {
	var stage failureStage
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			stage.record(errors.New(string(rune('a'+i%2)) + strings.Repeat("界", 1000)))
		}(i)
	}
	wg.Wait()
	samples := stage.appendSamples(nil, "read")
	if stage.count.Load() != 32 || len(samples) != 2 {
		t.Fatalf("lost failures or exceeded sample bound: count=%d samples=%+v", stage.count.Load(), samples)
	}
	for _, sample := range samples {
		if sample.Stage != "read" || len(sample.Message) > 256 || !utf8.ValidString(sample.Message) {
			t.Fatalf("unbounded or invalid error evidence: %+v", sample)
		}
	}
}
