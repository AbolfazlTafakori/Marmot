package core

import (
	"bytes"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

type shortSink struct{}

func (shortSink) Write(p []byte) (int, error) { return len(p) - 1, nil }

type observedReader struct {
	io.Reader
	sizes []int
}

func (r *observedReader) Read(b []byte) (int, error) {
	r.sizes = append(r.sizes, len(b))
	return r.Reader.Read(b)
}

func TestAdaptivePipeBuffer(t *testing.T) {
	for _, size := range []int{0, 1, SmallBufSize - 1, SmallBufSize, LargeBufSize*3 + 9} {
		data := bytes.Repeat([]byte{0x51}, size)
		r := &observedReader{Reader: bytes.NewReader(data)}
		var dst bytes.Buffer
		n, err := copyPooled(&dst, r)
		if err != nil || n != int64(size) || !bytes.Equal(dst.Bytes(), data) {
			t.Fatalf("size=%d n=%d err=%v", size, n, err)
		}
		if r.sizes[0] != SmallBufSize || (size >= SmallBufSize && (len(r.sizes) < 2 || r.sizes[1] != LargeBufSize)) {
			t.Fatalf("unexpected buffers %v", r.sizes)
		}
	}
	// DataErrReader fragments reads and returns the last bytes with EOF.
	data := bytes.Repeat([]byte{0xab}, 3*LargeBufSize+9)
	var dst bytes.Buffer
	if n, err := copyPooled(&dst, iotest.DataErrReader(bytes.NewReader(data))); err != nil || n != int64(len(data)) || !bytes.Equal(dst.Bytes(), data) {
		t.Fatalf("fragmented data with EOF: n=%d err=%v", n, err)
	}
	if n, err := copyPooled(shortSink{}, bytes.NewReader([]byte("abc"))); n != 2 || !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write n=%d err=%v", n, err)
	}
	if _, err := copyPooled(io.Discard, iotest.ErrReader(io.ErrUnexpectedEOF)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}
