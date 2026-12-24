package udpio

import (
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

var fullPool = sync.Pool{New: func() any { return new([MaxDatagram]byte) }}

// readBatch is the most messages one system call may return. A reader
// starts with a single buffer and takes the rest only once datagrams
// queue up, so idle ports stay cheap.
const readBatch = 32

type mmsghdr struct {
	hdr unix.Msghdr
	n   uint32
	_   [unsafe.Sizeof(uintptr(0)) - 4]byte
}

// Reader reads datagrams from a UDP socket. It is not safe for concurrent use.
type Reader struct {
	raw  syscall.RawConn
	gro  bool
	msgs []mmsghdr
	iovs []unix.Iovec
	name []unix.RawSockaddrInet6
	oob  [][32]byte
	bufs [][]byte
	pkts []Packet

	poll  func(fd uintptr) bool // recv, bound once so reads do not allocate
	got   int
	errno syscall.Errno

	pace readPace
}

// readPace lets the datagrams of a busy socket gather for a moment, as
// network cards do. At tens of thousands a second they arrive one by one,
// and waking up for each costs far more than handling it.
type readPace struct {
	from  time.Time // start of the interval being counted
	count int
	busy  bool
}

const (
	paceInterval = 5 * time.Millisecond
	paceBusy     = 50 // datagrams in an interval, 10,000 a second
	paceNap      = 500 * time.Microsecond
)

func (p *readPace) add(n int, now time.Time) {
	p.count += n
	if d := now.Sub(p.from); d >= paceInterval {
		p.busy = float64(p.count) >= paceBusy*float64(d)/float64(paceInterval)
		p.from, p.count = now, 0
	}
}

// NewReader returns a Reader of c. With coalesce the kernel may merge
// datagrams of one sender into a single buffer; Read splits them again.
func NewReader(c *net.UDPConn, coalesce bool) (*Reader, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	r := &Reader{raw: raw}
	if coalesce {
		_ = raw.Control(func(fd uintptr) {
			r.gro = unix.SetsockoptInt(int(fd), unix.IPPROTO_UDP, unix.UDP_GRO, 1) == nil
		})
	}
	r.poll = r.recv
	r.grow(1)
	return r, nil
}

func (r *Reader) grow(n int) {
	r.msgs = make([]mmsghdr, n)
	r.iovs = make([]unix.Iovec, n)
	r.name = make([]unix.RawSockaddrInet6, n)
	r.oob = make([][32]byte, n)
	for len(r.bufs) < n {
		r.bufs = append(r.bufs, make([]byte, MaxDatagram))
	}
	for i := range r.msgs {
		r.iovs[i].Base = &r.bufs[i][0]
		r.iovs[i].SetLen(MaxDatagram)
		h := &r.msgs[i].hdr
		h.Iov = &r.iovs[i]
		h.SetIovlen(1)
		h.Name = (*byte)(unsafe.Pointer(&r.name[i])) //nolint:gosec // kernel ABI
	}
}

func (r *Reader) recv(fd uintptr) bool {
	for i := range r.msgs {
		h := &r.msgs[i].hdr
		h.Namelen = unix.SizeofSockaddrInet6
		if r.gro {
			h.Control = &r.oob[i][0]
			h.SetControllen(len(r.oob[i]))
		}
	}
	for {
		n, _, e := unix.Syscall6(unix.SYS_RECVMMSG, fd, uintptr(unsafe.Pointer(&r.msgs[0])), //nolint:gosec // kernel ABI
			uintptr(len(r.msgs)), unix.MSG_DONTWAIT, 0, 0)
		switch e {
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			return false
		}
		r.got, r.errno = int(n), e
		return true
	}
}

// Read waits for datagrams and returns at least one.
func (r *Reader) Read() ([]Packet, error) {
	if r.pace.busy {
		time.Sleep(paceNap)
	}
	for {
		if err := r.raw.Read(r.poll); err != nil {
			return nil, err
		}
		if r.errno != 0 {
			return nil, &net.OpError{Op: "read", Net: "udp", Err: os.NewSyscallError("recvmmsg", r.errno)}
		}
		r.pkts = r.pkts[:0]
		for i := range r.got {
			m := &r.msgs[i]
			from := addrPort(&r.name[i])
			data := r.bufs[i][:m.n]
			seg := len(data)
			if r.gro {
				if s := segmentSize(r.oob[i][:min(int(m.hdr.Controllen), len(r.oob[i]))]); s > 0 {
					seg = s
				}
			}
			for len(data) > seg {
				r.pkts = append(r.pkts, Packet{Data: data[:seg:seg], From: from})
				data = data[seg:]
			}
			r.pkts = append(r.pkts, Packet{Data: data, From: from})
		}
		if r.got == len(r.msgs) && len(r.msgs) < readBatch {
			// The socket kept up with us: datagrams are waiting. The
			// packets just read keep their buffers.
			r.grow(readBatch)
		}
		if len(r.pkts) > 0 {
			r.pace.add(len(r.pkts), time.Now())
			return r.pkts, nil
		}
	}
}

// segmentSize finds the UDP_GRO control message.
func segmentSize(oob []byte) int {
	for len(oob) >= unix.SizeofCmsghdr {
		h := (*unix.Cmsghdr)(unsafe.Pointer(&oob[0])) //nolint:gosec // kernel ABI
		n := int(h.Len)
		if n < unix.SizeofCmsghdr || n > len(oob) {
			return 0
		}
		if h.Level == unix.IPPROTO_UDP && h.Type == unix.UDP_GRO && n >= unix.CmsgLen(4) {
			return int(int32(binary.NativeEndian.Uint32(oob[unix.CmsgLen(0):])))
		}
		oob = oob[min(unix.CmsgSpace(n-unix.CmsgLen(0)), len(oob)):]
	}
	return 0
}

func addrPort(sa *unix.RawSockaddrInet6) netip.AddrPort {
	switch sa.Family {
	case unix.AF_INET:
		v4 := (*unix.RawSockaddrInet4)(unsafe.Pointer(sa)) //nolint:gosec // kernel ABI
		return netip.AddrPortFrom(netip.AddrFrom4(v4.Addr), swapPort(v4.Port))
	case unix.AF_INET6:
		a := netip.AddrFrom16(sa.Addr)
		if sa.Scope_id != 0 {
			a = a.WithZone(strconv.FormatUint(uint64(sa.Scope_id), 10))
		}
		return netip.AddrPortFrom(a, swapPort(sa.Port))
	}
	return netip.AddrPort{}
}

// swapPort converts between network order and a native integer.
func swapPort(p uint16) uint16 {
	var b [2]byte
	binary.NativeEndian.PutUint16(b[:], p)
	return binary.BigEndian.Uint16(b[:])
}

// ConnReader reads a connected socket without owning a buffer while it
// waits: a node holds one such socket for every UDP flow, most of them idle.
type ConnReader struct {
	raw   syscall.RawConn
	poll  func(fd uintptr) bool
	buf   *[MaxDatagram]byte
	n     int
	errno error
}

// NewConnReader returns a ConnReader of c.
func NewConnReader(c *net.UDPConn) (*ConnReader, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	r := &ConnReader{raw: raw}
	r.poll = r.recv
	return r, nil
}

func (r *ConnReader) recv(fd uintptr) bool {
	if r.buf == nil {
		r.buf = fullPool.Get().(*[MaxDatagram]byte)
	}
	for {
		n, err := unix.Read(int(fd), r.buf[:])
		switch err {
		case unix.EINTR:
			continue
		case unix.EAGAIN:
			r.release()
			return false
		}
		r.n, r.errno = n, err
		return true
	}
}

func (r *ConnReader) release() {
	if r.buf != nil {
		fullPool.Put(r.buf)
		r.buf = nil
	}
}

// Read calls fn with the next datagram; fn must not keep it. The socket's
// read deadline applies.
func (r *ConnReader) Read(fn func([]byte) error) error {
	defer r.release()
	if err := r.raw.Read(r.poll); err != nil {
		return err
	}
	if r.errno != nil {
		return &net.OpError{Op: "read", Net: "udp", Err: os.NewSyscallError("read", r.errno)}
	}
	return fn(r.buf[:r.n])
}
