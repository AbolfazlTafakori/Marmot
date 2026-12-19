package socks5

import (
	"bufio"
	"context"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"marmot/internal/core"
)

func connectTarget(req *http.Request) (Addr, bool) {
	if req.Method != http.MethodConnect || req.Proto != "HTTP/1.1" || req.RequestURI != req.Host || req.ContentLength != 0 || len(req.TransferEncoding) != 0 || req.Header.Get("Expect") != "" {
		return Addr{}, false
	}
	host, p, err := net.SplitHostPort(req.Host)
	port, e := strconv.ParseUint(p, 10, 16)
	if err != nil || e != nil || port == 0 || len(host) == 0 || len(host) > 253 {
		return Addr{}, false
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		return Addr{IP: ip.Unmap(), Port: uint16(port)}, true
	}
	if strings.HasPrefix(req.Host, "[") {
		return Addr{}, false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return Addr{}, false
		}
		for _, r := range label {
			valid := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-'
			if !valid {
				return Addr{}, false
			}
		}
	}
	return Addr{Host: host, Port: uint16(port)}, true
}

type bufferedClient struct {
	*net.TCPConn
	input *bufio.Reader
}

func (c bufferedClient) Read(p []byte) (int, error)         { return c.input.Read(p) }
func (c bufferedClient) WriteTo(w io.Writer) (int64, error) { return c.input.WriteTo(w) }

func (s *Server) httpConnect(c *net.TCPConn, input io.Reader, client netip.AddrPort) {
	// Limit only the handshake. Keep bytes read ahead with the request.
	limit := &io.LimitedReader{R: input, N: 16 << 10}
	br := bufio.NewReader(limit)
	req, err := http.ReadRequest(br)
	if err != nil {
		rejectConnect(c, "400 Bad Request")
		return
	}
	dst, ok := connectTarget(req)
	if !ok {
		rejectConnect(c, "400 Bad Request")
		return
	}
	limit.N = math.MaxInt64
	ctx, cancel := context.WithTimeout(s.ctx, handshakeTimeout)
	st, err := s.cfg.Opener.Connect(ctx, dst, client)
	cancel()
	if err != nil {
		rejectConnect(c, "502 Bad Gateway")
		return
	}
	if _, err = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = st.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	core.Pipe(bufferedClient{c, br}, st)
}

// Closing a TCP socket with unread request bytes may reset the connection
// before the peer reads the error. Send FIN first and allow a bounded drain.
// Never parse the discarded bytes or extend the CONNECT header limit.
func rejectConnect(c *net.TCPConn, status string) {
	if _, err := io.WriteString(c, "HTTP/1.1 "+status+"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"); err != nil {
		return
	}
	if c.CloseWrite() != nil || c.SetReadDeadline(time.Now().Add(100*time.Millisecond)) != nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(c, 32<<10))
}
