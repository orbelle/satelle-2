package main

import (
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/cloud"
)

const (
	limitSetting   = "GOMEMLIMIT"
	collectSetting = "GOGC"

	collectsAt = 400
)

var procDir, cgroupDir = "/proc", "/sys/fs/cgroup"

func limitMemory(log cloud.Log) {
	if os.Getenv(limitSetting) != "" {
		log.Printf("the memory limit of Go is %d bytes, from %s", debug.SetMemoryLimit(-1), cloud.Own(limitSetting))
		return
	}
	memory, err := machineMemory()
	if err != nil {
		log.Printf("the memory limit of Go is not set, because the memory of the machine cannot be read: %v", err)
		return
	}
	from := cloud.Own("machine")
	for _, limit := range containerLimits() {
		if limit < memory {
			memory, from = limit, "container"
		}
	}
	limit := memory / 4 * 3
	debug.SetMemoryLimit(limit)
	if os.Getenv(collectSetting) == "" {
		debug.SetGCPercent(collectsAt)
	}
	log.Printf("the memory limit of Go is %d bytes, three quarters of the memory of the %s", limit, from)
}

func machineMemory() (int64, error) {
	data, err := os.ReadFile(filepath.Join(procDir, "meminfo"))
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(data)) {
		if value, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			kB, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "kB")), 10, 64)
			if err == nil && kB > 0 {
				return kB * 1024, nil
			}
		}
	}
	return 0, cloud.Own("meminfo names no MemTotal")
}

func containerLimits() (limits []int64) {
	data, _ := os.ReadFile(filepath.Join(procDir, "self", "cgroup"))
	for line := range strings.Lines(string(data)) {
		group, ok := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !ok {
			continue
		}
		for group = path.Join("/", group); ; group = path.Dir(group) {
			text, _ := os.ReadFile(filepath.Join(cgroupDir, group, "memory.max"))
			if limit, err := strconv.ParseInt(strings.TrimSpace(string(text)), 10, 64); err == nil && limit > 0 {
				limits = append(limits, limit)
			}
			if group == "/" {
				break
			}
		}
	}
	return limits
}
