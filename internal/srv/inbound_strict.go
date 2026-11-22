//go:build !maws_flatereader

package srv

// mawsInbound names the decoder for messages maws receives: its built-in
// strict inflater, whatever FlateFactory compresses outgoing messages
const mawsInbound = "maws"
