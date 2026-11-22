//go:build maws_flatereader

package main

// testBuildTags passes the compatibility tag to benchmark executables that
// tests build, so they compile against the same core as the test binary
var testBuildTags = []string{"-tags=maws_flatereader"}
