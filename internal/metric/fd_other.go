//go:build !linux

package metric

// OpenFDs reports descriptor counts as unavailable outside Linux
func OpenFDs() (int, bool) { return 0, false }
