package steering

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"marmot/internal/core"
	"marmot/internal/frame"
	"marmot/internal/session"
	"marmot/internal/testports"
)

type recordingOpener struct {
	mu    sync.Mutex
	calls []core.NodeID
}

func (o *recordingOpener) Open(_ context.Context, rule Rule, h frame.StreamHeader) (session.Stream, error) {
	o.mu.Lock()
	o.calls = append(o.calls, rule.TunnelID)
	o.mu.Unlock()
	c1, c2 := net.Pipe()
	go func() {
		defer c2.Close()
		if h.Proto == core.ProtoUDP {
			var hdr [2]byte
			if _, err := io.ReadFull(c2, hdr[:]); err != nil {
				return
			}
			n := int(binary.BigEndian.Uint16(hdr[:]))
			buf := make([]byte, n)
			if _, err := io.ReadFull(c2, buf); err != nil {
				return
			}
			resp := append([]byte(string(rule.TunnelID)+":"), buf...)
			binary.BigEndian.PutUint16(hdr[:], uint16(len(resp)))
			_, _ = c2.Write(append(hdr[:], resp...))
			return
		}
		buf := make([]byte, 256)
		n, err := c2.Read(buf)
		if err != nil {
			return
		}
		_, _ = c2.Write(append([]byte(string(rule.TunnelID)+":"), buf[:n]...))
	}()
	return c1, nil
}

// TestR03TCPAndUDPOnSamePortDifferentTunnelsBothOrders proves R03.3:
// Tunnel A owning TCP on port P and Tunnel B owning UDP on the SAME port P and
// bind address MUST both stay bound and route to their respective tunnels in
// BOTH rule orderings ([A, B] and [B, A]) without silently dropping either.
func TestR03TCPAndUDPOnSamePortDifferentTunnelsBothOrders(t *testing.T) {
	for _, reverseOrder := range []bool{false, true} {
		name := "tcp_then_udp"
		if reverseOrder {
			name = "udp_then_tcp"
		}
		t.Run(name, func(t *testing.T) {
			reserve, release := testports.Group(t)
			sharedPort := reserve()
			op := &recordingOpener{}
			st, err := New(Config{Opener: op, UDPIdleTimeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()

			ruleTCP := Rule{
				TunnelID:   "tun-tcp-a",
				Bind:       "127.0.0.1",
				Port:       sharedPort,
				Class:      core.ClassTunneled,
				Protos:     []core.Proto{core.ProtoTCP},
				TargetPort: 8080,
			}
			ruleUDP := Rule{
				TunnelID:   "tun-udp-b",
				Bind:       "127.0.0.1",
				Port:       sharedPort,
				Class:      core.ClassTunneled,
				Protos:     []core.Proto{core.ProtoUDP},
				TargetPort: 9090,
			}
			rules := []Rule{ruleTCP, ruleUDP}
			if reverseOrder {
				rules = []Rule{ruleUDP, ruleTCP}
			}
			release()
			if err := st.Update(rules); err != nil {
				t.Fatalf("Update failed: %v", err)
			}

			// 1) TCP connection MUST reach tun-tcp-a!
			tc, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", sharedPort), 2*time.Second)
			if err != nil {
				t.Fatalf("TCP dial on shared port failed (TCP rule was silently dropped!): %v", err)
			}
			defer tc.Close()
			_ = tc.SetDeadline(time.Now().Add(2 * time.Second))
			_, _ = tc.Write([]byte("hi"))
			buf := make([]byte, 64)
			n, err := tc.Read(buf)
			if err != nil || string(buf[:n]) != "tun-tcp-a:hi" {
				t.Fatalf("TCP response = %q err=%v, want tun-tcp-a:hi", string(buf[:n]), err)
			}

			// 2) UDP packet MUST reach tun-udp-b!
			uc, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(sharedPort)})
			if err != nil {
				t.Fatalf("UDP dial failed: %v", err)
			}
			defer uc.Close()
			_ = uc.SetDeadline(time.Now().Add(2 * time.Second))
			_, _ = uc.Write([]byte("yo"))
			n, err = uc.Read(buf)
			if err != nil || string(buf[:n]) != "tun-udp-b:yo" {
				t.Fatalf("UDP response = %q err=%v, want tun-udp-b:yo", string(buf[:n]), err)
			}
		})
	}
}
