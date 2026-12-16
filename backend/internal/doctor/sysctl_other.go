//go:build !linux

package doctor

import "runtime"

// SysctlChange reports the before/after state of one kernel parameter.
type SysctlChange struct {
	Key    string `json:"key"`
	Before string `json:"before"`
	After  string `json:"after"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// TuneKernel is a no-op outside Linux.
func TuneKernel(bool) []SysctlChange {
	return []SysctlChange{{
		Key:    "platform",
		Before: runtime.GOOS,
		After:  "sysctl tuning applies on Linux only",
		Status: "skipped",
	}}
}
