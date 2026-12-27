//go:build !linux && !windows

package api

func diskPercent(path string) *float64 { return nil }
