//go:build linux

package doctor

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type sysctlSpec struct {
	key  string
	want string
	min  bool // want is a floor: a larger host value stays
}

func (s sysctlSpec) satisfied(value string) bool {
	if value == s.want {
		return true
	}
	have, err1 := strconv.ParseUint(value, 10, 64)
	want, err2 := strconv.ParseUint(s.want, 10, 64)
	return s.min && err1 == nil && err2 == nil && have >= want
}

var desiredSysctls = []sysctlSpec{
	{key: "net.core.default_qdisc", want: "fq"},
	{key: "net.ipv4.tcp_congestion_control", want: "bbr"},
	{key: "net.core.rmem_max", want: "33554432", min: true},
	{key: "net.core.wmem_max", want: "33554432", min: true},
	{key: "net.ipv4.tcp_notsent_lowat", want: "131072"},
	{key: "net.ipv4.tcp_fastopen", want: "3"},
	{key: "fs.file-max", want: "1048576", min: true},
	// Thousands of users reconnect at once when a node restarts.
	{key: "net.core.somaxconn", want: "16384", min: true},
	{key: "net.ipv4.tcp_max_syn_backlog", want: "16384", min: true},
	{key: "net.core.netdev_max_backlog", want: "16384", min: true},
	// A lane that paused keeps its window, and finds a smaller path MTU
	// where ICMP is filtered.
	{key: "net.ipv4.tcp_slow_start_after_idle", want: "0"},
	{key: "net.ipv4.tcp_mtu_probing", want: "1"},
}

// Files apply in name order, and 99-sysctl.conf is /etc/sysctl.conf: the
// old name lost to it at every boot.
const (
	sysctlDropIn    = "/etc/sysctl.d/zz-marmot.conf"
	sysctlOldDropIn = "/etc/sysctl.d/99-marmot.conf"
	sysctlHeader    = "# Managed by marmot doctor -fix\n"
)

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
// /etc/sysctl.d/zz-marmot.conf.
func TuneKernel(apply bool) []SysctlChange {
	out := make([]SysctlChange, 0, len(desiredSysctls))
	var confLines []string
	changed := false

	for _, s := range desiredSysctls {
		p := "/proc/sys/" + strings.ReplaceAll(s.key, ".", "/")
		raw, err := os.ReadFile(p)
		if err != nil {
			out = append(out, SysctlChange{Key: s.key, Status: "error", Error: err.Error()})
			continue
		}
		before := strings.TrimSpace(string(raw))
		if s.satisfied(before) {
			out = append(out, SysctlChange{Key: s.key, Before: before, After: before, Status: "ok"})
			confLines = append(confLines, fmt.Sprintf("%s = %s", s.key, before))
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
		afterRaw, _ := os.ReadFile(p)
		after := strings.TrimSpace(string(afterRaw))
		out = append(out, SysctlChange{Key: s.key, Before: before, After: after, Status: "changed"})
		confLines = append(confLines, fmt.Sprintf("%s = %s", s.key, s.want))
		changed = true
	}

	old, oldErr := os.ReadFile(sysctlOldDropIn)
	migrate := oldErr == nil && strings.HasPrefix(string(old), sysctlHeader)
	if apply && (changed || migrate) && len(confLines) > 0 {
		body := sysctlHeader + strings.Join(confLines, "\n") + "\n"
		if err := os.WriteFile(sysctlDropIn, []byte(body), 0o644); err != nil { //nolint:gosec // sysctl.d drop-in
			out = append(out, SysctlChange{Key: sysctlDropIn, Status: "error", Error: err.Error()})
		} else if migrate {
			_ = os.Remove(sysctlOldDropIn)
		}
	}
	return out
}
