package core

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestBlocks(t *testing.T) {
	for _, size := range []int{0, 1, 2048, 2049, 5000, MaxBlock} {
		b := GetBlock(size)
		if len(b) < size || len(b)&(len(b)-1) != 0 || len(b) > MaxBlock {
			t.Fatalf("%d bytes: got %d", size, len(b))
		}
		PutBlock(b)
	}
	if b := GetBlock(MaxBlock + 1); len(b) != MaxBlock+1 {
		t.Fatal(len(b))
	}
	PutBlock(nil)
	PutBlock(make([]byte, 3000)) // not one of ours
}

func TestIdleConn(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := NewIdleConn(s)
	if r == nil {
		t.Skip("this platform reads the ordinary way")
	}
	want := bytes.Repeat([]byte("marmot"), 20000)
	go func() {
		time.Sleep(20 * time.Millisecond) // the reader waits first
		_, _ = c.Write(want)
		_ = c.(*net.TCPConn).CloseWrite()
	}()
	var got []byte
	for {
		bp, err := r.ReadBuf(LargeBufSize)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, *bp...)
		PutBuf(bp)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%d bytes of %d", len(got), len(want))
	}
	_ = s.SetReadDeadline(time.Now().Add(-time.Second))
	if bp, err := r.ReadBuf(1); err == nil || bp != nil {
		t.Fatal("read past its deadline")
	}
}
