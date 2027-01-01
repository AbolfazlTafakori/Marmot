package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"

	"marmot/internal/api"
	"marmot/internal/config"
	"marmot/internal/crypto"
	"marmot/internal/store"
)

const (
	backupMagic    = "MARMOT-BACKUP-1\n"
	backupSaltLen  = 16
	backupHeader   = len(backupMagic) + backupSaltLen + chacha20poly1305.NonceSizeX
	backupMaxBytes = 2 << 30 // a damaged or hostile file must not fill memory
)

var errBackupOpen = errors.New("wrong password, or the file is damaged or not a Marmot backup")

type backupFile struct {
	path string
	data []byte
}

// cmdBackup writes the configuration, identity, panel database and every
// certificate or token the configuration names to one encrypted file.
func cmdBackup(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	cfgPath := fs.String("config", "/etc/marmot/marmot.toml", "configuration file")
	target := fs.String("out", "marmot-"+time.Now().Format("20060102-150405")+".backup", "file to create")
	if err := fs.Parse(args); err != nil {
		return err
	}
	pw, err := backupPassword(in)
	if err != nil {
		return err
	}
	files, err := collectBackup(*cfgPath)
	if err != nil {
		return err
	}
	sealed, err := sealBackup(files, pw)
	if err != nil {
		return err
	}
	if err := writeNew(*target, sealed); err != nil {
		return err
	}
	for _, f := range files {
		fmt.Fprintf(out, "  %s (%d bytes)\n", f.path, len(f.data))
	}
	fmt.Fprintf(out, "%s: %d files, encrypted. Without the password it cannot be opened.\n", *target, len(files))
	return nil
}

// cmdRestore puts the files of a backup back. It checks everything before it
// writes, and keeps each file it replaces.
func cmdRestore(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	source := fs.String("in", "", "backup file")
	root := fs.String("root", "", "restore below this directory instead, to inspect or rehearse")
	force := fs.Bool("force", false, "replace existing files, keeping each as FILE.before-restore-TIME")
	list := fs.Bool("list", false, "only list the contents")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *source == "" {
		return errors.New("-in is required")
	}
	pw, err := backupPassword(in)
	if err != nil {
		return err
	}
	files, err := readBackup(*source, pw)
	if err != nil {
		return err
	}
	if *list {
		for _, f := range files {
			fmt.Fprintf(out, "%s (%d bytes)\n", f.path, len(f.data))
		}
		return nil
	}
	var existing []string
	for i := range files {
		f := &files[i]
		if *root != "" {
			f.path = filepath.Join(*root, strings.TrimPrefix(f.path, filepath.VolumeName(f.path)))
		}
		if _, err := os.Lstat(f.path); err == nil {
			existing = append(existing, f.path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if len(existing) > 0 && !*force {
		return fmt.Errorf("these files exist; stop the node and repeat with -force to replace them:\n  %s", strings.Join(existing, "\n  "))
	}
	suffix := ".before-restore-" + time.Now().Format("20060102-150405")
	// Everything that can run out of space or permission happens before the
	// first file is replaced.
	defer func() {
		for _, f := range files {
			_ = os.Remove(f.path + restoring) // gone after the rename
		}
	}()
	for _, f := range files {
		if err := stageFile(f); err != nil {
			return err
		}
	}
	for _, f := range files {
		if err := swapStaged(f.path, suffix); err != nil {
			return err
		}
		fmt.Fprintln(out, "restored", f.path)
	}
	return nil
}

// restoring marks a file written beside its destination, not yet in place.
const restoring = ".restoring"

func stageFile(f backupFile) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	_ = os.Remove(f.path + restoring) // left by an interrupted restore
	return writeNew(f.path+restoring, f.data)
}

func swapStaged(path, suffix string) error {
	// The write-ahead log beside a replaced database belongs to the old one.
	for _, old := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Rename(old, old+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Rename(path+restoring, path)
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

func backupPassword(in io.Reader) (string, error) {
	pw := os.Getenv("MARMOT_BACKUP_PASSWORD")
	if pw == "" {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		pw = strings.TrimRight(line, "\r\n")
	}
	if len(pw) < api.MinPasswordLen {
		return "", fmt.Errorf("set MARMOT_BACKUP_PASSWORD, or enter a password of at least %d characters on standard input", api.MinPasswordLen)
	}
	return pw, nil
}

// collectBackup reads the configuration and everything it depends on.
func collectBackup(cfgPath string) ([]backupFile, error) {
	loaded, err := config.LoadFile(cfgPath)
	if err != nil {
		return nil, err
	}
	c := loaded.Config
	paths := []string{cfgPath, c.Node.IdentityKeyFile, c.API.TLSCert, c.API.TLSKey, c.Alerts.TelegramTokenFile}
	for i := range c.EntryFailover {
		paths = append(paths, c.EntryFailover[i].CloudflareTokenFile)
	}
	fromOptions := func(opts map[string]any) {
		for k, v := range opts {
			if s, ok := v.(string); ok && strings.HasSuffix(k, "_file") {
				paths = append(paths, s)
			}
		}
	}
	for i := range c.TransportListen {
		fromOptions(c.TransportListen[i].Options)
	}
	for i := range c.Peers {
		for j := range c.Peers[i].Endpoints {
			fromOptions(c.Peers[i].Endpoints[j].Options)
		}
	}
	var out []backupFile
	seen := map[string]bool{}
	for _, p := range paths {
		if p == "" {
			continue
		}
		if p, err = filepath.Abs(p); err != nil {
			return nil, err
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("the configuration needs this file: %w", err)
		}
		out = append(out, backupFile{p, data})
	}
	db, err := filepath.Abs(filepath.Join(c.API.DataDir, store.FileName))
	if err != nil {
		return nil, err
	}
	// A node without a panel may never have created one.
	if _, err := os.Stat(db); errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	data, err := snapshotDB(c.API.DataDir)
	if err != nil {
		return nil, fmt.Errorf("panel database: %w", err)
	}
	return append(out, backupFile{db, data}), nil
}

func snapshotDB(dataDir string) ([]byte, error) {
	ctx := context.Background()
	st, err := store.Open(ctx, dataDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = st.Close() }()
	// Beside the database: the directory is private, a shared /tmp is not.
	dir, err := os.MkdirTemp(dataDir, "backup-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	copyPath := filepath.Join(dir, store.FileName)
	if err := st.Snapshot(ctx, copyPath); err != nil {
		return nil, err
	}
	return os.ReadFile(copyPath)
}

func backupKey(pw string, salt []byte) []byte {
	return argon2.IDKey([]byte(pw), salt, 3, 64<<10, 2, chacha20poly1305.KeySize)
}

func sealBackup(files []backupFile, pw string) ([]byte, error) {
	var plain bytes.Buffer
	zw := gzip.NewWriter(&plain)
	tw := tar.NewWriter(zw)
	for _, f := range files {
		h := &tar.Header{Name: f.path, Size: int64(len(f.data)), Mode: 0o600, ModTime: time.Now()}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		return nil, err
	}
	head := make([]byte, backupHeader)
	n := copy(head, backupMagic)
	if _, err := rand.Read(head[n:]); err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.NewX(backupKey(pw, head[n:n+backupSaltLen]))
	if err != nil {
		return nil, err
	}
	return aead.Seal(bytes.Clone(head), head[n+backupSaltLen:], plain.Bytes(), head), nil
}

// readBackup decrypts a backup and checks that a node can start from it.
func readBackup(path, pw string) ([]backupFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, backupMaxBytes))
	if err != nil {
		return nil, err
	}
	if len(raw) < backupHeader || !bytes.HasPrefix(raw, []byte(backupMagic)) {
		return nil, errBackupOpen
	}
	head := raw[:backupHeader]
	n := len(backupMagic)
	aead, err := chacha20poly1305.NewX(backupKey(pw, head[n:n+backupSaltLen]))
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, head[n+backupSaltLen:], raw[backupHeader:], head)
	if err != nil {
		return nil, errBackupOpen
	}
	zr, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(io.LimitReader(zr, backupMaxBytes))
	var files []backupFile
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		p := filepath.FromSlash(h.Name)
		if h.Typeflag != tar.TypeReg || !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return nil, fmt.Errorf("unexpected entry %q", h.Name)
		}
		files = append(files, backupFile{p, data})
	}
	return files, checkBackup(files)
}

// checkBackup reads the configuration and the identity from a private copy.
func checkBackup(files []backupFile) error {
	if len(files) < 2 {
		return errors.New("the backup has no configuration and identity")
	}
	dir, err := os.MkdirTemp("", "marmot-restore-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	names := []string{filepath.Join(dir, "marmot.toml"), filepath.Join(dir, "identity.key")}
	for i, name := range names {
		if err := writeNew(name, files[i].data); err != nil {
			return err
		}
	}
	if _, err := config.LoadFile(names[0]); err != nil {
		return fmt.Errorf("configuration in the backup: %w", err)
	}
	if _, err := crypto.LoadIdentity(names[1]); err != nil {
		return fmt.Errorf("identity in the backup: %w", err)
	}
	return nil
}
