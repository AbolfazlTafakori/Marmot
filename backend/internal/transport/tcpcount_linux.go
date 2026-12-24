package transport

import (
	"net"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// TCPCounter reads what the kernel knows about the socket below a connection.
type TCPCounter struct {
	raw syscall.RawConn
	bbr bool
}

// NewTCPCounter finds the TCP socket below c. It returns nil if there is none
// of our own, for example behind an HTTP library.
func NewTCPCounter(c any) *TCPCounter {
	for {
		if tc, ok := c.(*net.TCPConn); ok {
			raw, err := tc.SyscallConn()
			if err != nil {
				return nil
			}
			t := &TCPCounter{raw: raw}
			_ = raw.Control(func(fd uintptr) {
				cc, err := unix.GetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION)
				t.bbr = err == nil && cc == "bbr"
			})
			return t
		}
		n, ok := c.(interface{ NetConn() net.Conn })
		if !ok {
			return nil
		}
		c = n.NetConn()
	}
}

// bbrStartupGain is the pacing gain BBR has only while it starts up: 2/ln 2
// in units of 1/256.
const bbrStartupGain = 2 * 256

// Read asks the kernel; ok is false if it does not answer.
func (t *TCPCounter) Read() (st TCPState, ok bool) {
	err := t.raw.Control(func(fd uintptr) {
		info, err := unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
		if err != nil || info.Rtt == 0 {
			return
		}
		ok = true
		st = TCPState{RTT: time.Duration(info.Rtt) * time.Microsecond, Sent: info.Data_segs_out, Resent: info.Total_retrans}
		if t.bbr {
			b, err := unix.GetsockoptTCPCCBBRInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_CC_INFO)
			st.Searching = err == nil && b.Pacing_gain > bbrStartupGain
		}
	})
	return st, ok && err == nil
}

// SearchAgain makes BBR forget what it knows about the path and start up
// again. Once it has settled at the rate of a quiet lane it grows by a quarter
// every eight round trips, which takes ten seconds and more to fill a fast path.
func (t *TCPCounter) SearchAgain() {
	if !t.bbr {
		return
	}
	_ = t.raw.Control(func(fd uintptr) {
		// Setting the same algorithm again changes nothing, so take another
		// one in between. Every kernel has reno.
		if unix.SetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION, "reno") == nil {
			_ = unix.SetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION, "bbr")
		}
	})
}
