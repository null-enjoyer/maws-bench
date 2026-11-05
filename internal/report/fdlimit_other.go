//go:build !linux

package report

// fdLimit is unavailable off Linux; returns 0
func fdLimit() uint64 { return 0 }
