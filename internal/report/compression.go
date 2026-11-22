package report

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

// compressionKey keeps settings absent from archived records distinct from measured settings
func compressionKey(c result.Cell) string {
	if !c.Compress {
		return "raw"
	}
	if c.Compression == nil {
		return "unknown"
	}
	data, _ := json.Marshal(c.Compression)
	return string(data)
}

// compressionCohort matches the codec and operating point for nonempty benchmark messages
func compressionCohort(c result.Cell) string {
	if !c.Compress || c.Compression == nil {
		return compressionKey(c)
	}
	profile := *c.Compression
	profile.Server.ThresholdBytes = max(1, profile.Server.ThresholdBytes)
	profile.Client.ThresholdBytes = max(1, profile.Client.ThresholdBytes)
	// Whether a library sends an incompressible result uncompressed, and which
	// decoder it uses for inbound messages, is part of its stack
	profile.Server.SkipIfNotSmaller = false
	profile.Server.Inbound = ""
	profile.Client.Inbound = ""
	c.Compression = &profile
	return compressionKey(c)
}

func compressionLabel(c result.Cell) string {
	if !c.Compress {
		return "raw"
	}
	if c.Compression == nil {
		return "deflate (settings unavailable)"
	}
	s := c.Compression.Server
	return fmt.Sprintf("deflate %s %s level %d threshold %dB window %d %s",
		codecLabel(s.Codec), s.Version, s.Level, max(1, s.ThresholdBytes), s.WindowBits, takeoverLabel(s.ContextTakeover))
}

func compressionClientKey(c result.Cell) string {
	if !c.Compress || c.Compression == nil {
		return ""
	}
	profile := *c.Compression
	profile.Server = result.DeflateSettings{}
	profile.Client.ThresholdBytes = max(1, profile.Client.ThresholdBytes)
	c.Compression = &profile
	return compressionKey(c)
}

func compressionClientLabel(c result.Cell) string {
	if c.Compression == nil {
		return "client settings unavailable"
	}
	return "client " + c.Compression.ClientLibrary + ": " + deflateDescription(c.Compression.Client)
}

func codecLabel(codec string) string {
	if codec == "compress/flate" {
		return "stdlib"
	}
	if codec == "github.com/klauspost/compress/flate" {
		return "klauspost"
	}
	return codec
}

func takeoverLabel(takeover bool) string {
	if takeover {
		return "context takeover"
	}
	return "no context takeover"
}

func deflateDescription(s result.DeflateSettings) string {
	policy := "compresses eligible messages even when output grows"
	if s.SkipIfNotSmaller {
		policy = "sends raw when compression is not smaller"
	}
	return fmt.Sprintf("%s %s, level %d, threshold %dB, window %d bits, %s, %s, %s",
		s.Codec, s.Version, s.Level, s.ThresholdBytes, s.WindowBits, takeoverLabel(s.ContextTakeover), policy, inboundLabel(s))
}

// inboundLabel names the inbound decoder. Records without the field used the
// configured codec in both directions
func inboundLabel(s result.DeflateSettings) string {
	if s.Inbound == "" {
		return "inbound decoded by the same codec"
	}
	return "inbound decoded by " + s.Inbound + "'s built-in inflater"
}

func compressionExactLabel(c result.Cell) string {
	if c.Compression == nil {
		return "settings unavailable"
	}
	p := c.Compression
	policy := "keeps compressed output"
	if p.Server.SkipIfNotSmaller {
		policy = "sends raw when compression is not smaller"
	}
	return fmt.Sprintf("server threshold %dB, %s, %s; client threshold %dB", p.Server.ThresholdBytes, policy, inboundLabel(p.Server), p.Client.ThresholdBytes)
}

func compressionDisclosure(c result.Cell) string {
	if !c.Compress {
		return ""
	}
	if c.Compression == nil {
		return c.Lib + " - compression settings unavailable in this archive; no codec or default-backend attribution is possible"
	}
	p := c.Compression
	return c.Lib + " - server: " + deflateDescription(p.Server) + "; client " + p.ClientLibrary + ": " + deflateDescription(p.Client)
}

func compressionNotes(subs []CellSummary) []string {
	for _, s := range subs {
		if s.Cell.Compress {
			return []string{
				"Deflate figures measure the total configured WebSocket stack. Rows compare the same codec/version, level, window, context-takeover policy and client. The codec is the configured compressor. Thresholds 0B and 1B are equivalent for these nonempty payloads. The policy for sending incompressible messages raw and the inbound decoder remain library-specific and are disclosed below. Different codecs and archives with unavailable settings occupy separate rows.",
				"The reported compression ratio is logical payload bytes divided by observed WebSocket wire bytes, including frame headers; it is not a standalone codec ratio. See each adapter's server and client settings in the footnotes.",
			}
		}
	}
	return nil
}

// compressionBenchmarkAxis preserves exact configuration identity in benchstat output
func compressionBenchmarkAxis(c result.Cell) string {
	axis := compressAxis(c.Compress)
	if !c.Compress {
		return axis
	}
	if c.Compression == nil {
		return axis + "/settings=unknown"
	}
	p := c.Compression
	part := func(s result.DeflateSettings) string {
		axis := fmt.Sprintf("%s-%s-l%d-t%d-w%d-ct%t-skip%t", codecLabel(s.Codec), s.Version,
			s.Level, s.ThresholdBytes, s.WindowBits, s.ContextTakeover, s.SkipIfNotSmaller)
		if s.Inbound != "" {
			axis += "-in" + s.Inbound
		}
		return axis
	}
	return axis + "/server=" + strings.ReplaceAll(part(p.Server), "/", "_") +
		"/client=" + p.ClientLibrary + "-" + strings.ReplaceAll(part(p.Client), "/", "_")
}
