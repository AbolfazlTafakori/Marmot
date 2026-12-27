package update

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func singleFile(v os.FileInfo) bool {
	stat, ok := v.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
func syncDirectory(f *os.File) error { return f.Sync() }
func publishRequest(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
