package generation

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func prepare(dir string, raw, assets []byte) error {
	key, e := os.ReadFile("identity.key")
	if e != nil {
		return e
	}
	base, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer func() { _ = base.Close() }()
	if e := base.WriteFile("identity.key", key, 0600); e != nil {
		return e
	}
	if e := base.WriteFile("node.toml", raw, 0600); e != nil {
		return e
	}
	if len(assets) == 0 {
		return nil
	}
	if e := base.Mkdir("fleet", 0700); e != nil {
		return e
	}
	root, e := base.OpenRoot("fleet")
	if e != nil {
		return e
	}
	defer func() { _ = root.Close() }()
	tr := tar.NewReader(bytes.NewReader(assets))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil || h.Typeflag != tar.TypeReg || h.Size > 1<<20 {
			return errUnavailable
		}
		if err := root.MkdirAll(filepath.Dir(h.Name), 0700); err != nil {
			return err
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return err
		}
		if err := root.WriteFile(h.Name, b, 0600); err != nil {
			return err
		}
	}
}
