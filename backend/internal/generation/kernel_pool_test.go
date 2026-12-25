package generation

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"marmot/internal/native"
	"marmot/internal/serviceprofile"
)

func TestKernelPoolPinsProfile(t *testing.T) {
	dir := t.TempDir()
	const unit = "marmot-kernel@link0"
	if err := os.Mkdir(filepath.Join(dir, "fleet"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(addr string) {
		err := os.WriteFile(filepath.Join(dir, "fleet", unit+".json"), []byte(`{"mode":"gre","role":"client","device":"mmt0","mtu":1380,"local":"10.253.0.1","peer":"10.253.0.2","source":"192.0.2.1","addr":"`+addr+`"}`), 0600)
		if err != nil {
			t.Fatal(err)
		}
	}
	write("192.0.2.2")
	starts := 0
	p := kernelPool{links: map[string]*sharedLink{}, start: func(context.Context, string, string, serviceprofile.Profile) (*native.Group, error) {
		starts++
		return &native.Group{}, nil
	}}
	first, e := p.acquire(dir, unit)
	if e != nil {
		t.Fatal(e)
	}
	second, e := p.acquire(dir, unit)
	if e != nil || starts != 1 {
		t.Fatal(e, starts)
	}
	if _, e = p.acquire(dir, unit+" marmot-kernel@missing"); e == nil {
		t.Fatal("partial startup")
	}
	first()
	if p.lookup(unit).refs != 1 {
		t.Fatal("lost reference")
	}
	write("192.0.2.3")
	if _, e = p.acquire(dir, unit); e == nil {
		t.Fatal("replaced active profile")
	}
	second()
	if p.lookup(unit) != nil {
		t.Fatal("leaked interface")
	}
}
