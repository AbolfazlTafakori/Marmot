//go:build !linux

package api

import "runtime"

type hostMetrics struct {
	CPUPct    float64
	MemPct    float64
	KernelBBR bool
}

func sampleHostMetrics() hostMetrics {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	memPct := 0.0
	if ms.Sys > 0 {
		memPct = float64(ms.HeapInuse) * 100 / float64(ms.Sys)
	}
	// Report active goroutine load scaled gently as a portable activity indicator.
	g := float64(runtime.NumGoroutine())
	cpuPct := min(95.0, g*0.6)
	return hostMetrics{
		CPUPct:    cpuPct,
		MemPct:    memPct,
		KernelBBR: false,
	}
}
