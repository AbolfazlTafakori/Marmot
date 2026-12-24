package frame

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"slices"
	"sync"

	"marmot/internal/crypto"
)

// Conn is the encrypted record layer over one path's byte stream.
//
// WriteRecord is safe for concurrent use. ReadRecord must be called from a
// single goroutine; the returned body is valid until the next ReadRecord.
type Conn struct {
	rw io.ReadWriteCloser

	wmu        sync.Mutex
	keys       crypto.CipherPair
	wire       []byte // scratch length+ciphertext, guarded by wmu
	vec        net.Buffers
	splashLeft int // remaining initial records to pad (guarded by wmu)

	records  *bufio.Reader // read only by ReadRecord
	consumed int           // bytes borrowed until the next ReadRecord

	closeOnce sync.Once
	closeErr  error
}

// NewConn wraps rw with the given path keys.
func NewConn(rw io.ReadWriteCloser, keys crypto.CipherPair) *Conn {
	return &Conn{
		rw:      rw,
		keys:    keys,
		wire:    make([]byte, 0, 2+MaxPlaintext+tagSize),
		records: bufio.NewReaderSize(rw, readBuffer),
	}
}

// readBuffer takes several records in one system call when a lane is busy.
const readBuffer = 8 * (2 + MaxPlaintext + tagSize)

const (
	splashMinTarget = 900
	splashMaxTarget = 1350
)

// SetSplash enables first-N-record length shaping on this stream connection:
// the next n records smaller than [900..1350] bytes are padded into that
// range inside encryption to obscure inner handshake sizes (ADR-0020).
func (c *Conn) SetSplash(n int) {
	c.wmu.Lock()
	c.splashLeft = max(0, n)
	c.wmu.Unlock()
}

func (c *Conn) effectivePad(t Type, bodyLen, pad int) int {
	if t != TypeData || c.splashLeft <= 0 {
		return pad
	}
	c.splashLeft--
	if pad > 0 {
		return pad
	}
	target := splashMinTarget + rand.IntN(splashMaxTarget-splashMinTarget+1) //nolint:gosec // traffic-shaping length, not a secret
	need := target - (headerSize + bodyLen)
	if need <= 0 {
		return 0
	}
	return min(need, MaxPlaintext-headerSize-bodyLen)
}

// WriteRecord encrypts and writes one record. pad zero bytes are appended
// inside the encryption so that record sizes can be shaped.
func (c *Conn) WriteRecord(t Type, body []byte, pad int) error {
	if pad < 0 || headerSize+len(body)+pad > MaxPlaintext {
		return ErrTooLarge
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	w, err := c.sealLocked(c.wire[:0], t, body, pad)
	if err != nil {
		return err
	}
	c.wire = w[:0]
	if _, err := c.rw.Write(w); err != nil {
		return fmt.Errorf("write record: %w", err)
	}
	return nil
}

// sealLocked appends one record to dst. The plaintext is put together where
// the ciphertext goes and sealed in place.
func (c *Conn) sealLocked(dst []byte, t Type, body []byte, pad int) ([]byte, error) {
	pad = c.effectivePad(t, len(body), pad)
	start := len(dst)
	dst = slices.Grow(dst, 2+headerSize+len(body)+pad+tagSize)
	dst = append(dst, 0, 0, byte(t))
	dst = binary.BigEndian.AppendUint16(dst, uint16(pad))
	dst = append(dst, body...)
	for range pad {
		dst = append(dst, 0)
	}
	dst, err := c.keys.Send.Seal(dst[:start+2], dst[start+2:])
	if err != nil {
		return nil, fmt.Errorf("encrypt record: %w", err)
	}
	binary.BigEndian.PutUint16(dst[start:], uint16(len(dst)-start-2))
	return dst, nil
}

// RecordHead and RecordTail are the room WriteRecords needs around a body.
const (
	RecordHead = 2 + headerSize
	RecordTail = tagSize
)

// WriteRecords seals bodies where they are and writes them in one call. Each
// body must have RecordHead bytes of its own array before it and RecordTail
// after it: bufs[i][:RecordHead] and the capacity behind bufs[i]. bufs[i] is
// the head and the body. The records take the order of bufs, so a path has a
// single writer that uses either this or WriteRecord at a time.
func (c *Conn) WriteRecords(types []Type, bufs [][]byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.vec = c.vec[:0]
	total := 0
	for i, b := range bufs {
		if len(b) < RecordHead || len(b)-2 > MaxPlaintext {
			return ErrTooLarge
		}
		b[2], b[3], b[4] = byte(types[i]), 0, 0
		w, err := c.keys.Send.Seal(b[:2], b[2:])
		if err != nil {
			return fmt.Errorf("encrypt record: %w", err)
		}
		binary.BigEndian.PutUint16(w, uint16(len(w)-2))
		c.vec = append(c.vec, w)
		total += len(w)
	}
	var err error
	if tc, ok := c.rw.(*net.TCPConn); ok && len(c.vec) > 1 {
		vec := c.vec // WriteTo consumes its receiver
		_, err = vec.WriteTo(tc)
	} else if len(c.vec) == 1 {
		_, err = c.rw.Write(c.vec[0])
	} else {
		// One write, so that a TLS or HTTP carrier sees one piece.
		c.wire = slices.Grow(c.wire[:0], total)
		for _, w := range c.vec {
			c.wire = append(c.wire, w...)
		}
		_, err = c.rw.Write(c.wire)
		c.wire = c.wire[:0]
	}
	if err != nil {
		return fmt.Errorf("write record: %w", err)
	}
	return nil
}

// ReadRecord reads and decrypts the next record.
func (c *Conn) ReadRecord() (Type, []byte, error) {
	// Keep one bounded buffer per lane. Peek does not wait to fill the
	// buffer: a single short record is sufficient. A read can also satisfy
	// multiple records from the same HTTP/2 DATA frame or TCP write.
	if c.consumed != 0 {
		if _, err := c.records.Discard(c.consumed); err != nil {
			return 0, nil, err
		}
		c.consumed = 0
	}
	header, err := c.records.Peek(2)
	if err != nil {
		if errors.Is(err, io.EOF) && len(header) > 0 {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	n := int(binary.BigEndian.Uint16(header))
	if n < headerSize+tagSize || n > MaxPlaintext+tagSize {
		return 0, nil, ErrTooLarge
	}
	packet, err := c.records.Peek(n + 2)
	if err != nil {
		if errors.Is(err, io.EOF) && len(packet) > 2 {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	c.consumed = len(packet)
	// In-place decoding must never alias the next buffered record.
	ct := packet[2:len(packet):len(packet)]
	pt, err := c.keys.Recv.Open(ct[:0], ct)
	if err != nil {
		return 0, nil, fmt.Errorf("decrypt record: %w", err)
	}
	t := Type(pt[0])
	pad := int(binary.BigEndian.Uint16(pt[1:3]))
	if headerSize+pad > len(pt) {
		return 0, nil, ErrShortBody
	}
	return t, pt[headerSize : len(pt)-pad], nil
}

// Close closes the underlying connection.
func (c *Conn) Close() error {
	c.closeOnce.Do(func() { c.closeErr = c.rw.Close() })
	return c.closeErr
}
