package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// PanelDir is provisioned by root, including the fixed drop directory.
const PanelDir = "/var/lib/marmot-update"

// PanelResult is the durable state published by the update helper.
type PanelResult struct {
	Generation uint64 `json:"generation"`
	State      string `json:"state"`
	From       string `json:"from,omitempty"`
	Target     string `json:"target,omitempty"`
	Previous   string `json:"previous,omitempty"`
}

// PanelState reads and validates the last helper result.
func PanelState(root string) (PanelResult, error) {
	var s PanelResult
	b, err := os.ReadFile(filepath.Join(root, "result"))
	if err != nil {
		return s, err
	}
	if json.Unmarshal(b, &s) != nil || s.Generation == 0 {
		return s, errors.New("invalid helper state")
	}
	return s, nil
}
func (s PanelResult) persist(root string) error {
	f, err := os.CreateTemp(root, ".result-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = json.NewEncoder(f).Encode(s)
	err = errors.Join(err, f.Chmod(0644), f.Sync(), f.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(root, "result")); err != nil {
		return err
	}
	d, err := os.Open(root)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return syncDirectory(d)
}

// ValidPanelAction accepts only rollback or a pinned release version.
func ValidPanelAction(action string) bool {
	return action == "rollback" || regexp.MustCompile(`^install v[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}(-[0-9A-Za-z.-]{1,40})?$`).MatchString(action)
}
func bootID() string {
	b, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if e != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
func envelope(s PanelResult, action, boot string) string {
	return strconv.FormatUint(s.Generation, 10) + " " + boot + " " + action + "\n"
}

// Queue publishes a fixed-size request without replacing an in-flight one.
func Queue(root string, s PanelResult, action string) error {
	return queue(root, s, action, bootID(), publishRequest)
}

// queue is Queue for one boot; publish moves the request into place without
// replacing one that is already there.
func queue(root string, s PanelResult, action, boot string, publish func(from, to string) error) error {
	if boot == "" || !ValidPanelAction(action) || s.State == "running" {
		return errors.New("invalid request")
	}
	dir := filepath.Join(root, "incoming")
	f, err := os.CreateTemp(dir, ".request-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.WriteString(envelope(s, action, boot))
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := publish(f.Name(), filepath.Join(dir, "request")); err != nil {
		return err
	}
	return nil
}
func readClaim(file string) (string, error) {
	info, e := os.Lstat(file)
	if e != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 192 || !singleFile(info) {
		return "", errors.New("invalid file")
	}
	f, e := os.Open(file)
	if e != nil {
		return "", e
	}
	defer func() { _ = f.Close() }()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(info, opened) {
		return "", errors.New("changed file")
	}
	data, e := io.ReadAll(io.LimitReader(f, 193))
	if e != nil || len(data) > 192 {
		return "", errors.New("invalid request")
	}
	return string(data), nil
}

// Pending reports queue age even after a browser refresh. Never follow the entry.
func Pending(root string, now time.Time) (queued, late bool) {
	info, err := os.Lstat(filepath.Join(root, "incoming", "request"))
	if err != nil {
		state, readErr := PanelState(root)
		if readErr == nil && state.State == "running" {
			if result, e := os.Stat(filepath.Join(root, "result")); e == nil {
				return false, now.Sub(result.ModTime()) >= 18*time.Minute
			}
		}
		return false, false
	}
	return true, now.Sub(info.ModTime()) >= 90*time.Second
}

// A directory cannot be trusted for recursive cleanup. Move the entire entry
// out of the queue, under a unique root-only name, without walking its tree.
func clearClaim(root, file string) error {
	err := os.Remove(file)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	dir, e := os.MkdirTemp(root, ".rejected-")
	if e != nil {
		return errors.Join(err, e)
	}
	return os.Rename(file, filepath.Join(dir, "entry"))
}

func (s PanelResult) reject(root, code string) error {
	s.State = code
	s.Target = ""
	s.Generation++
	return errors.Join(errors.New("helper: "+code), s.persist(root))
}

// Consume claims the fixed entry before opening it. The caller must own root.
// No portion of the input is interpreted as a path or a command line.
func Consume(root, boot, current string, apply func(string) string) (result error) {
	file := filepath.Join(root, "claimed")
	if err := clearClaim(root, file); err != nil {
		return err
	}
	if e := os.Rename(filepath.Join(root, "incoming", "request"), file); e != nil {
		return e
	}
	defer func() { result = errors.Join(result, clearClaim(root, file)) }()
	s, e := PanelState(root)
	if e != nil {
		return e
	}
	if s.State == "running" || s.State == "recovery_required" {
		return s.reject(root, "recovery_required")
	}
	raw, e := readClaim(file)
	if e != nil {
		return s.reject(root, "rejected_file")
	}
	a := strings.SplitN(strings.TrimSuffix(raw, "\n"), " ", 3)
	if len(a) != 3 || boot == "" || raw != envelope(s, a[2], boot) || !ValidPanelAction(a[2]) {
		return s.reject(root, "rejected_expired")
	}
	target := strings.TrimPrefix(a[2], "install ")
	if target == "rollback" {
		target = s.Previous
		if target == "" {
			return s.reject(root, "rejected_rollback")
		}
	} else if !Newer(target, current) {
		return s.reject(root, "rejected_stale")
	}
	s.Generation++
	s.From = current
	s.Target = target
	s.State = "running"
	if e := s.persist(root); e != nil {
		return e
	}
	s.State = apply(a[2])
	switch s.State {
	case "healthy":
		s.Previous = current
	case "rolled_back_unhealthy", "recovery_required":
		s.Previous = ""
	}
	if e := s.persist(root); e != nil {
		return e
	}
	if s.State != "healthy" {
		return fmt.Errorf("update result: %s", s.State)
	}
	return nil
}

// ConsumePanel processes a local request for this boot.
func ConsumePanel(current string, apply func(string) string) error {
	return Consume(PanelDir, bootID(), current, apply)
}
