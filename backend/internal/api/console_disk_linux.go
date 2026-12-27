package api

import "golang.org/x/sys/unix"

func diskPercent(path string) *float64 {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil || s.Blocks == 0 {
		return nil
	}
	pct := 100 * (1 - float64(s.Bfree)/float64(s.Blocks))
	return &pct
}
