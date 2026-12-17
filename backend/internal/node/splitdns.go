package node

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/socks5"
)

const (
	defaultTunnelDNS = "1.1.1.1:53"
	defaultDirectDNS = "9.9.9.9:53"
	splitDNSTimeout  = 4 * time.Second
)

type splitRouting struct {
	dnsUpstream    netip.AddrPort
	directUpstream netip.AddrPort
	directDomains  []string
	directCIDRs    []netip.Prefix
}

func parseSplitRouting(s config.SOCKS5) splitRouting {
	up := netip.MustParseAddrPort(defaultTunnelDNS)
	if s.DNSUpstream != "" {
		if ap, err := netip.ParseAddrPort(s.DNSUpstream); err == nil {
			up = ap
		}
	}
	dup := netip.MustParseAddrPort(defaultDirectDNS)
	if s.DirectUpstream != "" {
		if ap, err := netip.ParseAddrPort(s.DirectUpstream); err == nil {
			dup = ap
		}
	}
	var doms []string
	for _, d := range s.DirectDomains {
		clean := strings.ToLower(strings.Trim(strings.TrimSpace(d), "."))
		if clean != "" {
			doms = append(doms, clean)
		}
	}
	var cidrs []netip.Prefix
	for _, c := range s.DirectCIDRs {
		if p, err := netip.ParsePrefix(c); err == nil {
			cidrs = append(cidrs, p)
		}
	}
	return splitRouting{
		dnsUpstream:    up,
		directUpstream: dup,
		directDomains:  doms,
		directCIDRs:    cidrs,
	}
}

func (sr splitRouting) isDirectDomain(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return false
	}
	for _, suffix := range sr.directDomains {
		if h == suffix || strings.HasSuffix(h, "."+suffix) {
			return true
		}
	}
	return false
}

func (sr splitRouting) isDirectIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	u := ip.Unmap()
	for _, p := range sr.directCIDRs {
		if p.Contains(u) {
			return true
		}
	}
	return false
}

func (sr splitRouting) isDirectAddr(dst socks5.Addr) bool {
	if dst.IP.IsValid() {
		return sr.isDirectIP(dst.IP)
	}
	return sr.isDirectDomain(dst.Host)
}

// extractDNSQName reads the first QNAME from a raw DNS query message (RFC 1035 §4.1.2).
func extractDNSQName(pkt []byte) string {
	if len(pkt) < 12 {
		return ""
	}
	qdcount := binary.BigEndian.Uint16(pkt[4:6])
	if qdcount == 0 {
		return ""
	}
	pos := 12
	var labels []string
	for pos < len(pkt) {
		l := int(pkt[pos])
		pos++
		if l == 0 {
			return strings.Join(labels, ".")
		}
		if l&0xC0 != 0 || pos+l > len(pkt) {
			return ""
		}
		labels = append(labels, string(pkt[pos:pos+l]))
		pos += l
	}
	return ""
}

// splitDNSServer serves a local UDP DNS stub resolver: domestic DirectDomains
// go to directUpstream locally; all other queries ride inside a tunneled TCP
// exit stream to dnsUpstream on the remote exit node so DNS never leaks locally.
type splitDNSServer struct {
	n        *Node
	tunnelID core.NodeID
	uc       *net.UDPConn
	sr       splitRouting
	log      *slog.Logger
	ctx      context.Context
	end      context.CancelFunc
	wg       sync.WaitGroup
}

func startSplitDNS(n *Node, tunnelID core.NodeID, listen netip.AddrPort, sr splitRouting, log *slog.Logger) (*splitDNSServer, error) {
	uc, err := net.ListenUDP("udp", net.UDPAddrFromAddrPort(listen))
	if err != nil {
		return nil, err
	}
	ctx, end := context.WithCancel(context.Background())
	srv := &splitDNSServer{n: n, tunnelID: tunnelID, uc: uc, sr: sr, log: log, ctx: ctx, end: end}
	srv.wg.Add(1)
	go srv.loop()
	log.Info("split-dns listening", "addr", uc.LocalAddr().String(), "tunnel_upstream", sr.dnsUpstream.String())
	return srv, nil
}

func (s *splitDNSServer) Addr() netip.AddrPort {
	return s.uc.LocalAddr().(*net.UDPAddr).AddrPort()
}

func (s *splitDNSServer) Close() error {
	s.end()
	err := s.uc.Close()
	s.wg.Wait()
	return err
}

func (s *splitDNSServer) loop() {
	defer s.wg.Done()
	buf := make([]byte, 4096)
	for {
		n, from, err := s.uc.ReadFromUDPAddrPort(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) || s.ctx.Err() != nil {
				return
			}
			continue
		}
		q := make([]byte, n)
		copy(q, buf[:n])
		s.wg.Add(1)
		go func(query []byte, client netip.AddrPort) {
			defer s.wg.Done()
			resp, err := s.resolve(query, client)
			if err != nil || len(resp) == 0 {
				return
			}
			_, _ = s.uc.WriteToUDPAddrPort(resp, client)
		}(q, from)
	}
}

func (s *splitDNSServer) resolve(query []byte, client netip.AddrPort) ([]byte, error) {
	ctx, cancel := context.WithTimeout(s.ctx, splitDNSTimeout)
	defer cancel()

	qname := extractDNSQName(query)
	if qname != "" && s.sr.isDirectDomain(qname) {
		return queryDirectUDP(ctx, s.sr.directUpstream, query)
	}
	return s.queryOverTunnelTCP(ctx, query, client)
}

func queryDirectUDP(ctx context.Context, upstream netip.AddrPort, query []byte) ([]byte, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "udp", upstream.String())
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(dl)
	}
	if _, err := c.Write(query); err != nil {
		return nil, err
	}
	resp := make([]byte, 4096)
	n, err := c.Read(resp)
	if err != nil {
		return nil, err
	}
	return resp[:n], nil
}

// queryOverTunnelTCP forwards a DNS packet over RFC 1035 §4.2.2 TCP framing
// (2-byte big-endian length prefix) through the exit tunnel to dnsUpstream.
func (s *splitDNSServer) queryOverTunnelTCP(ctx context.Context, query []byte, client netip.AddrPort) ([]byte, error) {
	dst := socks5.Addr{IP: s.sr.dnsUpstream.Addr(), Port: s.sr.dnsUpstream.Port()}
	st, err := (exitOpener{n: s.n, tunnelID: s.tunnelID}).openTunnel(ctx, core.ProtoTCP, dst, client)
	if err != nil {
		return nil, err
	}
	defer func() { _ = st.Close() }()

	frame := make([]byte, 2+len(query))
	binary.BigEndian.PutUint16(frame[:2], uint16(len(query)))
	copy(frame[2:], query)
	if _, err := st.Write(frame); err != nil {
		return nil, err
	}
	var hdr [2]byte
	if _, err := io.ReadFull(st, hdr[:]); err != nil {
		return nil, err
	}
	respLen := int(binary.BigEndian.Uint16(hdr[:]))
	if respLen == 0 || respLen > 65535 {
		return nil, errors.New("split-dns: invalid response length")
	}
	resp := make([]byte, respLen)
	if _, err := io.ReadFull(st, resp); err != nil {
		return nil, err
	}
	return resp, nil
}
