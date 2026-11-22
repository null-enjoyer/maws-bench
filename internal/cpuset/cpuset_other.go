//go:build !linux

package cpuset

import "fmt"

// Allowed reports that affinity observation is unavailable on this platform
func Allowed() (string, error) { return "", fmt.Errorf("CPU affinity observation requires Linux") }

// Discover leaves placement unchanged when physical topology is unavailable
func Discover() Placement {
	return Placement{Policy: "unavailable", Unavailable: "physical CPU placement requires Linux"}
}

// Explicit reports that explicit placement requires Linux
func Explicit(server, load string) (string, string, error) {
	return "", "", fmt.Errorf("explicit CPU placement requires Linux")
}
