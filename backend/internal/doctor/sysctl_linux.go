//go:build linux

package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type sysctlSpec struct {
	key  string
	want string
}

var desiredSysctls = []sysctlSpec{
	{key: "net.core.default_qdisc", want: "fq"},
	{key: "net.ipv4.tcp_congestion_control", want: "bbr"},
	{key: "net.core.rmem_max", want: "33554432"},
	{key: "net.core.wmem_max", want: "33554432"},
	{key: "net.ipv4.tcp_notsent_lowat", want: "131072"},
	{key: "net.ipv4.tcp_fastopen", want: "3"},
	{key: "fs.file-max", want: "1048576"},
}

const sysctlDropIn = "/etc/sysctl.d/99-marmot.conf"

// SysctlChange reports the before/after state of one kernel parameter.
type SysctlChange struct {
	Key    string `json:"key"`
	Before string `json:"before"`
	After  string `json:"after"`
	Status string `json:"status"` // ok | changed | skipped | error
	Error  string `json:"error,omitempty"`
}

// TuneKernel inspects the recommended Linux sysctls for low-latency/high-rate
// tunneling and, when apply is true, writes them live and persists them to
// /etc/sysctl.d/99-marmot.conf.
func TuneKernel(apply bool) []SysctlChange {
	out := make([]SysctlChange, 0, len(desiredSysctls))
	var confLines []string
	changed := false

	for _, s := range desiredSysctls {
		p := filepath.Join("/proc/sys", strings.ReplaceAll(s.key, ".", "/"))
		raw, err := os.ReadFile(p) //nolint:gosec // fixed /proc/sys paths from desiredSysctls
		if err != nil {
			out = append(out, SysctlChange{Key: s.key, Status: "error", Error: err.Error()})
			continue
		}
		before := strings.TrimSpace(string(raw))
		if before == s.want {
			out = append(out, SysctlChange{Key: s.key, Before: before, After: before, Status: "ok"})
			confLines = append(confLines, fmt.Sprintf("%s = %s", s.key, s.want))
			continue
		}
		if !apply {
			out = append(out, SysctlChange{Key: s.key, Before: before, After: s.want + " (pending)", Status: "pending"})
			continue
		}
		if err := os.WriteFile(p, []byte(s.want+"\n"), 0o644); err != nil { //nolint:gosec // /proc/sys knob
			out = append(out, SysctlChange{Key: s.key, Before: before, Status: "error", Error: err.Error()})
			continue
		}
		afterRaw, _ := os.ReadFile(p) //nolint:gosec // fixed /proc/sys path
		after := strings.TrimSpace(string(afterRaw))
		out = append(out, SysctlChange{Key: s.key, Before: before, After: after, Status: "changed"})
		confLines = append(confLines, fmt.Sprintf("%s = %s", s.key, s.want))
		changed = true
	}

	if apply && changed && len(confLines) > 0 {
		body := "# Managed by marmot doctor -fix\n" + strings.Join(confLines, "\n") + "\n"
		if err := os.WriteFile(sysctlDropIn, []byte(body), 0o644); err != nil { //nolint:gosec // sysctl.d drop-in
			out = append(out, SysctlChange{Key: sysctlDropIn, Status: "error", Error: err.Error()})
		}
	}
	return out
}
