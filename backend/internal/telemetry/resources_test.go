package telemetry

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNestedLimitsAndLiveResize(t *testing.T) {
	root := t.TempDir()
	write := func(name, value string) {
		path := filepath.Join(root, name)
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("memory.max", "max")
	write("slice/memory.high", "4096")
	write("slice/app/memory.max", "8192")
	files := memoryFiles(root, "0::/slice/app\n")
	if got := readCgroupLimit(files); got != 4096 {
		t.Fatal(got)
	}
	write("slice/memory.high", "max")
	if got := readCgroupLimit(files); got != 8192 {
		t.Fatal(got)
	}
	write("slice/app/memory.max", "2048")
	if got := readCgroupLimit(files); got != 2048 {
		t.Fatal(got)
	}
	write("memory/legacy/memory.limit_in_bytes", "1024")
	if got := readCgroupLimit(memoryFiles(root, "4:cpu,memory:/legacy/app\n")); got != 1024 {
		t.Fatal(got)
	}
}
func TestGenerationMemoryBudget(t *testing.T) {
	host := hostMemory("MemTotal: 1048576 kB\n")
	if host != 1<<30 || memoryBudget(host, 0, "", 0) != 768<<20 {
		t.Fatal(host)
	}
	group := int64(512 << 20)
	limit := memoryBudget(host, group, "", 0)
	for n := int64(1); n <= 64; n++ {
		total := memoryBudget(host, group, "supervise", n) + n*memoryBudget(host, group, "worker", n)
		if total > limit || limit-total >= n {
			t.Fatalf("workers %d total %d", n, total)
		}
	}
	if pressure(false, 80, 100) || !pressure(false, 90, 100) || !pressure(true, 80, 100) || pressure(true, 74, 100) || pressure(true, 100, 0) {
		t.Fatal("hysteresis")
	}
}
