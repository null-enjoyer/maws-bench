//go:build !linux

package metric

// SampleKeepAlive reports socket observation as unavailable outside Linux
func SampleKeepAlive(int) KeepAliveSample {
	return KeepAliveSample{Error: "socket keepalive observation requires Linux"}
}
