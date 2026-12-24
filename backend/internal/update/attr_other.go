//go:build !linux

package update

func copyAttributes(_, _ string) error { return nil }
