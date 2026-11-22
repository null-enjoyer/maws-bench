//go:build maws_flatereader

package srv

// mawsInbound is empty for a core from before the writer-only FlateFactory,
// whose configured codec also decoded inbound messages
const mawsInbound = ""
