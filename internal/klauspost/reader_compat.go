//go:build maws_flatereader

// The maws_flatereader tag builds against a maws core from before the
// writer-only FlateFactory (up to 519e8fe), whose factory also supplied the
// inbound decoder. It keeps that core's klauspost decoding unchanged.

package klauspost

import (
	kpflate "github.com/klauspost/compress/flate"
	"github.com/null-enjoyer/maws"
)

// NewFlateReader returns a reader that maws resets with the message and dictionary
func (Factory) NewFlateReader() maws.FlateReader {
	fr := kpflate.NewReader(nil)
	r, ok := fr.(maws.FlateReader)
	if !ok {
		panic("klauspost: flate.NewReader did not return a maws.FlateReader (no dictionary-aware Reset)")
	}
	return r
}
