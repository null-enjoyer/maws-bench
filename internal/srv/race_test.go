//go:build race

package srv

// raceEnabled skips nbio servers: nbio v1.7.2 races its own accept goroutine
// against its pollers (nbhttp engine.go:340 vs parser.go:92)
const raceEnabled = true
