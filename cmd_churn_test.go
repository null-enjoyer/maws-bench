package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/null-enjoyer/maws"
	"github.com/null-enjoyer/maws-bench/internal/control"
	"github.com/null-enjoyer/maws-bench/internal/report"
	"github.com/null-enjoyer/maws-bench/internal/result"
)

func TestChurnLoadChildAcknowledgedAndDisabledDiagnostics(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "bench")
	if out, err := exec.Command("go", append(append([]string{"build"}, buildTagArgs()...), "-o", bin, ".")...).CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var up maws.Upgrader
		c, err := up.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, data, err := c.ReadMessage()
		if err == nil {
			_ = c.WriteMessage(typ, data)
		}
	}))
	defer server.Close()
	ctrl, err := control.Serve("127.0.0.1:0", control.Providers{})
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()
	for _, mode := range []string{"disabled", "acknowledged", "stopped", "EOF"} {
		t.Run(mode, func(t *testing.T) {
			requests.Store(0)
			args := []string{"load", "--lib", "fib", "--workload", "churn", "--ws", "ws" + strings.TrimPrefix(server.URL, "http"), "--ctrl", ctrl.Addr(), "--duration", "20ms", "--warmup", "0s", "--conns", "1", "--size", "256", "--churn-timing", "ready-workers"}
			cmd := exec.Command(bin, args...)
			var diagnostics *runDiagnostics
			var obs *cellDiagnostics
			var pipe *loadPhasePipe
			if mode == "acknowledged" || mode == "stopped" {
				diagnostics = openRunDiagnostics(filepath.Join(t.TempDir(), "diag.jsonl"), true)
				c := result.Cell{Lib: "fib", Workload: "churn", ChurnMethod: &result.ChurnMethod{Timing: result.ChurnReadyWorkers}}
				obs = diagnostics.begin(c, 0)
				if mode == "stopped" {
					diagnostics.close()
				}
				pipe, err = attachLoadPhases(cmd, obs)
				if err != nil {
					t.Fatal(err)
				}
				defer diagnostics.close()
			}
			if mode == "EOF" {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer r.Close()
				w.Close()
				phasesR, phasesW, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				defer phasesR.Close()
				defer phasesW.Close()
				cmd.ExtraFiles = []*os.File{r, phasesW}
				cmd.Args = append(cmd.Args, "--phase-ack-fd", "3", "--phase-fd", "4")
			}
			var stdout, stderr strings.Builder
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if obs != nil {
				obs.track("load", cmd.Process.Pid)
				pipe.started()
			}
			runErr := cmd.Wait()
			if pipe != nil {
				pipe.close()
				obs.finish(result.Result{Status: result.OK}, nil)
			}
			if mode == "EOF" {
				if runErr == nil || !strings.Contains(stderr.String(), "EOF") || requests.Load() != 0 {
					t.Fatalf("EOF failed to hold gate: %v requests=%d stderr=%s", runErr, requests.Load(), stderr.String())
				}
				return
			}
			if runErr != nil {
				t.Fatalf("load: %v %s", runErr, stderr.String())
			}
			var res result.Result
			if err := json.Unmarshal([]byte(stdout.String()), &res); err != nil {
				t.Fatal(err)
			}
			if res.Status != result.OK || res.ChurnMethod == nil || res.ChurnMethod.Timing != result.ChurnReadyWorkers || res.ChurnMethod.Client != "gorilla" || res.Churn == nil || res.Ops == 0 || res.Churn.Attempts != res.Ops+res.Fails {
				t.Fatalf("raw child identity/accounting: %+v", res)
			}
		})
	}
	checkChurnRunPropagation(t, bin)
}

func checkChurnRunPropagation(t *testing.T, bin string) {
	t.Helper()
	outDir := t.TempDir()
	cmd := exec.Command(bin, "run", "--preset", "pulse", "--lib", "maws-conn", "--base-gpc", "maws-conn", "--workload", "churn", "--conns", "1", "--duration", "40ms", "--reps", "1", "--load-client", "maws", "--churn-timing", "ready-workers", "--out", outDir)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run: %s %v", output, err)
	}
	entries, err := os.ReadDir(outDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("output directories: %v %v", entries, err)
	}
	dir := filepath.Join(outDir, entries[0].Name())
	var archived runArchive
	readJSONTestFile(t, filepath.Join(dir, "run.json"), &archived)
	if len(archived.Plans) != 1 {
		t.Fatalf("plans: %+v", archived.Plans)
	}
	plan := archived.Plans[0]
	if plan.Duration != "40ms" || plan.Warmup != "0s" || plan.Cell.ChurnMethod == nil || plan.Cell.ChurnMethod.Client != "maws" || plan.Cell.ChurnMethod.Timing != result.ChurnReadyWorkers || *plan.Cell.ChurnMethod.DurationNs != int64(40*time.Millisecond) || *plan.Cell.ChurnMethod.WarmupNs != 0 {
		t.Fatalf("plan %+v", plan)
	}
	var raw result.Result
	readJSONTestFile(t, filepath.Join(dir, "raw.jsonl"), &raw)
	var summaries []report.CellSummary
	summaryPath := filepath.Join(dir, "summary.json")
	readJSONTestFile(t, summaryPath, &summaries)
	if len(summaries) != 1 || !reflect.DeepEqual(raw.Cell, plan.Cell) || !reflect.DeepEqual(summaries[0].Cell, plan.Cell) {
		t.Fatalf("plan/child/raw/summary disagree: plan=%+v raw=%+v summaries=%+v", plan.Cell, raw.Cell, summaries)
	}
	if regressed, msg, err := report.Regress(summaryPath, summaryPath, 5); err != nil || regressed || strings.Contains(msg, "no comparable cells") {
		t.Fatalf("same method regression: %v %s %v", regressed, msg, err)
	}
	summaries[0].Cell.ChurnMethod.Client = "gorilla"
	data, err := json.Marshal(summaries)
	if err != nil {
		t.Fatal(err)
	}
	different := filepath.Join(t.TempDir(), "summary.json")
	if err := os.WriteFile(different, data, 0600); err != nil {
		t.Fatal(err)
	}
	if regressed, msg, err := report.Regress(summaryPath, different, 5); err != nil || regressed || !strings.Contains(msg, "no comparable cells") {
		t.Fatalf("different client regression: %v %s %v", regressed, msg, err)
	}
}
