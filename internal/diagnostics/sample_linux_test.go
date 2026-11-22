//go:build linux

package diagnostics

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestClockTicksDecodeNativeAuxvWords(t *testing.T) {
	for _, width := range []int{4, 8} {
		data := make([]byte, width*6)
		put := func(index int, value uint64) {
			if width == 4 {
				binary.NativeEndian.PutUint32(data[index*width:], uint32(value))
			} else {
				binary.NativeEndian.PutUint64(data[index*width:], value)
			}
		}
		put(0, 6)
		put(1, 4096)
		put(2, 17)
		put(3, 250)
		if rate, ok := parseClockTicks(data, width); !ok || rate != 250 {
			t.Fatalf("auxv width %d = %d, %v", width, rate, ok)
		}
		if _, ok := parseClockTicks(data[:len(data)-1], width); ok {
			t.Fatal("truncated auxv accepted")
		}
		put(2, 0)
		if _, ok := parseClockTicks(data, width); ok {
			t.Fatal("missing clock rate replaced with a default")
		}
	}
}

func TestCounterTableAllowsNegativeUnselectedFields(t *testing.T) {
	data := []byte("Tcp: MaxConn RetransSegs InErrs\nTcp: -1 0 nope\n")
	values, failures := parseCounterTable(data, "Tcp", []string{"RetransSegs", "InErrs", "OutRsts"})
	if value, ok := values["RetransSegs"]; !ok || value != 0 {
		t.Fatalf("measured zero = %v", values)
	}
	if len(values) != 1 || len(failures) != 2 || failures[0].Status != "invalid" || failures[1].Status != "missing" {
		t.Fatalf("values/failures = %v/%+v", values, failures)
	}
	for _, data := range []string{"Tcp: RetransSegs\n", "Tcp: RetransSegs InErrs\nTcp: 0\n", "Udp: InDatagrams\nUdp: 0\n"} {
		values, failures := parseCounterTable([]byte(data), "Tcp", []string{"RetransSegs"})
		if len(values) != 0 || len(failures) != 1 {
			t.Fatalf("malformed table = %q: %v/%+v", data, values, failures)
		}
	}
}

func TestNetworkDropParsing(t *testing.T) {
	dropped, squeezed, err := parseSoftnet([]byte("ff 00000002 00000003\n00 00000004 00000005\n"))
	if err != nil || dropped != 6 || squeezed != 8 {
		t.Fatalf("softnet = %d, %d, %v", dropped, squeezed, err)
	}
	for _, data := range []string{"", "00 nope 00", "00 ffffffffffffffff 0\n00 1 0"} {
		if _, _, err := parseSoftnet([]byte(data)); err == nil {
			t.Fatalf("invalid softnet accepted: %q", data)
		}
	}
	dropped, err = parseLoopbackDropped([]byte("enp0: 0 0 0 9\n lo: 10 2 3 0 5 6 7 8\n"))
	if err != nil || dropped != 0 {
		t.Fatalf("loopback = %d, %v", dropped, err)
	}
	if _, err := parseLoopbackDropped([]byte("lo: 0 0 0 nope\n")); err == nil {
		t.Fatal("invalid loopback drop accepted")
	}
}

func TestSamplerTCPValidationCounters(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "net"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "net/netstat")
	data := "TcpExt: PAWSOldAck PAWSEstab TCPACKSkippedPAWS TCPACKSkippedSeq TCPChallengeACK\nTcpExt: 20 0 3 4 5\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewSampler()
	s.procRoot = root
	got := s.Sample(nil, false)
	for key, want := range map[string]uint64{"PAWSOldAck": 20, "PAWSEstab": 0, "TCPACKSkippedPAWS": 3, "TCPACKSkippedSeq": 4, "TCPChallengeACK": 5} {
		if value, ok := got.Host.Counters["TcpExt."+key]; !ok || value != want {
			t.Fatalf("%s = %d, present=%t, want %d", key, value, ok, want)
		}
	}
	if err := os.WriteFile(path, []byte("TcpExt: TCPKeepAlive\nTcpExt: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := s.Sample(nil, false)
	if _, ok := missing.Host.Counters["TcpExt.PAWSOldAck"]; ok {
		t.Fatal("unavailable PAWSOldAck was reported as measured")
	}
	for _, failure := range missing.Errors {
		if failure.Source == "TcpExt.PAWSOldAck" && failure.Status == "missing" {
			return
		}
	}
	t.Fatal("unavailable PAWSOldAck was not disclosed")
}

func TestProcessStatCommParentheses(t *testing.T) {
	stat, err := parseProcessStat([]byte(statFixture("worker ) ( name", 71)))
	if err != nil {
		t.Fatal(err)
	}
	if stat.start != 71 || stat.user != 12 || stat.system != 8 || stat.minor != 19 || stat.major != 3 || stat.threads != 6 || stat.rss != 11*uint64(os.Getpagesize()) {
		t.Fatalf("stat = %+v", stat)
	}
	for _, data := range []string{"42 no-parentheses", "42 (comm) S 0 0", strings.Replace(statFixture("comm", 71), " 71 ", " nope ", 1)} {
		if _, err := parseProcessStat([]byte(data)); err == nil {
			t.Fatalf("invalid process stat accepted: %q", data)
		}
	}
}

func TestSamplerKeepsIdentityAcrossExitAndPIDReuse(t *testing.T) {
	root := t.TempDir()
	writeProcessFixture(t, root, 71)
	s := NewSampler()
	s.procRoot = root
	processes := []Process{{Role: "serve", PID: 42}}
	first := s.Sample(processes, false)
	if len(first.Processes) != 1 || first.Processes[0].Status != "ok" || first.Processes[0].PIDStartTicks != 71 || first.Processes[0].FDCount != nil {
		t.Fatalf("first observation = %+v", first.Processes)
	}
	if err := os.Remove(filepath.Join(root, "42/stat")); err != nil {
		t.Fatal(err)
	}
	missing := s.Sample(processes, true)
	if missing.Processes[0].Status != "missing" || missing.Processes[0].PIDStartTicks != 71 || missing.Processes[0].UserTicks != nil {
		t.Fatalf("missing process = %+v", missing.Processes)
	}
	writeProcessFixture(t, root, 99)
	for range 2 {
		reused := s.Sample(processes, true).Processes[0]
		if reused.Status != "pid_reused" || reused.PIDStartTicks != 71 || reused.ObservedStartTicks == nil || *reused.ObservedStartTicks != 99 {
			t.Fatalf("reused process = %+v", reused)
		}
		if reused.UserTicks != nil || reused.RSSBytes != nil || reused.FDCount != nil {
			t.Fatalf("replacement process was attributed: %+v", reused)
		}
	}
}

func TestSamplerKeepsZeroStartTickAsIdentity(t *testing.T) {
	root := t.TempDir()
	writeProcessFixture(t, root, 0)
	s := NewSampler()
	s.procRoot = root
	processes := []Process{{Role: "serve", PID: 42}}
	if first := s.Sample(processes, false).Processes[0]; first.Status != "ok" || first.PIDStartTicks != 0 {
		t.Fatalf("first process = %+v", first)
	}
	writeProcessFixture(t, root, 1)
	if reused := s.Sample(processes, false).Processes[0]; reused.Status != "pid_reused" || reused.UserTicks != nil {
		t.Fatalf("zero identity forgotten = %+v", reused)
	}
}

func TestSamplerOptionalFDAndConntrackPresence(t *testing.T) {
	root := t.TempDir()
	writeProcessFixture(t, root, 71)
	conntrack := filepath.Join(root, "sys/net/netfilter/nf_conntrack_count")
	if err := os.MkdirAll(filepath.Dir(conntrack), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conntrack, []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewSampler()
	s.procRoot = root
	measured := s.Sample([]Process{{Role: "serve", PID: 42}}, true)
	p := measured.Processes[0]
	if p.Status != "ok" || p.FDCount == nil || *p.FDCount != 3 || p.SwapBytes == nil || *p.SwapBytes != 0 || p.RSSBytes == nil || *p.RSSBytes != 32*1024 {
		t.Fatalf("process = %+v", p)
	}
	if value, ok := measured.Host.Gauges["conntrack_count"]; !ok || value != 0 {
		t.Fatalf("conntrack zero = %v", measured.Host.Gauges)
	}
	if measured.CollectionNS <= 0 || measured.ElapsedNS < 0 || measured.Timestamp.Location().String() != "UTC" {
		t.Fatalf("sample time = %+v", measured)
	}
	encoded, err := json.Marshal(measured)
	if err != nil || !strings.Contains(string(encoded), `"swap_bytes":0`) {
		t.Fatalf("observed zero omitted: %s, %v", encoded, err)
	}
	if err := os.Remove(conntrack); err != nil {
		t.Fatal(err)
	}
	missing := s.Sample(nil, false)
	if _, ok := missing.Host.Gauges["conntrack_count"]; ok {
		t.Fatal("absent conntrack reported as zero")
	}
	found := false
	for _, failure := range missing.Errors {
		found = found || (failure.Source == "sys/net/netfilter/nf_conntrack_count" && failure.Status == "missing")
	}
	if !found {
		t.Fatalf("missing conntrack not explained: %+v", missing.Errors)
	}
}

func TestProcessStatusRejectsMalformedValues(t *testing.T) {
	for _, data := range []string{"VmRSS: bad kB\nVmSwap: 0 kB", "VmRSS: 3 MB\nVmSwap: 0 kB", "VmRSS: 18446744073709551615 kB\nVmSwap: 0 kB"} {
		values, failures := parseProcessStatus([]byte(data))
		if _, ok := values["VmRSS"]; ok || len(failures) != 1 || failures[0].Status != "invalid" {
			t.Fatalf("invalid rss = %v/%+v", values, failures)
		}
		if value, ok := values["VmSwap"]; !ok || value != 0 {
			t.Fatalf("valid zero swap = %v", values)
		}
	}
}

func TestSamplerCurrentProcess(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("proc is unavailable")
	}
	sample := NewSampler().Sample([]Process{{Role: "observer", PID: os.Getpid()}}, false)
	if len(sample.Processes) != 1 {
		t.Fatalf("process observations = %+v", sample.Processes)
	}
	p := sample.Processes[0]
	if p.Status != "ok" || p.UserTicks == nil || p.SystemTicks == nil || p.RSSBytes == nil || *p.RSSBytes == 0 || p.Threads == nil || *p.Threads == 0 {
		t.Fatalf("live process observation = %+v, errors = %+v", p, sample.Errors)
	}
	if p.FDCount != nil {
		t.Fatal("periodic sample enumerated fd")
	}
	if rate, ok := ClockTicksPerSecond(); ok && rate == 0 {
		t.Fatal("available clock rate is zero")
	}
}

func TestSamplerExitingProcessAvailability(t *testing.T) {
	for _, test := range []struct {
		name   string
		state  string
		flags  uint64
		status string
	}{
		{"exit_flag_running", "R", 4, "exiting"},
		{"exit_flag_sleeping", "S", 4, "exiting"},
		{"zombie", "Z", 0, "dead"},
		{"dead", "X", 0, "dead"},
		{"dead_legacy", "x", 0, "dead"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeProcessFixture(t, root, 71)
			if err := os.WriteFile(filepath.Join(root, "42/stat"), []byte(lifecycleStatFixture(test.state, test.flags, 0)), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "42/status"), []byte("State: "+test.state+"\nThreads: 2\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			s := NewSampler()
			s.procRoot = root
			sample := s.Sample([]Process{{Role: "load", PID: 42}}, false)
			p := sample.Processes[0]
			if !p.Exiting || p.Status != test.status || p.KernelState != test.state || p.KernelFlags == nil || *p.KernelFlags != test.flags {
				t.Fatalf("exit evidence = %+v", p)
			}
			if p.RSSBytes != nil || p.SwapBytes != nil || p.UserTicks == nil || p.PIDStartTicks != 71 {
				t.Fatalf("process availability = %+v", p)
			}
			for _, source := range []string{"load.VmRSS", "load.VmSwap"} {
				found := false
				for _, failure := range sample.Errors {
					found = found || (failure.Source == source && failure.Status == "missing")
				}
				if !found {
					t.Fatalf("missing field error %s suppressed: %+v", source, sample.Errors)
				}
			}
		})
	}
}

func TestSamplerLiveMissingMemoryIsNotExitEvidence(t *testing.T) {
	root := t.TempDir()
	writeProcessFixture(t, root, 71)
	if err := os.WriteFile(filepath.Join(root, "42/stat"), []byte(lifecycleStatFixture("S", 0, 0)), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewSampler()
	s.procRoot = root
	processes := []Process{{Role: "load", PID: 42}}
	if err := os.WriteFile(filepath.Join(root, "42/status"), []byte("VmRSS: 0 kB\nVmSwap: 0 kB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := s.Sample(processes, false).Processes[0]
	if p.Exiting || p.Status != "ok" || p.RSSBytes == nil || *p.RSSBytes != 0 || p.SwapBytes == nil || *p.SwapBytes != 0 {
		t.Fatalf("live measured zeros = %+v", p)
	}
	if err := os.WriteFile(filepath.Join(root, "42/status"), []byte("State: S\nThreads: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sample := s.Sample(processes, false)
	p = sample.Processes[0]
	if p.Exiting || p.Status != "ok" {
		t.Fatalf("missing memory treated as exit: %+v", p)
	}
	missing := 0
	for _, failure := range sample.Errors {
		if failure.Source == "load.VmRSS" || failure.Source == "load.VmSwap" {
			missing++
		}
	}
	if missing != 2 {
		t.Fatalf("live missing fields lost: %+v", sample.Errors)
	}
}

func TestSamplerPIDReuseDoesNotCarryExitProof(t *testing.T) {
	root := t.TempDir()
	writeProcessFixture(t, root, 71)
	s := NewSampler()
	s.procRoot = root
	processes := []Process{{Role: "load", PID: 42}}
	if first := s.Sample(processes, false).Processes[0]; first.Status != "ok" {
		t.Fatalf("first observation = %+v", first)
	}
	replacement := strings.Replace(lifecycleStatFixture("Z", 4, 0), " 71 ", " 99 ", 1)
	if err := os.WriteFile(filepath.Join(root, "42/stat"), []byte(replacement), 0o600); err != nil {
		t.Fatal(err)
	}
	p := s.Sample(processes, false).Processes[0]
	if p.Status != "pid_reused" || p.Exiting || p.KernelState != "" || p.KernelFlags != nil || p.RSSBytes != nil {
		t.Fatalf("replacement exit proof attributed to child = %+v", p)
	}
}

func TestSamplerUnreapedExit(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestDiagnosticsExitHelper$")
	cmd.Env = append(os.Environ(), "MAWS_DIAGNOSTICS_EXIT_HELPER=1", "GORACE=atexit_sleep_ms=0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	dir := filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid))
	deadline := time.Now().Add(5 * time.Second)
	for {
		stat, err := readProcessStat(dir)
		if err == nil && stat.state == 'Z' {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper did not become unreaped zombie: stat = %+v, err = %v", stat, err)
		}
		time.Sleep(time.Millisecond)
	}
	sample := NewSampler().Sample([]Process{{Role: "load", PID: cmd.Process.Pid}}, false)
	p := sample.Processes[0]
	if p.Status != "dead" || !p.Exiting || p.KernelState != "Z" || p.KernelFlags == nil || *p.KernelFlags&processFlagExiting == 0 {
		t.Fatalf("unreaped helper = %+v, errors = %+v", p, sample.Errors)
	}
	if p.RSSBytes != nil || p.SwapBytes != nil || p.UserTicks == nil {
		t.Fatalf("unavailable zombie memory = %+v", p)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper did not exit normally: %v", err)
	}
}

func TestDiagnosticsExitHelper(t *testing.T) {
	if os.Getenv("MAWS_DIAGNOSTICS_EXIT_HELPER") != "1" {
		return
	}
	os.Exit(0)
}

func lifecycleStatFixture(state string, flags, rss uint64) string {
	data := statFixture("comm", 71)
	end := strings.LastIndexByte(data, ')')
	fields := strings.Fields(data[end+1:])
	fields[0], fields[6], fields[21] = state, strconv.FormatUint(flags, 10), strconv.FormatUint(rss, 10)
	return data[:end+1] + " " + strings.Join(fields, " ") + "\n"
}

func statFixture(comm string, start uint64) string {
	fields := make([]string, 22)
	for i := range fields {
		fields[i] = "0"
	}
	fields[0], fields[7], fields[9] = "S", "19", "3"
	fields[11], fields[12], fields[17] = "12", "8", "6"
	fields[19], fields[21] = strconv.FormatUint(start, 10), "11"
	return "42 (" + comm + ") " + strings.Join(fields, " ") + "\n"
}

func writeProcessFixture(t *testing.T, root string, start uint64) {
	t.Helper()
	dir := filepath.Join(root, "42")
	if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(statFixture("comm ) (", start)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "status"), []byte("VmRSS: 32 kB\nVmSwap: 0 kB\nThreads: 6\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := os.WriteFile(filepath.Join(dir, "fd", fmt.Sprint(i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParseCPUTicks(t *testing.T) {
	data := "cpu  10 1 20 300 4 5 6 0 0 0\ncpu0 5 0 10 150 2 2 3 0 0 0\ncpu1 5 1 10 150 2 3 3 0 0 0\nintr 1 2\nsoftirq 9 9\n"
	ticks, err := parseCPUTicks([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(ticks) != 3 || ticks["cpu"][6] != 6 || ticks["cpu1"][1] != 1 || len(ticks["cpu0"]) != len(CPUTickFields) {
		t.Fatalf("ticks = %v", ticks)
	}
	for _, bad := range []string{"cpu0 1 2 3\n", "cpu0 1 2 3 4 5 6 7\n", "intr 1\n", "cpu 1 2 3 4 5 x 7 8\n"} {
		if _, err := parseCPUTicks([]byte(bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
