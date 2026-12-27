package api

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func diskPercent(path string) *float64 {
	p, err := windows.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return nil
	}
	var size, free uint64
	if windows.GetDiskFreeSpaceEx(p, nil, &size, &free) != nil || size == 0 {
		return nil
	}
	pct := 100 * (1 - float64(free)/float64(size))
	return &pct
}
