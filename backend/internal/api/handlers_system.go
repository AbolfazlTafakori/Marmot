package api

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"marmot/internal/config"
	"marmot/internal/doctor"
)

const maxConfigHistory = 15

var sensitiveTransportOptions = []string{"mask", "pad_max", "ech_key"}

type configRevisionView struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Active  bool      `json:"active"`
	Size    int       `json:"size"`
}

type rollbackRequest struct {
	Version string `json:"version"`
}

type sysctlReportView struct {
	Items []doctor.SysctlChange `json:"items"`
}

func (s *Server) handleSysctlGet(w http.ResponseWriter, r *http.Request, a *authCtx) {
	writeJSON(w, http.StatusOK, sysctlReportView{Items: s.tuneKernel(false)})
}

func (s *Server) handleSysctlApply(w http.ResponseWriter, r *http.Request, a *authCtx) {
	items := s.tuneKernel(true)
	s.audit(r, a, "system.sysctl", "kernel")
	writeJSON(w, http.StatusOK, sysctlReportView{Items: items})
}

func (s *Server) historyDir() string {
	dir := s.cfg.Node.Config().API.DataDir
	if dir == "" {
		dir = filepath.Dir(s.cfg.ConfigPath)
	}
	return filepath.Join(dir, "history")
}

// redactConfigSecrets strips transport masking secrets (mask, pad_max) before
// storing a configuration snapshot in history so secrets are never archived in
// revision files.
func redactConfigSecrets(data []byte) []byte {
	loaded, err := config.Parse(data)
	if err != nil {
		return nil
	}
	c := loaded.Config
	for i := range c.TransportListen {
		c.TransportListen[i].Options = stripSecretOpts(c.TransportListen[i].Options)
	}
	for i := range c.Peers {
		for j := range c.Peers[i].Endpoints {
			c.Peers[i].Endpoints[j].Options = stripSecretOpts(c.Peers[i].Endpoints[j].Options)
		}
	}
	out, err := config.Marshal(c)
	if err != nil {
		return nil
	}
	return out
}

// viewerDocument is the configuration as a viewer may read it. Unlike a
// history snapshot it also loses the notification addresses: those are not
// restored by a rollback, so a snapshot has to keep them.
func viewerDocument(data []byte) []byte {
	loaded, err := config.Parse(redactConfigSecrets(data))
	if err != nil {
		return nil
	}
	hideNotificationSecrets(loaded.Config)
	out, err := config.Marshal(loaded.Config)
	if err != nil {
		return nil
	}
	return out
}

// hideNotificationSecrets clears addresses whose path or user info is
// usually the credential. The endpoints that serve them need operator.
func hideNotificationSecrets(c *config.Config) {
	c.Alerts.WebhookURL, c.Alerts.Proxy, c.Alerts.TelegramAPI = "", "", ""
	for i := range c.EntryFailover {
		e := &c.EntryFailover[i]
		e.WebhookURL, e.Proxy, e.CloudflareAPI = "", "", ""
	}
}

func stripSecretOpts(opts map[string]any) map[string]any {
	if len(opts) == 0 {
		return opts
	}
	clean := maps.Clone(opts)
	for _, k := range sensitiveTransportOptions {
		delete(clean, k)
	}
	if len(clean) == 0 {
		return nil
	}
	return clean
}

// restoreSecretOpts re-hydrates redacted transport masking options from the
// running configuration onto matching listeners and peer endpoints during a
// rollback so unchanged transport masks continue working seamlessly.
func restoreSecretOpts(snapshotBytes []byte, active *config.Config) []byte {
	if active == nil {
		return snapshotBytes
	}
	loaded, err := config.Parse(snapshotBytes)
	if err != nil {
		return snapshotBytes
	}
	dst := loaded.Config
	for i := range dst.TransportListen {
		tl := &dst.TransportListen[i]
		for j := range active.TransportListen {
			src := &active.TransportListen[j]
			if src.Transport == tl.Transport && src.Port == tl.Port && src.PortRange == tl.PortRange {
				tl.Options = copyMissingSecretOpts(tl.Options, src.Options)
				break
			}
		}
	}
	for i := range dst.Peers {
		dp := &dst.Peers[i]
		for j := range active.Peers {
			sp := &active.Peers[j]
			if sp.ID != dp.ID {
				continue
			}
			for ei := range dp.Endpoints {
				de := &dp.Endpoints[ei]
				for si := range sp.Endpoints {
					se := &sp.Endpoints[si]
					if sameEndpointTarget(*se, *de) {
						de.Options = copyMissingSecretOpts(de.Options, se.Options)
						break
					}
				}
			}
			break
		}
	}
	out, err := config.Marshal(dst)
	if err != nil {
		return snapshotBytes
	}
	return out
}

func sameEndpointTarget(a, b config.Endpoint) bool {
	if a.Transport != b.Transport || a.PortRange != b.PortRange {
		return false
	}
	dirA := a.Direction
	if dirA == "" {
		dirA = "outbound"
	}
	dirB := b.Direction
	if dirB == "" {
		dirB = "outbound"
	}
	return dirA == dirB && slices.Equal(a.Ports, b.Ports)
}

func copyMissingSecretOpts(dst, src map[string]any) map[string]any {
	if len(src) == 0 {
		return dst
	}
	var out map[string]any
	for _, k := range sensitiveTransportOptions {
		v, ok := src[k]
		if !ok {
			continue
		}
		if _, exists := dst[k]; exists {
			continue
		}
		if out == nil {
			out = maps.Clone(dst)
			if out == nil {
				out = map[string]any{}
			}
		}
		out[k] = v
	}
	if out != nil {
		return out
	}
	return dst
}

func (s *Server) saveHistorySnapshot(data []byte) {
	sanitized := redactConfigSecrets(data)
	if len(sanitized) == 0 {
		return
	}
	dir := s.historyDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	ver := config.Version(data)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_"+ver+".toml") {
			return // already recorded this exact version
		}
	}
	name := fmt.Sprintf("%020d_%s.toml", s.now().UnixMilli(), ver)
	_ = os.WriteFile(filepath.Join(dir, name), sanitized, 0o600) //nolint:gosec // name is fixed timestamp + hex version hash

	// Prune older snapshots beyond maxConfigHistory.
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= maxConfigHistory {
		return
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".toml") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for len(names) > maxConfigHistory {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

// RecordRevision adds the configuration on disk to the rollback history. The
// server does so at start, and whenever the node is told to read the file
// again, since an edit by hand passes no other way. A change that still awaits
// confirmation is not recorded.
func (s *Server) RecordRevision() {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.recordRevision()
}

// recordRevision is RecordRevision for a caller that holds cfgMu.
func (s *Server) recordRevision() {
	if s.accessBlocked() != nil {
		return
	}
	if data, _, err := s.readConfigFile(); err == nil {
		s.saveHistorySnapshot(data)
	}
}

func (s *Server) handleConfigHistory(w http.ResponseWriter, r *http.Request, a *authCtx) {
	_, curVer, err := s.readConfigFile()
	if err != nil {
		curVer = ""
	}
	dir := s.historyDir()
	entries, _ := os.ReadDir(dir)
	var list []configRevisionView
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".toml") {
			continue
		}
		base := strings.TrimSuffix(name, ".toml")
		tsStr, ver, ok := strings.Cut(base, "_")
		if !ok {
			continue
		}
		ms, _ := strconv.ParseInt(tsStr, 10, 64)
		info, err := e.Info()
		size := 0
		if err == nil {
			size = int(info.Size())
		}
		list = append(list, configRevisionView{
			Version: ver,
			At:      time.UnixMilli(ms).UTC(),
			Active:  ver == curVer,
			Size:    size,
		})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
	if list == nil {
		list = []configRevisionView{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleConfigRollback(w http.ResponseWriter, r *http.Request, a *authCtx) {
	var req rollbackRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Version == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "version is required")
		return
	}

	dir := s.historyDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "revision not found")
		return
	}
	var targetFile string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "_"+req.Version+".toml") {
			targetFile = filepath.Join(dir, e.Name())
			break
		}
	}
	if targetFile == "" {
		writeError(w, http.StatusNotFound, "not_found", "revision not found")
		return
	}
	sanitizedRaw, err := os.ReadFile(targetFile)
	if err != nil {
		s.internal(w, err)
		return
	}
	s.rawChange(w, r, a, sanitizedRaw, req.Version, true)
}
