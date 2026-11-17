package result

// EngineMethod records the requested policy. Zero acceptors uses the original
// listener without SO_REUSEPORT. Zero workers follows the server's CPU affinity.
type EngineMethod struct {
	Admission string `json:"admission"`
	Acceptors int    `json:"acceptors"`
	Workers   int    `json:"workers"`
	Spin      string `json:"spin"`
}

// ValidAdmission accepts the zero-value HTTP policy used by adapter callers.
func (m EngineMethod) ValidAdmission() bool {
	switch m.Admission {
	case "", "http", "direct", "native":
		return true
	default:
		return false
	}
}

// EngineProvider reports which adapters share the maws Engine configuration.
func EngineProvider(lib string) bool {
	return lib == "maws-engine" || lib == "maws-engine-klauspost"
}

const (
	EchoBaseline      = "baseline"
	EchoSmallBuffered = "small-buffered"
)

// EffectiveEchoClient keeps streaming reads and writes concurrent for large or
// compressed traffic. Every server adapter uses the same eligibility test.
func EffectiveEchoClient(requested string, size int, compress bool) string {
	if requested == EchoSmallBuffered && !compress && size >= 1 && size <= 1024 {
		return EchoSmallBuffered
	}
	return EchoBaseline
}
