package report

import "strings"

// testTags lists the compatibility tags of the test binary
var testTags []string

// testBuildFlags passes the compatibility tags to benchmark executables that
// tests build, so they compile against the same core as the test binary
func testBuildFlags() string {
	if len(testTags) == 0 {
		return ""
	}
	return "-tags=" + strings.Join(testTags, ",")
}
