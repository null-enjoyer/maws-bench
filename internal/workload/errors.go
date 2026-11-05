package workload

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

const (
	errorSamplesPerStage = 2
	errorSampleBytes     = 256
)

// failureStage keeps all failures and a fixed number of distinct examples
type failureStage struct {
	count   atomic.Int64
	mu      sync.Mutex
	samples [errorSamplesPerStage]string
	n       int
}

func (f *failureStage) record(err error) {
	f.count.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.n == len(f.samples) {
		return
	}
	message := boundedErrorMessage(err)
	for _, sample := range f.samples[:f.n] {
		if sample == message {
			return
		}
	}
	f.samples[f.n] = strings.Clone(message)
	f.n++
}

func boundedErrorMessage(err error) string {
	message := err.Error()
	if len(message) > errorSampleBytes {
		message = message[:errorSampleBytes]
	}
	return strings.ToValidUTF8(message, "?")
}

func (f *failureStage) appendSamples(dst []result.ErrorSample, stage string) []result.ErrorSample {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, message := range f.samples[:f.n] {
		dst = append(dst, result.ErrorSample{Stage: stage, Message: message})
	}
	return dst
}
