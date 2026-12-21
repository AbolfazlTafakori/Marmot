package telemetry

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Walk to the mount root: a systemd slice may set a tighter budget than
// the leaf service. Keep the root candidates for private cgroup namespaces.
func memoryFiles(root, membership string) []string {
	files := []string{filepath.Join(root, "memory.max"), filepath.Join(root, "memory.high"), filepath.Join(root, "memory", "memory.limit_in_bytes")}
	for line := range strings.SplitSeq(membership, "\n") {
		f := strings.SplitN(line, ":", 3)
		if len(f) != 3 || !strings.HasPrefix(f[2], "/") {
			continue
		}
		base, names := root, []string{"memory.max", "memory.high"}
		if f[1] != "" {
			if !slices.Contains(strings.Split(f[1], ","), "memory") {
				continue
			}
			base, names = filepath.Join(root, "memory"), []string{"memory.limit_in_bytes"}
		}
		for dir := filepath.Join(base, filepath.Clean(f[2])); dir != base && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			for _, name := range names {
				files = append(files, filepath.Join(dir, name))
			}
		}
	}
	return files
}

func readCgroupLimit(files []string) int64 {
	var limit int64
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err == nil && v > 0 && v <= 1<<60 && (limit == 0 || v < limit) {
			limit = v
		}
	}
	return limit
}

func hostMemory(info string) int64 {
	for line := range strings.SplitSeq(info, "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			f := strings.Fields(line)
			if len(f) == 3 && f[2] == "kB" {
				v, e := strconv.ParseInt(f[1], 10, 64)
				if e == nil && v > 0 && v < 1<<50 {
					return v * 1024
				}
			}
		}
	}
	return 0
}

// Leave OS and socket headroom, and reserve a smaller share for the
// supervisor. Other generations can be staging or draining for hours.
func memoryBudget(host, group int64, role string, workers int64) int64 {
	limit := host / 4 * 3
	if group > 0 && (limit == 0 || group/10*8 < limit) {
		limit = group / 10 * 8
	}
	switch role {
	case "supervise":
		return limit / 5
	case "worker":
		return (limit - limit/5) / max(1, workers)
	}
	return limit
}

// MemoryLimit returns the current process soft limit. Zero means unlimited.
func MemoryLimit() int64 {
	v := debug.SetMemoryLimit(-1)
	if v == math.MaxInt64 {
		return 0
	}
	return v
}

// ApplyMemoryLimit respects explicit runtime settings, including "off".
func ApplyMemoryLimit() int64 {
	if runtime.GOOS != "linux" || os.Getenv("GOMEMLIMIT") != "" {
		return 0
	}
	membership, _ := os.ReadFile("/proc/self/cgroup")
	group := readCgroupLimit(memoryFiles("/sys/fs/cgroup", string(membership)))
	info, _ := os.ReadFile("/proc/meminfo")
	role := os.Getenv("MARMOT_GENERATION")
	var workers int64
	if role == "worker" {
		data, _ := os.ReadFile("../.worker-count")
		workers, _ = strconv.ParseInt(string(data), 10, 32)
		if workers <= 0 {
			workers = 2
		}
	}
	limit := memoryBudget(hostMemory(string(info)), group, role, workers)
	if limit > 0 && limit != MemoryLimit() {
		debug.SetMemoryLimit(limit)
	}
	return limit
}

var pressured atomic.Bool

// MemoryPressure reports high occupancy with separate trigger and recovery thresholds.
func MemoryPressure() bool { return pressured.Load() }

func pressure(high bool, used, limit uint64) bool {
	if limit == 0 {
		return false
	}
	if high {
		return used >= limit/4*3
	}
	return used >= limit/10*9
}

// WatchMemory follows cgroup resize and generation changes outside the data path.
func WatchMemory(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	samples := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ApplyMemoryLimit()
			metrics.Read(samples)
			total, released := samples[0].Value.Uint64(), samples[1].Value.Uint64()
			pressured.Store(pressure(pressured.Load(), total-min(total, released), uint64(max(0, MemoryLimit()))))
		}
	}
}
