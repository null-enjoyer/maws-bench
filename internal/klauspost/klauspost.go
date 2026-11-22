// Package klauspost adapts klauspost/compress to maws.FlateFactory. maws uses
// it for outgoing messages and decodes incoming ones with its own inflater.
package klauspost

import (
	"io"

	kpflate "github.com/klauspost/compress/flate"
	"github.com/null-enjoyer/maws"
)

// Factory is stateless and safe to share across goroutines
type Factory struct{}

var _ maws.FlateFactory = Factory{}

// NewFlateWriter returns a writer that maws resets onto the message destination
func (Factory) NewFlateWriter(level int) (maws.FlateWriter, error) {
	return kpflate.NewWriter(io.Discard, level)
}
