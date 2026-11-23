package main

import (
	"cmp"
	"flag"
	"fmt"
	"strconv"

	"github.com/null-enjoyer/maws-bench/internal/result"
	"github.com/null-enjoyer/maws-bench/internal/srv"
)

// methodSpec is the operator spelling shared by flags and preset YAML.
type methodSpec struct {
	Admission string `yaml:"engine-admission,omitempty"`
	Acceptors string `yaml:"engine-acceptors,omitempty"`
	Workers   string `yaml:"engine-workers,omitempty"`
	Spin      string `yaml:"engine-spin,omitempty"`
	Churn     string `yaml:"churn-timing,omitempty"`
	Echo      string `yaml:"echo-client,omitempty"`
	KeepAlive string `yaml:"server-keepalive,omitempty"`
	Broadcast string `yaml:"broadcast-method,omitempty"`
	Fanout    string `yaml:"broadcast-fanout,omitempty"`
	Probes    string `yaml:"broadcast-probes,omitempty"`
}

func (s *methodSpec) engineFlags(fs *flag.FlagSet) {
	fs.StringVar(&s.Admission, "engine-admission", "", "Engine admission: http (default) or direct")
	fs.StringVar(&s.Acceptors, "engine-acceptors", "", "Engine listeners: default (one ordinary listener) or positive count with SO_REUSEPORT")
	fs.StringVar(&s.Workers, "engine-workers", "", "Engine worker count: auto (server runtime.NumCPU) or positive count")
	fs.StringVar(&s.Spin, "engine-spin", "", "Engine poll spinning: default (the linked maws default), disabled or a positive cycle count")
}

func (s *methodSpec) serverFlags(fs *flag.FlagSet) {
	fs.StringVar(&s.KeepAlive, "server-keepalive", "", "server TCP keepalive for accepted non-idle sockets: adapter-default (default; Go's 15 s listener default, fib native off), disabled or enabled-15s")
}

func (s *methodSpec) broadcastFlag(fs *flag.FlagSet) {
	fs.StringVar(&s.Broadcast, "broadcast-method", "", "broadcast fan-out: write-message (default; WriteMessage per subscriber) or prepared (the adapter's prepared or broadcaster facility; adapters without one skip)")
	fs.StringVar(&s.Fanout, "broadcast-fanout", "", "broadcast write placement: serial (default; every subscriber in the publisher's handler) or parallel-N (N persistent application workers over disjoint recipient groups; adapters without it skip)")
}

func (s *methodSpec) broadcastProbeFlag(fs *flag.FlagSet) {
	fs.StringVar(&s.Probes, "broadcast-probes", "", "non-subscriber echo probe connections timed during broadcast (default 0; adapters without the probe echo skip)")
}

func (s *methodSpec) echoFlag(fs *flag.FlagSet) {
	fs.StringVar(&s.Echo, "echo-client", "", "echo method: baseline (default) or small-buffered for raw Gorilla messages up to 1 KiB")
}

func (s *methodSpec) churnFlag(fs *flag.FlagSet) {
	fs.StringVar(&s.Churn, "churn-timing", "", "churn clock: admission-window (default) or ready-workers (prepared workers, resource interval includes drain)")
}

type benchmarkMethod struct {
	keepAlive string
	churn     string
	engine    result.EngineMethod
	echo      string
	broadcast string
	fanout    string
	probes    int
}

func resolveMethod(flags, preset methodSpec) (benchmarkMethod, error) {
	var m benchmarkMethod
	m.engine.Admission = cmp.Or(flags.Admission, preset.Admission, "http")
	if !m.engine.ValidAdmission() {
		return m, fmt.Errorf("--engine-admission %q invalid (want http or direct)", m.engine.Admission)
	}
	m.engine.Spin = cmp.Or(flags.Spin, preset.Spin, "default")
	if _, err := m.engine.SpinOption(); err != nil {
		return m, fmt.Errorf("--engine-spin %q invalid (want default, disabled or a positive count)", m.engine.Spin)
	}
	var err error
	if m.engine.Acceptors, err = methodCount("engine-acceptors", firstNonEmpty(flags.Acceptors, preset.Acceptors), "default"); err != nil {
		return m, err
	}
	if m.engine.Workers, err = methodCount("engine-workers", firstNonEmpty(flags.Workers, preset.Workers), "auto"); err != nil {
		return m, err
	}
	m.echo = cmp.Or(flags.Echo, preset.Echo, result.EchoBaseline)
	if m.echo != result.EchoBaseline && m.echo != result.EchoSmallBuffered {
		return m, fmt.Errorf("--echo-client %q invalid (want baseline or small-buffered)", m.echo)
	}
	m.keepAlive = cmp.Or(flags.KeepAlive, preset.KeepAlive, result.KeepAliveAdapterDefault)
	if !result.ValidServerKeepAlive(m.keepAlive) {
		return m, fmt.Errorf("--server-keepalive %q invalid (want adapter-default, disabled or enabled-15s)", m.keepAlive)
	}
	m.broadcast = cmp.Or(flags.Broadcast, preset.Broadcast, result.BroadcastWriteMessage)
	if m.broadcast != result.BroadcastWriteMessage && m.broadcast != result.BroadcastPrepared {
		return m, fmt.Errorf("--broadcast-method %q invalid (want write-message or prepared)", m.broadcast)
	}
	m.fanout = cmp.Or(flags.Fanout, preset.Fanout, result.BroadcastFanoutSerial)
	if _, err := result.BroadcastFanoutWorkers(m.fanout); err != nil {
		return m, fmt.Errorf("--broadcast-fanout: %w", err)
	}
	if probes := cmp.Or(flags.Probes, preset.Probes, "0"); probes != "0" {
		n, err := strconv.Atoi(probes)
		if err != nil || n < 0 || n > result.MaxBroadcastProbes {
			return m, fmt.Errorf("--broadcast-probes %q invalid (want 0 to %d)", probes, result.MaxBroadcastProbes)
		}
		m.probes = n
	}
	m.churn = cmp.Or(flags.Churn, preset.Churn, result.ChurnAdmissionWindow)
	if m.churn != result.ChurnAdmissionWindow && m.churn != result.ChurnReadyWorkers {
		return m, fmt.Errorf("--churn-timing %q invalid (want admission-window or ready-workers)", m.churn)
	}
	return m, nil
}

func methodCount(flagName, value, defaultValue string) (int, error) {
	if value == "" || value == defaultValue {
		return 0, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("--%s %q invalid (want %s or a positive count)", flagName, value, defaultValue)
	}
	return n, nil
}

func countSetting(n int, defaultValue string) string {
	if n == 0 {
		return defaultValue
	}
	return strconv.Itoa(n)
}

func (m benchmarkMethod) settings() map[string]string {
	return map[string]string{
		"engine-admission": m.engine.Admission,
		"engine-acceptors": countSetting(m.engine.Acceptors, "default"),
		"engine-workers":   countSetting(m.engine.Workers, "auto"),
		"engine-spin":      m.engine.Spin,
		"echo-client":      m.echo,
		"churn-timing":     m.churn,
		"server-keepalive": m.keepAlive,
		"broadcast-method": m.broadcast,
		"broadcast-fanout": m.fanout,
		"broadcast-probes": strconv.Itoa(m.probes),
	}
}

// resolveSpinBudget records what the linked maws resolves the spin option to, so
// "default" stays distinguishable across core revisions
func (m *benchmarkMethod) resolveSpinBudget() error {
	option, err := m.engine.SpinOption()
	if err != nil {
		return err
	}
	m.engine.SpinBudget, err = srv.EngineSpinBudget(option)
	return err
}

func (m benchmarkMethod) apply(c *result.Cell, loadClient string) error {
	if result.EngineProvider(c.Lib) {
		c.Engine = &m.engine
	}
	if c.Workload == "idle" {
		if m.keepAlive != result.KeepAliveAdapterDefault && m.keepAlive != result.KeepAliveDisabled {
			return fmt.Errorf("--server-keepalive %s: idle keeps keepalive disabled on both endpoints", m.keepAlive)
		}
	} else {
		c.ServerTCPKeepAlive = m.keepAlive
	}
	if c.Workload == "broadcast" {
		c.BroadcastMethod = m.broadcast
		c.BroadcastFanout = m.fanout
		if workers, _ := result.BroadcastFanoutWorkers(m.fanout); workers > 0 {
			c.BroadcastFanoutQueue = result.BroadcastFanoutQueueDepth
		}
		c.BroadcastProbes = m.probes
		if a, err := srv.Get(c.Lib); err == nil && m.broadcast == result.BroadcastPrepared {
			c.BroadcastFacility = a.Caps().PreparedBroadcast
			c.BroadcastParallel = a.Caps().PreparedParallel
		}
	}
	return m.applyEcho(c, loadClient)
}

func (m benchmarkMethod) applyEcho(c *result.Cell, loadClient string) error {
	if c.Workload == "echo" {
		c.EchoClient = result.EffectiveEchoClient(m.echo, c.Size, c.Compress)
		c.EchoLoadLibrary = loadClient
		if c.EchoClient == result.EchoSmallBuffered && loadClient != "gorilla" {
			return fmt.Errorf("--echo-client small-buffered requires --load-client gorilla")
		}
	}
	return nil
}

func engineArgs(e *result.EngineMethod) []string {
	if e == nil {
		return nil
	}
	return []string{"--engine-admission", e.Admission, "--engine-acceptors", countSetting(e.Acceptors, "default"),
		"--engine-workers", countSetting(e.Workers, "auto"), "--engine-spin", e.Spin}
}

func validateLoadClient(name string) error {
	if name != "gorilla" && name != "maws" {
		return fmt.Errorf("--load-client %q invalid (want gorilla or maws)", name)
	}
	return nil
}
