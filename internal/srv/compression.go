package srv

import (
	"runtime"
	"runtime/debug"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/klauspost"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

const compressionLevel = 1

func stdlibDeflate(threshold int) result.DeflateSettings {
	return result.DeflateSettings{
		Codec: "compress/flate", Version: runtime.Version(), Level: compressionLevel,
		ThresholdBytes: threshold, WindowBits: 15,
	}
}

func klauspostDeflate(threshold int) result.DeflateSettings {
	s := stdlibDeflate(threshold)
	s.Codec = "github.com/klauspost/compress/flate"
	s.Version = moduleVersion("github.com/klauspost/compress")
	return s
}

func mawsDeflate(useKlauspost bool) result.DeflateSettings {
	s := stdlibDeflate(1)
	if useKlauspost {
		s = klauspostDeflate(1)
	}
	s.SkipIfNotSmaller = true
	s.Inbound = mawsInbound
	return s
}

func mawsFlateFactory(useKlauspost bool) maws.FlateFactory {
	if useKlauspost {
		return klauspost.Factory{}
	}
	return nil
}

// CompressionProfileFor describes a registered adapter and the selected load client
func CompressionProfileFor(lib, loadClient string) (*result.CompressionProfile, error) {
	a, err := Get(lib)
	if err != nil {
		return nil, err
	}
	client := stdlibDeflate(0)
	if loadClient == "maws" {
		client = mawsDeflate(false)
	} else {
		loadClient = "gorilla"
	}
	return &result.CompressionProfile{
		Server: a.Caps().Deflate, Client: client, ClientLibrary: loadClient,
	}, nil
}

func moduleVersion(path string) string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, dep := range info.Deps {
		if dep.Path != path {
			continue
		}
		if dep.Replace != nil {
			dep = dep.Replace
		}
		if dep.Version != "" && dep.Version != "(devel)" {
			return dep.Version
		}
		return dep.Path
	}
	return "unknown"
}
