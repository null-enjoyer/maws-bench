package result

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCompressionProvenanceRoundTrip(t *testing.T) {
	profile := &CompressionProfile{
		Server:        DeflateSettings{Codec: "compress/flate", Version: "go1.25.0", Level: 1, ThresholdBytes: 1, WindowBits: 15, SkipIfNotSmaller: true},
		Client:        DeflateSettings{Codec: "compress/flate", Version: "go1.25.0", Level: 1, WindowBits: 15},
		ClientLibrary: "gorilla",
	}
	data, err := json.Marshal(Result{Cell: Cell{Lib: "maws-conn", Compress: true, Compression: profile}})
	if err != nil {
		t.Fatal(err)
	}
	var got Result
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Compression, profile) {
		t.Fatalf("compression provenance changed: %s", data)
	}
	for _, fragment := range []string{`"context_takeover":false`, `"threshold_bytes":0`, `"skip_if_not_smaller":false`} {
		if !strings.Contains(string(data), fragment) {
			t.Errorf("explicit policy %s missing: %s", fragment, data)
		}
	}
	var legacy Result
	if err := json.Unmarshal([]byte(`{"lib":"maws-conn","compress":true}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Compression != nil {
		t.Fatalf("legacy compression provenance was inferred: %+v", legacy.Compression)
	}
	data, err = json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"compression":`) {
		t.Fatalf("legacy result gained compression provenance: %s", data)
	}
}
