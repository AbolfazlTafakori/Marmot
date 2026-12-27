//go:build !linux

package update

import "os"

func singleFile(os.FileInfo) bool          { return true }
func syncDirectory(*os.File) error         { return nil }
func publishRequest(from, to string) error { return os.ErrInvalid }
