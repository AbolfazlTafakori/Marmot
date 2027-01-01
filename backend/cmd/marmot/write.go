package main

import (
	"errors"
	"os"
	"path/filepath"
)

// replaceFile puts data at path in one step: after a failure or a crash the
// old file is there unchanged. Its owner stays: the service does not run as
// root, and could not read a file that root replaced. A symbolic link keeps pointing at the file.
func replaceFile(path string, data []byte) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	mode := os.FileMode(0o600)
	old, err := os.Stat(path)
	if err == nil {
		mode = old.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".marmot.toml.*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // gone after the rename
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Sync(), f.Close(), os.Chmod(f.Name(), mode), keepOwner(f.Name(), old)); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
