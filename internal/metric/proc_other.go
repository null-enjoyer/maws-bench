//go:build !linux

package metric

// RSS reports process resident set size; only implemented on Linux, so ok == false elsewhere
func RSS() (bytes uint64, source string, ok bool) { return 0, "", false }
