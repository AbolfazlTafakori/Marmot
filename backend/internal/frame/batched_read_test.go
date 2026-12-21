package frame

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type countedInput struct {
	*bytes.Buffer
	reads int
}

func (c *countedInput) Read(p []byte) (int, error) {
	c.reads++
	return c.Buffer.Read(p)
}
func (c *countedInput) Close() error { return nil }

func TestReadRecordBatchesWithoutCrossRecordWrites(t *testing.T) {
	a, b := pipePair(t)
	defer a.Close()
	defer b.Close()
	wire := &countedInput{Buffer: new(bytes.Buffer)}
	w, r := NewConn(wire, a.keys), NewConn(wire, b.keys)
	for i := range 32 {
		if err := w.WriteRecord(TypeData, bytes.Repeat([]byte{byte(i)}, 128), 0); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 32 {
		_, got, err := r.ReadRecord()
		if err != nil || !bytes.Equal(got, bytes.Repeat([]byte{byte(i)}, 128)) {
			t.Fatalf("record %d: %v", i, err)
		}
		expanded := append(got, make([]byte, 1024)...)
		if len(expanded) != 1152 {
			t.Fatal("append length")
		}
	}
	if wire.reads != 1 {
		t.Fatalf("reads=%d", wire.reads)
	}
	if _, _, err := r.ReadRecord(); !errors.Is(err, io.EOF) {
		t.Fatalf("end: %v", err)
	}
}

func TestReadAheadBoundaries(t *testing.T) {
	for _, size := range []int{1, 2, 3, 150} {
		a, b := pipePair(t)
		wire := &countedInput{Buffer: new(bytes.Buffer)}
		w, r := NewConn(wire, a.keys), NewConn(wire, b.keys)
		_ = a.Close()
		_ = b.Close()
		if err := w.WriteRecord(TypeData, make([]byte, 512), 0); err != nil {
			t.Fatal(err)
		}
		wire.Truncate(size)
		want := io.ErrUnexpectedEOF
		if size == 2 {
			want = io.EOF
		}
		if _, _, err := r.ReadRecord(); !errors.Is(err, want) {
			t.Fatalf("prefix %d: %v", size, err)
		}
	}
}
