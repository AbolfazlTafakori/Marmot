//go:build unix

package main

import (
	"os"
	"syscall"
)

// keepOwner gives name the owner of the file it replaces, if there is one.
func keepOwner(name string, old os.FileInfo) error {
	if old == nil {
		return nil
	}
	st, ok := old.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) == os.Geteuid() && int(st.Gid) == os.Getegid() {
		return nil
	}
	return os.Chown(name, int(st.Uid), int(st.Gid))
}
