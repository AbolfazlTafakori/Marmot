package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateHealthRestore(t *testing.T) {
	file := filepath.Join(t.TempDir(), "marmot")
	if os.WriteFile(file, []byte("bad"), 0700) != nil || os.WriteFile(file+".previous", []byte("working"), 0700) != nil {
		t.Fatal("fixture")
	}
	n := 0
	check := func(context.Context, string, string, string, io.Writer) error {
		n++
		if n == 1 {
			return errors.New("unhealthy")
		}
		return nil
	}
	err := finalizeUpdate(t.Context(), "marmot", file, "", io.Discard, "v2.0.0", check)
	b, _ := os.ReadFile(file)
	if !errors.Is(err, errRestoredHealthy) || string(b) != "working" || n != 2 {
		t.Fatal("rollback failed", err)
	}
}

func TestManualRollbackUnhealthy(t *testing.T) {
	file := filepath.Join(t.TempDir(), "marmot")
	if os.WriteFile(file, []byte("healthy"), 0700) != nil || os.WriteFile(file+".previous", []byte("bad"), 0700) != nil {
		t.Fatal("fixture")
	}
	n := 0
	check := func(context.Context, string, string, string, io.Writer) error {
		n++
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "healthy" {
			return errors.New("not healthy")
		}
		return nil
	}
	err := rollbackChecked(t.Context(), "marmot", file, "", io.Discard, check)
	data, _ := os.ReadFile(file)
	if n != 2 || string(data) != "healthy" || !errors.Is(err, errRestoredHealthy) {
		t.Fatal(n, err)
	}
}
