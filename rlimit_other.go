//go:build !linux

package main

// raiseFDLimit is a no-op on non-Linux platforms
func raiseFDLimit() {}
