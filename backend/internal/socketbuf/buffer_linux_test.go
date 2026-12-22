package socketbuf

import (
	"net"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReceiveHeadroom(t *testing.T) {
	open := func() *net.UDPConn {
		s, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	size := func(s *net.UDPConn) int {
		raw, e := s.SyscallConn()
		if e != nil {
			t.Fatal(e)
		}
		var got int
		var readErr error
		e = raw.Control(func(fd uintptr) { got, readErr = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF) })
		if e != nil || readErr != nil {
			t.Fatal(e, readErr)
		}
		return got
	}
	listener, ref := open(), open()
	if e := ref.SetReadBuffer(4 << 20); e != nil {
		t.Fatal(e)
	}
	if e := listener.SetReadBuffer(8192); e != nil {
		t.Fatal(e)
	}
	TuneFanIn(listener)
	if size(listener) != size(ref) {
		t.Fatal("fan-in buffer differs from host ceiling")
	}
	for _, shared := range []bool{false, true} {
		actual, reference := open(), open()
		requested := 256 << 10
		if shared {
			requested = 1 << 20
		}
		if e := reference.SetReadBuffer(requested); e != nil {
			t.Fatal(e)
		}
		if e := actual.SetReadBuffer(8192); e != nil {
			t.Fatal(e)
		}
		TuneReceive(actual, shared)
		if got, want := size(actual), size(reference); got != want {
			t.Fatalf("shared %t, got %d want %d", shared, got, want)
		}
		if e := actual.SetReadBuffer(2 << 20); e != nil {
			t.Fatal(e)
		}
		before := size(actual)
		TuneReceive(actual, shared)
		if got := size(actual); got < before {
			t.Fatalf("reduced %d to %d", before, got)
		}
	}
}
