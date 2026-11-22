//go:build linux

package diagnostics

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/null-enjoyer/maws-bench/internal/cpuset"
)

const (
	maxProcBytes = 1024 * 1024
	maxProcesses = 8
	// PF_EXITING from Linux include/linux/sched.h
	processFlagExiting = 0x00000004
)

var tcpExtCounters = []string{
	"ListenOverflows", "ListenDrops", "TCPSynRetrans", "TCPTimeouts",
	"TCPAbortOnTimeout", "TCPKeepAlive", "TCPBacklogDrop", "TCPReqQFullDrop",
	"TCPReqQFullDoCookies", "TCPTimeWaitOverflow", "TCPAbortOnMemory",
	"PAWSOldAck", "PAWSEstab", "TCPACKSkippedPAWS", "TCPACKSkippedSeq", "TCPChallengeACK",
}

var tcpCounters = []string{
	"RetransSegs", "ActiveOpens", "PassiveOpens", "AttemptFails",
	"EstabResets", "InErrs", "OutRsts",
}

var clockRate = sync.OnceValues(func() (uint64, bool) {
	data, err := readProcFile("/proc/self/auxv")
	if err != nil {
		return 0, false
	}
	return parseClockTicks(data, strconv.IntSize/8)
})

// ClockTicksPerSecond returns Linux's CPU tick rate when auxv exposes it
func ClockTicksPerSecond() (uint64, bool) {
	return clockRate()
}

func parseClockTicks(data []byte, wordBytes int) (uint64, bool) {
	if (wordBytes != 4 && wordBytes != 8) || len(data)%(wordBytes*2) != 0 {
		return 0, false
	}
	word := func(data []byte) uint64 {
		if wordBytes == 4 {
			return uint64(binary.NativeEndian.Uint32(data))
		}
		return binary.NativeEndian.Uint64(data)
	}
	for offset := 0; offset < len(data); offset += wordBytes * 2 {
		key := word(data[offset : offset+wordBytes])
		if key == 0 {
			return 0, false
		}
		if key == 17 {
			value := word(data[offset+wordBytes : offset+wordBytes*2])
			return value, value != 0
		}
	}
	return 0, false
}

// Sample reads host counters and child metrics without contacting the server
func (s *Sampler) Sample(processes []Process, includeFD bool) Sample {
	started := time.Now()
	out := Sample{Timestamp: started.UTC(), ElapsedNS: started.Sub(s.started).Nanoseconds()}
	out.Host = HostSample{Counters: make(map[string]uint64), Gauges: make(map[string]uint64)}
	s.readHost(&out)
	if len(processes) > maxProcesses {
		out.Errors = append(out.Errors, ReadError{Source: "processes", Status: "invalid", Error: "more than eight processes requested"})
		processes = processes[:maxProcesses]
	}
	out.Processes = make([]ProcessSample, 0, len(processes))
	identities := make(map[string]processIdentity, len(processes))
	for _, process := range processes {
		if len(process.Role) > 64 || process.PID <= 0 {
			out.Errors = append(out.Errors, ReadError{Source: "processes", Status: "invalid", Error: "invalid process role or pid"})
			continue
		}
		observed, identity := s.readProcess(process, includeFD, &out.Errors)
		out.Processes = append(out.Processes, observed)
		if identity.known {
			identities[process.Role] = identity
		}
	}
	s.identities = identities
	out.CollectionNS = time.Since(started).Nanoseconds()
	return out
}

func (s *Sampler) readHost(out *Sample) {
	for _, table := range []struct {
		path  string
		group string
		names []string
	}{
		{"net/netstat", "TcpExt", tcpExtCounters},
		{"net/snmp", "Tcp", tcpCounters},
	} {
		data, err := readProcFile(filepath.Join(s.procRoot, table.path))
		if err != nil {
			out.Errors = append(out.Errors, readError(table.path, err))
			continue
		}
		values, failures := parseCounterTable(data, table.group, table.names)
		for name, value := range values {
			out.Host.Counters[table.group+"."+name] = value
		}
		out.Errors = append(out.Errors, failures...)
	}
	if data, err := readProcFile(filepath.Join(s.procRoot, "stat")); err != nil {
		out.Errors = append(out.Errors, readError("stat", err))
	} else if ticks, err := parseCPUTicks(data); err != nil {
		out.Errors = append(out.Errors, readError("stat", err))
	} else {
		out.Host.CPUTicks = ticks
	}
	if data, err := readProcFile(filepath.Join(s.procRoot, "net/dev")); err != nil {
		out.Errors = append(out.Errors, readError("net/dev", err))
	} else if value, err := parseLoopbackDropped(data); err != nil {
		out.Errors = append(out.Errors, readError("lo.rx_dropped", err))
	} else {
		out.Host.Counters["lo.rx_dropped"] = value
	}
	if data, err := readProcFile(filepath.Join(s.procRoot, "net/softnet_stat")); err != nil {
		out.Errors = append(out.Errors, readError("net/softnet_stat", err))
	} else if dropped, squeezed, err := parseSoftnet(data); err != nil {
		out.Errors = append(out.Errors, readError("net/softnet_stat", err))
	} else {
		out.Host.Counters["softnet.dropped"] = dropped
		out.Host.Counters["softnet.time_squeeze"] = squeezed
	}
	const conntrack = "sys/net/netfilter/nf_conntrack_count"
	if data, err := readProcFile(filepath.Join(s.procRoot, conntrack)); err != nil {
		out.Errors = append(out.Errors, readError(conntrack, err))
	} else if value, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err != nil {
		out.Errors = append(out.Errors, readError(conntrack, err))
	} else {
		out.Host.Gauges["conntrack_count"] = value
	}
}

func parseCounterTable(data []byte, group string, names []string) (map[string]uint64, []ReadError) {
	values := make(map[string]uint64, len(names))
	lines := bytes.Split(bytes.TrimSpace(data), []byte{'\n'})
	for i, line := range lines {
		header := strings.Fields(string(line))
		if len(header) == 0 || header[0] != group+":" {
			continue
		}
		if i+1 >= len(lines) {
			return values, []ReadError{{Source: group, Status: "invalid", Error: "counter table has no values"}}
		}
		fields := strings.Fields(string(lines[i+1]))
		if len(fields) != len(header) || fields[0] != header[0] {
			return values, []ReadError{{Source: group, Status: "invalid", Error: "counter header and values differ"}}
		}
		positions := make(map[string]int, len(header)-1)
		for index, name := range header[1:] {
			positions[name] = index + 1
		}
		var failures []ReadError
		for _, name := range names {
			index, ok := positions[name]
			if !ok {
				failures = append(failures, ReadError{Source: group + "." + name, Status: "missing", Error: "counter unavailable"})
				continue
			}
			value, err := strconv.ParseUint(fields[index], 10, 64)
			if err != nil {
				failures = append(failures, readError(group+"."+name, err))
				continue
			}
			values[name] = value
		}
		return values, failures
	}
	return values, []ReadError{{Source: group, Status: "missing", Error: "counter table unavailable"}}
}

func parseCPUTicks(data []byte) (map[string][]uint64, error) {
	out := make(map[string][]uint64)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "cpu") {
			continue
		}
		if len(fields) < 1+len(CPUTickFields) {
			return nil, fmt.Errorf("short %s line", fields[0])
		}
		values := make([]uint64, len(CPUTickFields))
		for i := range values {
			value, err := strconv.ParseUint(fields[1+i], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%s field %d: %w", fields[0], i+1, err)
			}
			values[i] = value
		}
		out[fields[0]] = values
	}
	if _, ok := out["cpu"]; !ok {
		return nil, errors.New("aggregate cpu line missing")
	}
	return out, nil
}

// KernelCPUAccounting reports CPU time accounting options from /proc/config.gz.
// With CONFIG_IRQ_TIME_ACCOUNTING=y process CPU excludes softirq and hardirq time.
func KernelCPUAccounting() map[string]string {
	out := map[string]string{}
	f, err := os.Open("/proc/config.gz")
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	data, err := io.ReadAll(io.LimitReader(z, 16<<20))
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	for _, name := range []string{"CONFIG_IRQ_TIME_ACCOUNTING", "CONFIG_VIRT_CPU_ACCOUNTING_GEN", "CONFIG_TICK_CPU_ACCOUNTING"} {
		out[name] = "not set"
		for _, line := range strings.Split(string(data), "\n") {
			if value, ok := strings.CutPrefix(line, name+"="); ok {
				out[name] = value
			}
		}
	}
	return out
}

func parseLoopbackDropped(data []byte) (uint64, error) {
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		name, rest, found := strings.Cut(string(line), ":")
		if !found || strings.TrimSpace(name) != "lo" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 4 {
			return 0, errors.New("short loopback counters")
		}
		return strconv.ParseUint(fields[3], 10, 64)
	}
	return 0, os.ErrNotExist
}

func parseSoftnet(data []byte) (dropped, squeezed uint64, err error) {
	lines := bytes.Split(bytes.TrimSpace(data), []byte{'\n'})
	for _, line := range lines {
		fields := strings.Fields(string(line))
		if len(fields) < 3 {
			return 0, 0, errors.New("short softnet counters")
		}
		drop, err := strconv.ParseUint(fields[1], 16, 64)
		if err != nil {
			return 0, 0, err
		}
		squeeze, err := strconv.ParseUint(fields[2], 16, 64)
		if err != nil {
			return 0, 0, err
		}
		if math.MaxUint64-dropped < drop || math.MaxUint64-squeezed < squeeze {
			return 0, 0, errors.New("softnet counters overflow")
		}
		dropped += drop
		squeezed += squeeze
	}
	return dropped, squeezed, nil
}

type processStat struct {
	state                                           byte
	flags                                           uint64
	start, user, system, minor, major, threads, rss uint64
}

func parseProcessStat(data []byte) (processStat, error) {
	var stat processStat
	end := bytes.LastIndexByte(data, ')')
	if end < 0 || bytes.IndexByte(data[:end], '(') < 0 {
		return stat, errors.New("invalid process stat comm")
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 22 {
		return stat, errors.New("short process stat")
	}
	if len(fields[0]) != 1 {
		return stat, errors.New("invalid process state")
	}
	stat.state = fields[0][0]
	for _, field := range []struct {
		index int
		value *uint64
	}{
		{6, &stat.flags}, {7, &stat.minor}, {9, &stat.major}, {11, &stat.user}, {12, &stat.system},
		{17, &stat.threads}, {19, &stat.start}, {21, &stat.rss},
	} {
		value, err := strconv.ParseUint(fields[field.index], 10, 64)
		if err != nil {
			return processStat{}, fmt.Errorf("process stat field %d: %w", field.index+3, err)
		}
		*field.value = value
	}
	if stat.rss > math.MaxUint64/uint64(os.Getpagesize()) {
		return processStat{}, errors.New("process rss overflows bytes")
	}
	stat.rss *= uint64(os.Getpagesize())
	return stat, nil
}

func (s *Sampler) readProcess(process Process, includeFD bool, failures *[]ReadError) (ProcessSample, processIdentity) {
	out := ProcessSample{Role: process.Role, PID: process.PID, Status: "ok"}
	anchor := s.identities[process.Role]
	if anchor.pid != process.PID {
		anchor = processIdentity{pid: process.PID}
	}
	dir := filepath.Join(s.procRoot, strconv.Itoa(process.PID))
	stat, err := readProcessStat(dir)
	if err != nil {
		failure := readError(process.Role+".stat", err)
		out.Status = failure.Status
		out.PIDStartTicks = anchor.start
		*failures = append(*failures, failure)
		return out, anchor
	}
	if !anchor.known {
		anchor.start = stat.start
		anchor.known = true
	}
	out.PIDStartTicks = anchor.start
	if stat.start != anchor.start {
		out.Status = "pid_reused"
		out.ObservedStartTicks = &stat.start
		return out, anchor
	}
	out.UserTicks, out.SystemTicks = &stat.user, &stat.system
	out.MinorFaults, out.MajorFaults = &stat.minor, &stat.major
	out.Threads, out.RSSBytes = &stat.threads, &stat.rss
	setProcessState(&out, stat)
	rssFromStatus := false
	if data, err := readProcFile(filepath.Join(dir, "status")); err != nil {
		*failures = append(*failures, readError(process.Role+".status", err))
	} else {
		out.AllowedCPUs = cpuset.FromStatus(data)
		status, errs := parseProcessStatus(data)
		if value, ok := status["VmRSS"]; ok {
			out.RSSBytes = &value
			rssFromStatus = true
		}
		if value, ok := status["VmSwap"]; ok {
			out.SwapBytes = &value
		}
		for _, failure := range errs {
			failure.Source = process.Role + "." + failure.Source
			*failures = append(*failures, failure)
		}
	}
	if includeFD {
		if count, err := countFD(filepath.Join(dir, "fd")); err != nil {
			*failures = append(*failures, readError(process.Role+".fd", err))
		} else {
			out.FDCount = &count
		}
	}
	verified, err := readProcessStat(dir)
	if err != nil || verified.start != anchor.start {
		out = ProcessSample{Role: process.Role, PID: process.PID, PIDStartTicks: anchor.start}
		if err != nil {
			failure := readError(process.Role+".stat_verify", err)
			out.Status = failure.Status
			*failures = append(*failures, failure)
		} else {
			out.Status = "pid_reused"
			out.ObservedStartTicks = &verified.start
		}
	} else {
		setProcessState(&out, verified)
		if out.Exiting && !rssFromStatus {
			out.RSSBytes = nil
		}
	}
	return out, anchor
}

func setProcessState(out *ProcessSample, stat processStat) {
	out.Status = "ok"
	out.KernelState = string(stat.state)
	out.KernelFlags = &stat.flags
	out.Exiting = stat.flags&processFlagExiting != 0
	switch stat.state {
	case 'Z', 'X', 'x':
		out.Status = "dead"
		out.Exiting = true
	default:
		if out.Exiting {
			out.Status = "exiting"
		}
	}
}

func readProcessStat(dir string) (processStat, error) {
	data, err := readProcFile(filepath.Join(dir, "stat"))
	if err != nil {
		return processStat{}, err
	}
	return parseProcessStat(data)
}

func parseProcessStatus(data []byte) (map[string]uint64, []ReadError) {
	values := make(map[string]uint64, 2)
	var failures []ReadError
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		fields := strings.Fields(string(line))
		if len(fields) == 0 || (fields[0] != "VmRSS:" && fields[0] != "VmSwap:") {
			continue
		}
		name := strings.TrimSuffix(fields[0], ":")
		if len(fields) != 3 || fields[2] != "kB" {
			failures = append(failures, ReadError{Source: name, Status: "invalid", Error: "invalid memory field"})
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || value > math.MaxUint64/1024 {
			failures = append(failures, ReadError{Source: name, Status: "invalid", Error: "invalid memory value"})
			continue
		}
		values[name] = value * 1024
	}
	for _, name := range []string{"VmRSS", "VmSwap"} {
		if _, ok := values[name]; !ok {
			found := false
			for _, failure := range failures {
				found = found || failure.Source == name
			}
			if !found {
				failures = append(failures, ReadError{Source: name, Status: "missing", Error: "memory field unavailable"})
			}
		}
	}
	return values, failures
}

func countFD(path string) (uint64, error) {
	dir, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = dir.Close() }()
	var count uint64
	for {
		entries, err := dir.Readdirnames(256)
		count += uint64(len(entries))
		if errors.Is(err, io.EOF) {
			return count, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

func readProcFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxProcBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxProcBytes {
		return nil, errors.New("proc file exceeds read limit")
	}
	return data, nil
}

func readError(source string, err error) ReadError {
	status := "invalid"
	if errors.Is(err, os.ErrNotExist) {
		status = "missing"
	} else if errors.Is(err, os.ErrPermission) {
		status = "unreadable"
	} else {
		var pathError *os.PathError
		if errors.As(err, &pathError) {
			status = "unreadable"
		}
	}
	message := err.Error()
	if len(message) > 256 {
		message = message[:256]
	}
	return ReadError{Source: source, Status: status, Error: message}
}
