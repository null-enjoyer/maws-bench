//go:build linux

package cpuset

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Allowed returns the calling process leader's permitted CPUs
func Allowed() (string, error) {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return "", err
	}
	cpus, err := Parse(FromStatus(data))
	return Format(cpus), err
}

// Discover partitions online permitted physical cores into disjoint roles
func Discover() Placement {
	allowed, err := Allowed()
	if err != nil {
		return Placement{Policy: "unavailable", Unavailable: err.Error()}
	}
	return discover("/sys/devices/system/cpu", allowed)
}

func discover(root, allowedList string) Placement {
	p := Placement{Policy: "physical-cores-v1", Allowed: allowedList}
	fail := func(err error) Placement {
		p.Policy, p.Unavailable = "unavailable", err.Error()
		return p
	}
	allowed, err := Parse(allowedList)
	if err != nil {
		return fail(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "online"))
	if err != nil {
		return fail(err)
	}
	online, err := Parse(string(data))
	if err != nil {
		return fail(err)
	}
	groups := make(map[string][]int)
	siblingGroups := make(map[int]string)
	var keys []string
	for _, cpu := range allowed {
		if !slices.Contains(online, cpu) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, "cpu"+strconv.Itoa(cpu), "topology/thread_siblings_list"))
		if err != nil {
			return fail(err)
		}
		siblings, err := Parse(string(data))
		if err != nil {
			return fail(err)
		}
		if !slices.Contains(siblings, cpu) {
			return fail(fmt.Errorf("CPU %d missing from its sibling group", cpu))
		}
		key := Format(siblings)
		for _, sibling := range siblings {
			if previous, exists := siblingGroups[sibling]; exists && previous != key {
				return fail(fmt.Errorf("inconsistent sibling topology for CPU %d", sibling))
			}
			siblingGroups[sibling] = key
		}
		if _, exists := groups[key]; !exists {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], cpu)
	}
	p.PhysicalCores = len(keys)
	if len(keys) < 2 {
		return fail(fmt.Errorf("fewer than two available physical cores"))
	}
	var serve, load []int
	for i, key := range keys {
		if i < len(keys)/2 {
			serve = append(serve, groups[key]...)
		} else {
			load = append(load, groups[key]...)
		}
	}
	slices.Sort(serve)
	slices.Sort(load)
	p.Serve, p.Load = Format(serve), Format(load)
	return p
}

// Explicit validates disjoint server and load CPU lists made of whole online
// physical cores and returns them in canonical form. The caller's own affinity
// does not constrain them, so the orchestrator may run elsewhere.
func Explicit(server, load string) (string, string, error) {
	return explicit("/sys/devices/system/cpu", cgroupCPUs(), server, load)
}

// cgroupCPUs returns this process's cgroup v2 effective cpuset, empty when unknown
func cgroupCPUs() string {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if path, found := strings.CutPrefix(line, "0::"); found {
			for dir := filepath.Join("/sys/fs/cgroup", path); ; dir = filepath.Dir(dir) {
				if cpus, err := os.ReadFile(filepath.Join(dir, "cpuset.cpus.effective")); err == nil {
					return strings.TrimSpace(string(cpus))
				}
				if dir == "/sys/fs/cgroup" || dir == "/" {
					return ""
				}
			}
		}
	}
	return ""
}

func explicit(root, cgroupList, serverList, loadList string) (string, string, error) {
	var permitted []int
	if cgroupList != "" {
		var err error
		if permitted, err = Parse(cgroupList); err != nil {
			return "", "", fmt.Errorf("cgroup cpuset: %w", err)
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "online"))
	if err != nil {
		return "", "", err
	}
	online, err := Parse(string(data))
	if err != nil {
		return "", "", err
	}
	check := func(role, list string) ([]int, error) {
		cpus, err := Parse(list)
		if err != nil {
			return nil, fmt.Errorf("%s CPUs: %w", role, err)
		}
		for _, cpu := range cpus {
			if !slices.Contains(online, cpu) {
				return nil, fmt.Errorf("%s CPU %d is offline", role, cpu)
			}
			if permitted != nil && !slices.Contains(permitted, cpu) {
				return nil, fmt.Errorf("%s CPU %d is outside this cgroup's cpuset %s", role, cpu, cgroupList)
			}
			data, err := os.ReadFile(filepath.Join(root, "cpu"+strconv.Itoa(cpu), "topology/thread_siblings_list"))
			if err != nil {
				return nil, err
			}
			siblings, err := Parse(string(data))
			if err != nil {
				return nil, err
			}
			for _, sibling := range siblings {
				if !slices.Contains(cpus, sibling) {
					return nil, fmt.Errorf("%s CPUs %s split physical core %s; include every SMT sibling", role, Format(cpus), Format(siblings))
				}
			}
		}
		return cpus, nil
	}
	server, err := check("server", serverList)
	if err != nil {
		return "", "", err
	}
	load, err := check("load", loadList)
	if err != nil {
		return "", "", err
	}
	for _, cpu := range server {
		if slices.Contains(load, cpu) {
			return "", "", fmt.Errorf("server and load CPUs overlap at CPU %d", cpu)
		}
	}
	return Format(server), Format(load), nil
}
