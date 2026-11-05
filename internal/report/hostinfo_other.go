//go:build !linux

package report

// collectHost has no portable source for the machine specs off Linux; returns nil
func collectHost() *Host { return nil }
