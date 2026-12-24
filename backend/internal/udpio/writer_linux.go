package udpio

import (
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Batched reports whether Writer saves system calls.
const Batched = true

const (
	maxSegments = 64    // UDP_MAX_SEGMENTS of older kernels
	maxGSOBytes = 65000 // payload of one segmented send
)

// Writer sends datagrams. It is safe for concurrent use.
type Writer struct {
	raw syscall.RawConn
	v4  bool // an AF_INET socket
	gso atomic.Bool

	mu    sync.Mutex
	msgs  []mmsghdr
	iovs  []unix.Iovec
	oob   [][24]byte
	count []int // datagrams per message
	name  unix.RawSockaddrInet6
	poll  func(fd uintptr) bool
	from  int // first message not sent yet
	errno syscall.Errno
}

// NewWriter returns a Writer on c.
func NewWriter(c *net.UDPConn) (*Writer, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return nil, err
	}
	w := &Writer{raw: raw}
	w.poll = w.send
	var fail error
	err = raw.Control(func(fd uintptr) {
		var domain int
		domain, fail = unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_DOMAIN)
		w.v4 = domain == unix.AF_INET
		_, e := unix.GetsockoptInt(int(fd), unix.IPPROTO_UDP, unix.UDP_SEGMENT)
		w.gso.Store(e == nil)
	})
	if err == nil {
		err = fail
	}
	return w, err
}

// Write sends every packet to one address, in order. Runs of equal size
// go to the kernel as one segmented datagram.
func (w *Writer) Write(pkts [][]byte, to netip.AddrPort) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	namelen, err := w.setName(to)
	if err != nil {
		return err
	}
	for len(pkts) > 0 {
		gso := w.gso.Load()
		w.build(pkts, gso, namelen)
		w.from, w.errno = 0, 0
		if err := w.raw.Write(w.poll); err != nil {
			return err
		}
		if w.errno == 0 {
			return nil
		}
		// A device without checksum offload refuses segmentation. Send
		// what is left one by one, now and from then on.
		if !gso || w.count[w.from] == 1 || (w.errno != unix.EIO && w.errno != unix.EINVAL && w.errno != unix.EOPNOTSUPP) {
			return &net.OpError{Op: "write", Net: "udp", Err: os.NewSyscallError("sendmmsg", w.errno)}
		}
		w.gso.Store(false)
		for _, n := range w.count[:w.from] {
			pkts = pkts[n:]
		}
	}
	return nil
}

func (w *Writer) build(pkts [][]byte, gso bool, namelen uint32) {
	if len(w.iovs) < len(pkts) {
		w.iovs = make([]unix.Iovec, len(pkts))
		w.msgs = make([]mmsghdr, len(pkts))
		w.oob = make([][24]byte, len(pkts))
	}
	w.count = w.count[:0]
	for i := 0; i < len(pkts); {
		size, n, total := len(pkts[i]), 1, len(pkts[i])
		if gso && size > 0 {
			// Every segment has the first one's size but the last, which
			// may be shorter.
			for i+n < len(pkts) && n < maxSegments && len(pkts[i+n-1]) == size {
				next := len(pkts[i+n])
				if next == 0 || next > size || total+next > maxGSOBytes {
					break
				}
				total += next
				n++
			}
		}
		k := len(w.count)
		m := &w.msgs[k]
		*m = mmsghdr{}
		for j := i; j < i+n; j++ {
			w.iovs[j] = unix.Iovec{}
			if len(pkts[j]) > 0 {
				w.iovs[j].Base = &pkts[j][0]
				w.iovs[j].SetLen(len(pkts[j]))
			}
		}
		m.hdr.Name, m.hdr.Namelen = (*byte)(unsafe.Pointer(&w.name)), namelen //nolint:gosec // kernel ABI
		m.hdr.Iov = &w.iovs[i]
		m.hdr.SetIovlen(n)
		if n > 1 {
			oob := &w.oob[k]
			h := (*unix.Cmsghdr)(unsafe.Pointer(&oob[0])) //nolint:gosec // kernel ABI
			h.Level, h.Type = unix.IPPROTO_UDP, unix.UDP_SEGMENT
			h.SetLen(unix.CmsgLen(2))
			binary.NativeEndian.PutUint16(oob[unix.CmsgLen(0):], uint16(size))
			m.hdr.Control = &oob[0]
			m.hdr.SetControllen(unix.CmsgSpace(2))
		}
		w.count = append(w.count, n)
		i += n
	}
}

func (w *Writer) send(fd uintptr) bool {
	for w.from < len(w.count) {
		n, _, e := unix.Syscall6(unix.SYS_SENDMMSG, fd, uintptr(unsafe.Pointer(&w.msgs[w.from])), //nolint:gosec // kernel ABI
			uintptr(len(w.count)-w.from), unix.MSG_DONTWAIT, 0, 0)
		switch e {
		case 0:
			w.from += int(n)
		case unix.EINTR:
		case unix.EAGAIN:
			return false
		default:
			w.errno = e
			return true
		}
	}
	return true
}

func (w *Writer) setName(to netip.AddrPort) (uint32, error) {
	a := to.Addr()
	w.name = unix.RawSockaddrInet6{}
	if w.v4 {
		if a = a.Unmap(); !a.Is4() {
			return 0, &net.AddrError{Err: "non-IPv4 address", Addr: a.String()}
		}
		sa := (*unix.RawSockaddrInet4)(unsafe.Pointer(&w.name)) //nolint:gosec // kernel ABI
		sa.Family, sa.Port, sa.Addr = unix.AF_INET, swapPort(to.Port()), a.As4()
		return unix.SizeofSockaddrInet4, nil
	}
	if !a.IsValid() {
		return 0, &net.AddrError{Err: "invalid address", Addr: a.String()}
	}
	w.name.Family, w.name.Port, w.name.Addr = unix.AF_INET6, swapPort(to.Port()), a.As16()
	if z := a.Zone(); z != "" {
		ifi, err := net.InterfaceByName(z)
		if err != nil {
			return 0, err
		}
		w.name.Scope_id = uint32(ifi.Index)
	}
	return unix.SizeofSockaddrInet6, nil
}
