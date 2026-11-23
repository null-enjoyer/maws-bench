package report

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/null-enjoyer/maws-bench/internal/result"
)

func engineMethod(c result.Cell) string {
	if c.Engine == nil {
		return c.LegacyMethod
	}
	e := c.Engine
	acceptors := "1-listener"
	if e.Acceptors > 0 {
		acceptors = fmt.Sprintf("%d-reuseport", e.Acceptors)
	}
	workers := "auto"
	if e.Workers > 0 {
		workers = itoa(e.Workers)
	}
	// "default" changes meaning with the linked maws: name the resolved budget when
	// recorded, and keep unrecorded history apart from it
	spin := e.Spin
	if spin == "default" && e.SpinBudget != "" {
		spin += "(" + e.SpinBudget + ")"
	}
	return fmt.Sprintf("%s,%s,%s-workers,%s-spin", e.Admission, acceptors, workers, spin)
}

func echoMethod(c result.Cell) string {
	if c.EchoClient == "" && c.EchoLoadLibrary == "" {
		return ""
	}
	if c.EchoClient == "" {
		return c.EchoLoadLibrary + ":unspecified"
	}
	if c.EchoLoadLibrary == "" {
		return "unspecified:" + c.EchoClient
	}
	return c.EchoLoadLibrary + ":" + c.EchoClient
}

// Empty historical fields retain the old key. Fresh cells always record the
// effective policy, including defaults, so an unspecified method stays distinct.
func methodAxis(name, value string) string {
	if value == "" {
		return ""
	}
	return "/" + name + "=" + url.QueryEscape(value)
}

// broadcastMethod names the fan-out method. Empty means unrecorded, which never
// merges with a recorded method.
func broadcastMethod(c result.Cell) string {
	if c.BroadcastMethod == "" {
		return ""
	}
	label := "broadcast " + c.BroadcastMethod
	if c.BroadcastParallel {
		label += " (compress-once plus parallel fan-out)"
	}
	if f := broadcastFanout(c); f != "" {
		label += ", " + f + " application fan-out"
	}
	if c.BroadcastProbes > 0 {
		label += fmt.Sprintf(", %d echo probes", c.BroadcastProbes)
	}
	return label
}

// broadcastFanout names where subscriber writes run, with the worker queue bound
// for application workers
func broadcastFanout(c result.Cell) string {
	if c.BroadcastFanoutQueue > 0 {
		return fmt.Sprintf("%s (queue %d)", c.BroadcastFanout, c.BroadcastFanoutQueue)
	}
	return c.BroadcastFanout
}

// broadcastProbes is empty for cells recorded before fan-out and probes were
func broadcastProbes(c result.Cell) string {
	if c.BroadcastFanout == "" {
		return ""
	}
	return itoa(c.BroadcastProbes)
}

// broadcastAxis keeps a parallel fan-out facility in its own row and cohort, so
// it is compared only with its own adapter's other methods. Application fan-out
// and probes are separate axes, so serial and parallel cells never merge.
func broadcastAxis(c result.Cell) string {
	method := c.BroadcastMethod
	if c.BroadcastParallel {
		method += "+parallel-fanout"
	}
	axis := methodAxis("broadcast", method) + methodAxis("fanout", broadcastFanout(c))
	if c.BroadcastProbes > 0 {
		axis += methodAxis("probes", itoa(c.BroadcastProbes))
	}
	return axis
}

func echoAxis(c result.Cell) string {
	return methodAxis("echo", echoMethod(c))
}

func engineAxis(c result.Cell) string {
	return methodAxis("engine", engineMethod(c))
}

// Prototype runs put method selectors in the manifest or echo asymmetries.
// Old private Engine experiments could omit both, even when using direct Serve.
type archivedMethods struct {
	Settings   map[string]string   `json:"run_settings"`
	LoadClient string              `json:"load_client"`
	Plans      []archivedChurnPlan `json:"plans"`
}

func readArchivedMethods(dir string) archivedMethods {
	var m archivedMethods
	if data, err := os.ReadFile(filepath.Join(dir, "run.json")); err == nil {
		_ = json.Unmarshal(data, &m)
	}
	if len(m.Settings) == 0 {
		if env, ok := readEnvFile(filepath.Join(dir, "env.json")); ok {
			m.Settings = env.RunSettings
		}
	}
	return m
}

func (m archivedMethods) recover(c *result.Cell, asymmetry []string) {
	if result.EngineProvider(c.Lib) && c.Engine == nil && c.LegacyMethod == "" {
		var engine []string
		for _, name := range []string{"ADMISSION", "ACCEPTORS", "WORKERS", "SPIN"} {
			if value := m.Settings["MAWS_DIAG_"+name]; value != "" {
				engine = append(engine, strings.ToLower(name)+"="+value)
			}
		}
		if len(engine) > 0 {
			c.LegacyMethod = "prototype," + strings.Join(engine, ",")
		}
	}
	if c.Workload != "echo" || c.EchoClient != "" {
		return
	}
	if c.EchoLoadLibrary == "" {
		c.EchoLoadLibrary = m.LoadClient
	}
	var flags []string
	for name, value := range m.Settings {
		if flag, ok := strings.CutPrefix(name, "MAWS_DIAG_ECHO_"); ok && value != "" && value != "0" {
			flags = append(flags, strings.ToLower(flag)+"="+value)
		}
	}
	if len(flags) == 0 {
		for _, tag := range asymmetry {
			if detail, ok := strings.CutPrefix(tag, "diagnostic: "); ok {
				flags = append(flags, detail)
			}
		}
	}
	if len(flags) > 0 {
		sort.Strings(flags)
		c.EchoClient = "prototype," + strings.Join(flags, ",")
	}
}

func placementMethod(c result.Cell) string {
	p := c.Placement
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%s,server=%s,load=%s,procs=%d/%d", p.Policy, p.ServerCPUs, p.LoadCPUs, p.ServerGOMAXPROCS, p.LoadGOMAXPROCS)
}

func placementAxis(c result.Cell) string {
	return methodAxis("placement", placementMethod(c))
}

func placementLabel(c result.Cell) string {
	p := c.Placement
	if p == nil {
		return "placement not recorded"
	}
	return fmt.Sprintf("server cpus %s (GOMAXPROCS %d), load cpus %s (GOMAXPROCS %d)", p.ServerCPUs, p.ServerGOMAXPROCS, p.LoadCPUs, p.LoadGOMAXPROCS)
}

func keepAliveAxis(c result.Cell) string {
	return methodAxis("server_keepalive", c.ServerTCPKeepAlive)
}

func keepAliveLabel(c result.Cell) string {
	if c.ServerTCPKeepAlive == "" {
		return "server keepalive unrecorded"
	}
	return "server keepalive " + c.ServerTCPKeepAlive
}

func keepAliveMethod(c result.Cell) string {
	if c.ServerTCPKeepAlive == "" {
		return ""
	}
	return "server keepalive " + c.ServerTCPKeepAlive
}
