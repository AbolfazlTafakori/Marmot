package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"marmot/internal/config"
)

// apiError carries an HTTP status out of a config mutation.
type apiError struct {
	status int
	code   string
	msg    string
}

func (e *apiError) Error() string { return e.msg }

// invalidConfig is returned when a configuration fails validation; it is
// answered with 422 and the issues.
type invalidConfig struct{ result validationResult }

func (e *invalidConfig) Error() string { return "invalid configuration" }

func resultFrom(err error) validationResult {
	res := validationResult{Valid: false}
	var ve *config.ValidationError
	if errors.As(err, &ve) {
		for _, is := range ve.Issues {
			res.Issues = append(res.Issues, issueView{Severity: string(is.Severity), Path: is.Path, Message: is.Message})
		}
		return res
	}
	res.Issues = []issueView{{Severity: "error", Path: "", Message: err.Error()}}
	return res
}

// readConfigFile returns the file's text and version.
func (s *Server) readConfigFile() ([]byte, string, error) {
	data, err := os.ReadFile(s.cfg.ConfigPath)
	if err != nil {
		return nil, "", fmt.Errorf("read config: %w", err)
	}
	return data, config.Version(data), nil
}

// applyConfig validates data, applies it transactionally to the running node,
// and commits it atomically to disk. The caller holds cfgMu. Operational
// reload failures (e.g. port bind conflicts) trigger runtime rollback and
// return 409 reload_failed rather than silently downgrading to 200 warnings.
// Security revocations (removed or re-keyed peers, removed or disabled
// tunnels) are never undone by a rollback.
//
// record adds the old and new text to the rollback history. A change that a
// peer can start and abandon does not: the history is short, and it would
// push the owner's own revisions out.
func (s *Server) applyFile(data []byte, record bool) (*config.Loaded, []string, error) {
	loaded, err := config.Parse(data)
	if err != nil {
		return nil, nil, &invalidConfig{resultFrom(err)}
	}
	running := s.cfg.Node.Config()
	var issues []issueView
	if loaded.Config.Node.ID != running.Node.ID {
		issues = append(issues, issueView{"error", "node.id", "changing the node id requires a restart; edit the file and restart"})
	}
	if loaded.Config.Node.IdentityKeyFile != running.Node.IdentityKeyFile {
		issues = append(issues, issueView{"error", "node.identity_key_file", "changing the identity requires a restart"})
	}
	if len(issues) > 0 {
		return nil, nil, &invalidConfig{validationResult{Valid: false, Issues: issues}}
	}

	prev, prevErr := os.ReadFile(s.cfg.ConfigPath)
	lkgPath := s.cfg.ConfigPath + ".lkg"
	pendingPath := s.cfg.ConfigPath + ".pending"
	if prevErr == nil && len(prev) > 0 {
		_ = writeFileAtomic(lkgPath, prev)
	}
	if err := writeFileAtomic(pendingPath, data); err != nil {
		return nil, nil, err
	}

	if err := s.cfg.Node.Reload(loaded.Config); err != nil {
		_ = os.Remove(pendingPath)
		rollbackCfg, hadRevocation := buildSafeRollbackConfig(running, loaded.Config)
		_ = s.cfg.Node.Reload(rollbackCfg)
		if hadRevocation {
			if rbData, merr := config.Marshal(rollbackCfg); merr == nil {
				_ = writeFileAtomic(s.cfg.ConfigPath, rbData)
			}
		}
		return nil, nil, &apiError{
			status: http.StatusConflict,
			code:   "reload_failed",
			msg:    strings.TrimSpace(err.Error()),
		}
	}

	if prevErr == nil && record {
		s.saveHistorySnapshot(prev)
	}
	if err := writeFileAtomic(s.cfg.ConfigPath, data); err != nil {
		_ = os.Remove(pendingPath)
		rollbackCfg, _ := buildSafeRollbackConfig(running, loaded.Config)
		_ = s.cfg.Node.Reload(rollbackCfg)
		return nil, nil, err
	}
	_ = os.Remove(pendingPath)
	if record {
		s.saveHistorySnapshot(data)
	}
	warnings := restartOnlyWarnings(running, loaded.Config)
	return loaded, warnings, nil
}

// buildSafeRollbackConfig returns the previous running config unless next
// revoked a peer (removed or changed public key) or revoked a tunnel (removed
// or disabled). Revoked access is never re-granted by a rollback.
func buildSafeRollbackConfig(prev, next *config.Config) (*config.Config, bool) {
	nextPeers := make(map[string]string, len(next.Peers))
	for i := range next.Peers {
		nextPeers[next.Peers[i].ID] = next.Peers[i].PublicKey
	}
	nextTunnels := make(map[string]bool, len(next.Tunnels))
	for i := range next.Tunnels {
		nextTunnels[next.Tunnels[i].ID] = next.Tunnels[i].IsEnabled()
	}

	hadRevocation := false
	for i := range prev.Peers {
		pub, ok := nextPeers[prev.Peers[i].ID]
		if !ok || pub != prev.Peers[i].PublicKey {
			hadRevocation = true
			break
		}
	}
	if !hadRevocation {
		for i := range prev.Tunnels {
			en, ok := nextTunnels[prev.Tunnels[i].ID]
			if !ok || (prev.Tunnels[i].IsEnabled() && !en) {
				hadRevocation = true
				break
			}
		}
	}
	if !hadRevocation {
		return prev, false
	}

	// Copy prev and strip revoked peers/tunnels so rollback never re-grants access.
	cp := *prev
	cp.Peers = make([]config.Peer, 0, len(prev.Peers))
	keptPeers := make(map[string]bool, len(prev.Peers))
	for i := range prev.Peers {
		if pub, ok := nextPeers[prev.Peers[i].ID]; ok && pub == prev.Peers[i].PublicKey {
			cp.Peers = append(cp.Peers, prev.Peers[i])
			keptPeers[prev.Peers[i].ID] = true
		}
	}
	cp.Tunnels = make([]config.Tunnel, 0, len(prev.Tunnels))
	for i := range prev.Tunnels {
		t := prev.Tunnels[i]
		en, ok := nextTunnels[t.ID]
		if !ok {
			continue
		}
		if t.IsEnabled() && !en {
			f := false
			t.Enabled = &f
		}
		// Drop any tunnel member whose peer was revoked.
		keptMembers := make([]config.TunnelMember, 0, len(t.Members))
		for j := range t.Members {
			if keptPeers[t.Members[j].PeerID] {
				keptMembers = append(keptMembers, t.Members[j])
			}
		}
		if len(keptMembers) == 0 {
			continue
		}
		t.Members = keptMembers
		cp.Tunnels = append(cp.Tunnels, t)
	}
	return &cp, true
}

// RecoverConfigFile reconciles leftover .pending/.lkg crash-recovery files on
// startup. If configPath is valid, any stale .pending journal is cleaned up.
// If configPath is missing or corrupted, it is atomically restored from .lkg.
func RecoverConfigFile(configPath string) (bool, error) {
	restored, err := recoverPrimary(configPath)
	if err != nil {
		return false, err
	}
	changed, err := recoverShared(configPath)
	if err != nil {
		isolate(configPath+".shared", "shared")
	}
	access, err := recoverAccess(configPath)
	if err != nil {
		isolate(configPath+".access-revert", "access")
	}
	if loaded, loadErr := config.LoadFile(configPath); loadErr == nil {
		inspectFiles(configPath, loaded.Config.API.DataDir)
	}
	return restored || changed || access, nil
}

func recoverPrimary(configPath string) (bool, error) {
	pendingPath := configPath + ".pending"
	lkgPath := configPath + ".lkg"

	if raw, err := os.ReadFile(configPath); err == nil {
		if _, perr := config.Parse(raw); perr == nil {
			_ = os.Remove(pendingPath)
			return false, nil
		}
	}
	lkg, err := os.ReadFile(lkgPath)
	if err != nil {
		return false, fmt.Errorf("config corrupted and no lkg backup available: %w", err)
	}
	if _, perr := config.Parse(lkg); perr != nil {
		return false, fmt.Errorf("lkg backup is invalid: %w", perr)
	}
	if err := writeFileAtomic(configPath, lkg); err != nil {
		return false, err
	}
	_ = os.Remove(pendingPath)
	return true, nil
}

// restartOnlyWarnings names settings that were saved but only take effect
// after a restart.
func restartOnlyWarnings(old, next *config.Config) []string {
	w := []string{} // never null in a response
	if old.API.Listen != next.API.Listen || old.API.TLSCert != next.API.TLSCert || old.API.TLSKey != next.API.TLSKey || old.API.DataDir != next.API.DataDir {
		w = append(w, "api settings are saved and take effect after a restart")
	}
	if old.Telemetry.MetricsListen != next.Telemetry.MetricsListen {
		w = append(w, "telemetry.metrics_listen takes effect after a restart")
	}
	if !reflect.DeepEqual(old.Session, next.Session) {
		w = append(w, "session settings apply to new outbound sessions now and to inbound ones after a restart")
	}
	return w
}

// mutateConfig applies fn to the running file's configuration and saves
// the result. Comments in the file are not kept (ADR-0009).
func (s *Server) mutateConfig(fn func(*config.Config) error) (*config.Loaded, []string, error) {
	return s.mutateConfigIfMatch("", fn)
}

// mutateConfigIfMatch atomically verifies ifMatch (when non-empty) against the
// on-disk configuration version under cfgMu before applying fn and saving.
func (s *Server) mutateConfigIfMatch(ifMatch string, fn func(*config.Config) error, edits ...*fileEdit) (*config.Loaded, []string, error) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if err := s.accessBlocked(); err != nil {
		return nil, nil, err
	}
	data, version, err := s.readConfigFile()
	if err != nil {
		return nil, nil, err
	}
	if ifMatch != "" && version != "" && version != ifMatch {
		return nil, nil, &apiError{http.StatusConflict, "version_conflict",
			"configuration was modified concurrently; reload and retry"}
	}
	cur, err := config.Parse(data)
	if err != nil {
		return nil, nil, &apiError{http.StatusConflict, "conflict",
			"marmot.toml on disk is invalid; fix it with PUT /config first: " + err.Error()}
	}
	if len(edits) > 0 {
		edit := edits[0]
		out, err := edit.patch(data, cur.Config)
		if err != nil {
			return nil, nil, err
		}
		next, err := config.Parse(out)
		if err != nil {
			return nil, nil, &invalidConfig{resultFrom(err)}
		}
		if edit.check != nil {
			if err := edit.check(cur.Config, next.Config); err != nil {
				return nil, nil, err
			}
		}
		if edit.preview {
			return next, restartOnlyWarnings(cur.Config, next.Config), nil
		}
		return s.applyConfig(out)
	}
	if err := fn(cur.Config); err != nil {
		return nil, nil, err
	}
	out, err := config.Marshal(cur.Config)
	if err != nil {
		return nil, nil, err
	}
	return s.applyConfig(out)
}

// writeConfigError answers a failed mutation.
func (s *Server) writeConfigError(w http.ResponseWriter, err error) {
	var inv *invalidConfig
	var ae *apiError
	switch {
	case errors.As(err, &inv):
		writeJSON(w, http.StatusUnprocessableEntity, inv.result)
	case errors.As(err, &ae):
		writeError(w, ae.status, ae.code, ae.msg)
	default:
		s.internal(w, err)
	}
}

// writeFileAtomic replaces path with data so that a crash leaves either the
// old or the new file, never a mix. The file keeps its permissions.
func writeFileAtomic(path string, data []byte) error {
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".marmot.toml.*")
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }() // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Chmod(name, mode); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}
