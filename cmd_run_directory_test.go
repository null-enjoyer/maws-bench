package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunDirectoriesIsolateConcurrentArtifacts(t *testing.T) {
	base := filepath.Join(t.TempDir(), "nested", "results")
	at := time.Date(2026, time.October, 6, 12, 34, 56, 0, time.FixedZone("offset", 3*60*60))
	const preset = "full-deflate"
	const prefix = "20261006"
	const suffix = "-full-deflate-093456Z"
	artifacts := []string{"env.json", "run.json", "preset.yml", "raw.jsonl"}
	const runs = 32
	type writtenRun struct {
		dir string
		id  int
		err error
	}
	start := make(chan struct{})
	written := make(chan writtenRun, runs)
	for id := range runs {
		go func() {
			<-start
			dir, err := createRunDir(base, at, preset)
			for _, name := range artifacts {
				if err != nil {
					break
				}
				err = os.WriteFile(filepath.Join(dir, name), []byte(fmt.Sprintf("run %d: %s", id, name)), 0o644)
			}
			written <- writtenRun{dir: dir, id: id, err: err}
		}()
	}
	close(start)
	runDirs := make(map[string]int, runs)
	for range runs {
		run := <-written
		if run.err != nil {
			t.Errorf("run %d: %v", run.id, run.err)
			continue
		}
		if prior, ok := runDirs[run.dir]; ok {
			t.Errorf("runs %d and %d share directory %s", prior, run.id, run.dir)
		}
		runDirs[run.dir] = run.id
		if !strings.HasPrefix(filepath.Base(run.dir), prefix+"-") || !strings.HasSuffix(filepath.Base(run.dir), suffix) {
			t.Errorf("directory %s does not retain UTC time and preset", run.dir)
		}
	}
	if t.Failed() {
		t.FailNow()
	}

	legacy := filepath.Join(base, prefix)
	if err := os.Mkdir(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range artifacts {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte("legacy run"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := createRunDir(base, at, preset)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := runDirs[dir]; ok || dir == legacy {
		t.Fatalf("successive run reused %s", dir)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != runs+2 {
		t.Fatalf("run directory count = %d, want %d", len(entries), runs+2)
	}
	for dir, id := range runDirs {
		for _, name := range artifacts {
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if want := fmt.Sprintf("run %d: %s", id, name); string(got) != want {
				t.Errorf("%s/%s = %q, want %q", dir, name, got, want)
			}
		}
	}
	for _, name := range artifacts {
		got, err := os.ReadFile(filepath.Join(legacy, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "legacy run" {
			t.Errorf("legacy %s overwritten: %q", name, got)
		}
	}
}

func TestRunDirectoryRejectsFileAsParent(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, []byte("preserve me"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{parent, filepath.Join(parent, "results")} {
		dir, err := createRunDir(base, time.Now(), "smoke")
		if err == nil || dir != "" {
			t.Errorf("createRunDir(%q) = %q, %v, want empty path and error", base, dir, err)
		}
	}
	got, err := os.ReadFile(parent)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "preserve me" {
		t.Fatalf("parent file overwritten: %q", got)
	}
}

func TestRunDirectoryContainsUnsafePresetNames(t *testing.T) {
	base := t.TempDir()
	for _, preset := range []string{"../outside", "a/b\\c", "*", "", "..", "\u0442\u0435\u0441\u0442", strings.Repeat("x", 300)} {
		dir, err := createRunDir(base, time.Now(), preset)
		if err != nil {
			t.Fatalf("preset %q: %v", preset, err)
		}
		if filepath.Dir(dir) != base || strings.ContainsAny(filepath.Base(dir), "*/\\") || len(filepath.Base(dir)) > 100 {
			t.Fatalf("unsafe preset %q produced %q", preset, dir)
		}
	}
}
