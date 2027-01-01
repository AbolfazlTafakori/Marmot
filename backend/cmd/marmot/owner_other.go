//go:build !unix

package main

import "os"

func keepOwner(string, os.FileInfo) error { return nil }
