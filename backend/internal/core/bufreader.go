package core

import (
	"math/bits"
	"sync"
)

// BufReader is a reader that brings its own buffer, and only once there is
// something to read. Most of ten thousand connections wait most of the time;
// a buffer each to wait with would be most of the memory they need.
type BufReader interface {
	// ReadBuf waits for data and returns up to limit bytes of it in a buffer
	// from GetBuf, which the caller returns with PutBuf. Without data the
	// buffer is nil.
	ReadBuf(limit int) (*[]byte, error)
}

// Blocks are the buffers of streams: they come and go with bursts.
const (
	minBlockBits = 11 // 2 KiB
	maxBlockBits = 16
	// MaxBlock is the largest pooled block.
	MaxBlock = 1 << maxBlockBits
)

var blocks [maxBlockBits - minBlockBits + 1]sync.Pool

// GetBlock returns a buffer of at least size bytes. Its content is arbitrary.
func GetBlock(size int) []byte {
	if size > MaxBlock {
		return make([]byte, size)
	}
	class := max(bits.Len(uint(max(size, 1)-1)), minBlockBits) - minBlockBits
	if b, ok := blocks[class].Get().(*[]byte); ok {
		return *b
	}
	return make([]byte, 1<<(class+minBlockBits))
}

// PutBlock takes back a buffer of GetBlock that nothing refers to any more.
func PutBlock(b []byte) {
	n := len(b)
	if n < 1<<minBlockBits || n > MaxBlock || n&(n-1) != 0 || cap(b) != n {
		return
	}
	blocks[bits.Len(uint(n))-1-minBlockBits].Put(&b)
}
