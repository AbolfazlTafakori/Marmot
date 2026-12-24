package core

import (
	"errors"
	"io"
	"net"
	"sync"
)

// ErrHalfCloseUnsupported is returned by a wrapper's CloseWrite when the
// underlying stream does not support TCP-style half-close (e.g. session v1
// smux streams).
var ErrHalfCloseUnsupported = errors.New("core: half-close unsupported")

type closeWriter interface {
	CloseWrite() error
}

// Pipe copies bytes both ways between a and b and returns the byte counts.
//
// On clean EOF in one direction, Pipe propagates a half-close (CloseWrite) to
// the destination when supported, allowing the reverse direction to finish
// naturally (for example, a server that reads until client EOF before sending
// its response). If the destination does not support half-close (returns
// ErrHalfCloseUnsupported or does not implement CloseWrite), or if either side
// encounters a non-EOF error or reset, both ends are closed immediately so
// neither goroutine can hang. Both ends are always closed before Pipe returns.
//
// TCP to TCP keeps the platform splice fast path. Small tunnel flows
// borrow a small buffer until a read fills it.
func Pipe(a, b io.ReadWriteCloser) (aToB, bToA int64) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		var err error
		bToA, err = copyPooled(a, b)
		finishDir(a, b, err)
	}()
	var err error
	aToB, err = copyPooled(b, a)
	finishDir(b, a, err)
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
	return aToB, bToA
}

func finishDir(dst, src io.ReadWriteCloser, copyErr error) {
	if copyErr == nil {
		if cw, ok := dst.(closeWriter); ok {
			if err := cw.CloseWrite(); err == nil {
				return
			}
		}
	}
	_ = dst.Close()
	_ = src.Close()
}

func copyPooled(dst io.Writer, src io.Reader) (int64, error) {
	_, fromTCP := src.(*net.TCPConn)
	_, toTCP := dst.(*net.TCPConn)
	if fromTCP && toTCP {
		return io.Copy(dst, src)
	}
	if fromTCP {
		if r := NewIdleConn(src.(net.Conn)); r != nil {
			return copyBufs(dst, r)
		}
	}
	if r, ok := src.(BufReader); ok {
		return copyBufs(dst, r)
	}
	// TCPConn.WriteTo / ReadFrom fall back to a second 32 KiB buffer
	// when the other end is a tunnel stream. Copy directly in that case.
	bp := GetBuf(SmallBufSize)
	defer func() { PutBuf(bp) }()
	var total int64
	for {
		n, readErr := src.Read(*bp)
		if n > 0 {
			m, err := dst.Write((*bp)[:n])
			if m < 0 || m > n {
				return total, io.ErrShortWrite
			}
			total += int64(m)
			if err != nil {
				return total, err
			}
			if m != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				return total, nil
			}
			return total, readErr
		}
		if len(*bp) == SmallBufSize && n == SmallBufSize {
			PutBuf(bp)
			bp = GetBuf(LargeBufSize)
		}
	}
}

func copyBufs(dst io.Writer, src BufReader) (int64, error) {
	var total int64
	for {
		bp, readErr := src.ReadBuf(LargeBufSize)
		if bp != nil {
			n := len(*bp)
			m, err := dst.Write(*bp)
			PutBuf(bp)
			if m < 0 || m > n {
				return total, io.ErrShortWrite
			}
			total += int64(m)
			if err != nil {
				return total, err
			}
			if m != n {
				return total, io.ErrShortWrite
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, readErr
		}
	}
}
