package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"marmot/internal/config"
	"marmot/internal/update"
)

func panelHelper() error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("helper unavailable")
	}
	if _, err := os.Lstat(filepath.Join(update.PanelDir, "incoming", "request")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return update.ConsumePanel(version, func(action string) string {
		if releaseKey == "" || !strings.HasPrefix(releaseURL, "https://") {
			return "rejected_source"
		}
		args := []string{"-restart", "marmot.service"}
		pin := strings.TrimPrefix(action, "install ")
		if action == "rollback" {
			args = append(args, "-rollback")
			pin = ""
		}
		err := runUpdate(args, io.Discard, pin, restart)
		if err == nil {
			return "healthy"
		}
		if errors.Is(err, errRestoredHealthy) {
			return "rolled_back_unhealthy"
		}
		if errors.Is(err, errFailedRecovery) {
			return "recovery_required"
		}
		if errors.Is(err, errReleaseChanged) {
			return "release_changed"
		}
		return "update_failed"
	})
}

func releaseCheck(ctx context.Context) (string, error) {
	key, err := config.ParsePublicKey(releaseKey)
	if err != nil || !strings.HasPrefix(releaseURL, "https://") {
		return "", errors.New("unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r, err := (update.Source{Base: releaseURL}).Latest(ctx, key)
	if err != nil {
		return "", err
	}
	return r.Version, nil
}

func updateBackup(cfg, dir, password string) (string, error) {
	if len(password) < 12 || len(password) > 256 {
		return "", errors.New("invalid password length")
	}
	files, err := collectBackup(cfg)
	if err != nil {
		return "", err
	}
	data, err := sealBackup(files, password)
	if err != nil {
		return "", err
	}
	file := "pre-update-" + time.Now().UTC().Format("20060102-150405.000000000") + ".backup"
	return file, writeNew(filepath.Join(dir, file), data)
}

var errReleaseChanged = errors.New("signed version changed")
var errRestoredHealthy = errors.New("previous version restored")
var errFailedRecovery = errors.New("manual recovery required")
