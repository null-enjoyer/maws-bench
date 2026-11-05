package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/workload"
)

func init() {
	mode := os.Getenv("WSBENCH_TEST_LIFECYCLE_CHILD")
	if mode == "" || len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case "serve":
		if path := os.Getenv("WSBENCH_TEST_CHILD_STARTED"); path != "" {
			_ = os.WriteFile(path, []byte("started"), 0o600)
		}
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, syscall.SIGTERM)
		fmt.Println("WS=127.0.0.1:1")
		fmt.Println("CTRL=127.0.0.1:2")
		if mode == "serve_exit" {
			for {
				if _, err := os.Stat(os.Getenv("WSBENCH_TEST_LOAD_STARTED")); err == nil {
					os.Exit(7)
				}
				time.Sleep(time.Millisecond)
			}
		}
		<-stop
		os.Exit(0)
	case "load":
		_ = os.WriteFile(os.Getenv("WSBENCH_TEST_LOAD_STARTED"), []byte("started"), 0o600)
		time.Sleep(30 * time.Millisecond)
		switch mode {
		case "load_parse":
			fmt.Println("invalid result")
		case "load_exit":
			fmt.Fprintln(os.Stderr, "load helper failed")
			os.Exit(42)
		default:
			_ = json.NewEncoder(os.Stdout).Encode(result.Result{Status: result.OK, Ops: 123, MBPerSec: 456})
		}
		os.Exit(0)
	}
}

func TestCellInitialDiagnosticsFailureStartsNoChildren(t *testing.T) {
	for _, mode := range []string{"existing", "missing_parent"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			started := filepath.Join(root, "child-started")
			t.Setenv("WSBENCH_TEST_LIFECYCLE_CHILD", "guard")
			t.Setenv("WSBENCH_TEST_CHILD_STARTED", started)
			t.Setenv("WSBENCH_TEST_LOAD_STARTED", filepath.Join(root, "load-started"))
			path := filepath.Join(root, "diagnostics.jsonl")
			if mode == "existing" {
				if err := os.WriteFile(path, []byte("preserve"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				path = filepath.Join(root, "missing", "diagnostics.jsonl")
			}
			if err := cmdCell([]string{"--diagnostics-file", path}); err == nil {
				t.Fatal("initial diagnostics failure passed")
			}
			if _, err := os.Stat(started); !os.IsNotExist(err) {
				t.Fatalf("started a child after diagnostics failed: %v", err)
			}
		})
	}
}

func TestCellUnexpectedServerExitPreservesMeasurement(t *testing.T) {
	root := t.TempDir()
	t.Setenv("WSBENCH_TEST_LIFECYCLE_CHILD", "serve_exit")
	t.Setenv("WSBENCH_TEST_LOAD_STARTED", filepath.Join(root, "load-started"))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := result.Cell{Lib: "maws-engine", Workload: "echo"}
	r, err := runCell(self, c, workload.Params{}, 0, nil)
	if err == nil || r.Status != result.Fail || r.Ops != 123 || r.MBPerSec != 456 {
		t.Fatalf("unexpected exit erased metrics or passed: result %+v, error %v", r, err)
	}
}

func TestCellPersistsActualLoadExitBeforeResultFailure(t *testing.T) {
	for _, mode := range []string{"load_parse", "load_exit"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("WSBENCH_TEST_LIFECYCLE_CHILD", mode)
			t.Setenv("WSBENCH_TEST_LOAD_STARTED", filepath.Join(root, "load-started"))
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "diagnostics.jsonl")
			d := openRunDiagnostics(path, true)
			_, cellErr := runCell(self, result.Cell{Lib: "maws-engine", Workload: "echo"}, workload.Params{}, 0, d)
			d.close()
			if cellErr == nil {
				t.Fatal("broken load result passed")
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			seenExit, seenFailure := false, false
			scan := bufio.NewScanner(f)
			for scan.Scan() {
				var record diagnosticRecord
				if err := json.Unmarshal(scan.Bytes(), &record); err != nil {
					t.Fatal(err)
				}
				if record.Type == "process_exit" && record.Role == "load" {
					seenExit = true
					details := record.Details.(map[string]any)
					want := float64(0)
					if mode == "load_exit" {
						want = 42
					}
					if record.PID == 0 || details["exit_code"] != want {
						t.Fatalf("actual load exit lost: %+v", record)
					}
				}
				if record.Type == "cell_end" {
					seenFailure = record.Details.(map[string]any)["error"] != nil
				}
			}
			if err := scan.Err(); err != nil {
				t.Fatal(err)
			}
			if !seenExit || !seenFailure {
				t.Fatalf("missing exit/failure records: exit=%t failure=%t", seenExit, seenFailure)
			}
		})
	}
}
