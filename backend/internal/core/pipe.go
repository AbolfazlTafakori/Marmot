package core

import (
	"errors"
	"io"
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
// io.CopyBuffer prefers WriterTo/ReaderFrom, so TCP to TCP uses splice on
// Linux; otherwise one pooled buffer per direction is used.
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
	bp := GetBuf(LargeBufSize)
	defer PutBuf(bp)
	return io.CopyBuffer(dst, src, *bp)
}
