package main

import "strings"

// testTags lists the compatibility tags of the test binary
var testTags []string

// buildTagArgs passes the compatibility tags to benchmark executables that
// tests build, so they compile against the same core as the test binary
func buildTagArgs() []string {
	if len(testTags) == 0 {
		return nil
	}
	return []string{"-tags=" + strings.Join(testTags, ",")}
}
