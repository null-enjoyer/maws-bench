//go:build maws_flatereader

// The maws_flatereader tag requires a core with maws.FlateReader and
// a factory-provided inbound decoder. It selects klauspost in both directions.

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
