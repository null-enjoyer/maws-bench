//go:build linux

package cpuset

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
