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
		_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
		return
	}
	dst, ok := connectTarget(req)
	if !ok {
		_, _ = io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
		return
	}
	limit.N = math.MaxInt64
	ctx, cancel := context.WithTimeout(s.ctx, handshakeTimeout)
	st, err := s.cfg.Opener.Connect(ctx, dst, client)
	cancel()
	if err != nil {
		_, _ = io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n")
		return
	}
	if _, err = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		_ = st.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	core.Pipe(bufferedClient{c, br}, st)
}
