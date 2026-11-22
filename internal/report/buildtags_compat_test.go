//go:build maws_flatereader

package report

// testBuildFlags passes the compatibility tag to benchmark executables that
// tests build, so they compile against the same core as the test binary
const testBuildFlags = "-tags=maws_flatereader"
