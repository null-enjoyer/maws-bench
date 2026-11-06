package report

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// SourceStamp carries source provenance in the executable's linker settings
var SourceStamp string

const sourceStampFlag = "-X=github.com/null-enjoyer/maws-bench/internal/report.SourceStamp="
const mawsModule = "github.com/null-enjoyer/maws"

// Source records the local library checkout used to build an executable
type Source struct {
	Revision string `json:"revision"`
	Dirty    bool   `json:"dirty"`
	SHA256   string `json:"sha256"`
}

func localSources(settings map[string]string) (map[string]Source, error) {
	for _, flag := range strings.Fields(settings["-ldflags"]) {
		if !strings.HasPrefix(flag, sourceStampFlag) {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(flag, sourceStampFlag))
		if err != nil {
			return nil, fmt.Errorf("decode local source stamp: %w", err)
		}
		var sources map[string]Source
		if err := json.Unmarshal(data, &sources); err != nil {
			return nil, fmt.Errorf("parse local source stamp: %w", err)
		}
		for module, source := range sources {
			digest, err := hex.DecodeString(source.SHA256)
			if source.Revision == "" || err != nil || len(digest) != 32 {
				return nil, fmt.Errorf("invalid local source stamp for %s", module)
			}
		}
		return sources, nil
	}
	return nil, nil
}

func validateLocalSources(e Executable) error {
	for _, module := range e.Modules {
		if module.Path == mawsModule && isLocalSource(module) {
			if _, ok := e.LocalSources[mawsModule]; !ok {
				return fmt.Errorf("local maws source provenance is missing; rebuild with python3 scripts/build.py")
			}
		}
	}
	return nil
}

func isLocalSource(module BuildModule) bool {
	if module.Replace != nil {
		return module.Replace.Version == ""
	}
	return module.Version == "" || module.Version == "(devel)"
}
