package core

import (
	"io"
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// IdleConn reads a TCP connection without holding a buffer while it waits.
type IdleConn struct {
	raw   syscall.RawConn
	poll  func(fd uintptr) bool
	limit int
	buf   *[]byte
	n     int
	errno error
}

// NewIdleConn returns nil if c cannot be read this way.
func NewIdleConn(c net.Conn) *IdleConn {
	tc, ok := c.(*net.TCPConn)
	if !ok {
		return nil
	}
	raw, err := tc.SyscallConn()
	if err != nil {
		return nil
	}
	r := &IdleConn{raw: raw}
	r.poll = r.recv
	return r
}

func (r *IdleConn) recv(fd uintptr) bool {
	r.buf = GetBuf(min(r.limit, LargeBufSize))
	for {
		n, err := unix.Read(int(fd), *r.buf)
		switch err {
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			PutBuf(r.buf)
			r.buf = nil
			return false
		}
		r.n, r.errno = n, err
		return true
	}
}

// ReadBuf implements BufReader. Only one goroutine may read.
func (r *IdleConn) ReadBuf(limit int) (*[]byte, error) {
	r.limit, r.n, r.errno = limit, 0, nil
	err := r.raw.Read(r.poll)
	buf := r.buf
	r.buf = nil
	switch {
	case err != nil:
	case r.errno != nil:
		err = &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", r.errno)}
	case r.n == 0:
		err = io.EOF
	}
	if err != nil {
		PutBuf(buf)
		return nil, err
	}
	*buf = (*buf)[:r.n]
	return buf, nil
}
