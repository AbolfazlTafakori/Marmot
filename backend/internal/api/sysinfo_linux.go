//go:build linux

package api

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

type hostMetrics struct {
	CPUPct    float64
	MemPct    float64
	KernelBBR bool
}

var cpuSampler struct {
	mu        sync.Mutex
	prevTotal uint64
	prevIdle  uint64
	lastPct   float64
}

func sampleHostMetrics() hostMetrics {
	var m hostMetrics
	if cc, err := os.ReadFile("/proc/sys/net/ipv4/tcp_congestion_control"); err == nil {
		m.KernelBBR = strings.TrimSpace(string(cc)) == "bbr"
	}
	m.MemPct = readLinuxMemPct()
	m.CPUPct = readLinuxCPUPct()
	return m
}

func readLinuxMemPct() float64 {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	var total, avail uint64
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		}
	}
	if total == 0 || avail > total {
		return 0
	}
	return float64(total-avail) * 100 / float64(total)
}

func readLinuxCPUPct() float64 {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0
	}
	var total, idle uint64
	for i, f := range fields[1:] {
		v, _ := strconv.ParseUint(f, 10, 64)
		total += v
		if i == 3 || i == 4 { // idle + iowait
			idle += v
		}
	}

	cpuSampler.mu.Lock()
	defer cpuSampler.mu.Unlock()
	if cpuSampler.prevTotal > 0 && total > cpuSampler.prevTotal {
		dt := total - cpuSampler.prevTotal
		di := uint64(0)
		if idle > cpuSampler.prevIdle {
			di = idle - cpuSampler.prevIdle
		}
		if dt > di {
			cpuSampler.lastPct = float64(dt-di) * 100 / float64(dt)
		}
	}
	cpuSampler.prevTotal = total
	cpuSampler.prevIdle = idle
	return cpuSampler.lastPct
}
