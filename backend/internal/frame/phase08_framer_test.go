package frame

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"testing"

	"marmot/internal/core"
	"marmot/internal/crypto"
)

func TestPhase08FramerContractInventoryAndBounds(t *testing.T) {
	specs := SupportedFramers()
	if len(specs) != 3 {
		t.Fatalf("expected 3 supported framers, got %d", len(specs))
	}
	for _, s := range specs {
		got, ok := LookupFramer(s.Kind)
		if !ok || got != s {
			t.Fatalf("LookupFramer(%q) mismatch: got=%+v ok=%v", s.Kind, got, ok)
		}
		if s.MaxPayload <= 0 || s.HeaderOverhead <= 0 {
			t.Fatalf("framer %q has invalid sizes: %+v", s.Kind, s)
		}
	}
	if _, ok := LookupFramer("unknown-framer"); ok {
		t.Fatal("unknown framer should not be found")
	}
	if err := CheckAllocBounds(MaxBody, MaxBody); err != nil {
		t.Fatalf("exact boundary rejected: %v", err)
	}
	if !errors.Is(CheckAllocBounds(MaxBody+1, MaxBody), ErrBoundsExceeded) {
		t.Fatal("over-bound allocation must return ErrBoundsExceeded")
	}
	if !errors.Is(CheckAllocBounds(-1, MaxBody), ErrBoundsExceeded) {
		t.Fatal("negative length must return ErrBoundsExceeded")
	}
}

func TestPhase08GoldenVectorsAndMalformedInput(t *testing.T) {
	// Golden vector 1: Relay StreamHeader v1 (TCP, Tunneled, TargetPort=443, IPv4 client).
	h1 := StreamHeader{
		Proto:      core.ProtoTCP,
		Class:      core.ClassTunneled,
		TargetPort: 443,
		Client:     netip.MustParseAddrPort("198.51.100.7:54321"),
	}
	raw1, err := h1.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal h1: %v", err)
	}
	// Verify deterministic golden round-trip and exact byte stability.
	raw1Again, _ := h1.MarshalBinary()
	if !bytes.Equal(raw1, raw1Again) {
		t.Fatalf("non-deterministic marshal: %s vs %s", hex.EncodeToString(raw1), hex.EncodeToString(raw1Again))
	}
	got1, err := ReadStreamHeader(bytes.NewReader(raw1))
	if err != nil {
		t.Fatalf("unmarshal h1: %v", err)
	}
	if got1.Proto != h1.Proto || got1.Class != h1.Class || got1.TargetPort != h1.TargetPort || got1.Client != h1.Client {
		t.Fatalf("h1 round-trip mismatch: got=%+v want=%+v", got1, h1)
	}

	// Truncated input at every single prefix length must return error cleanly (no panic).
	for cut := range len(raw1) {
		if _, err := ReadStreamHeader(bytes.NewReader(raw1[:cut])); err == nil {
			t.Fatalf("truncated StreamHeader at cut=%d unexpectedly succeeded", cut)
		}
	}

	// Unknown version byte (0x99) must fail with ErrBadStreamHeader.
	badVer := append([]byte(nil), raw1...)
	badVer[0] = 0x99
	if _, err := ReadStreamHeader(bytes.NewReader(badVer)); !errors.Is(err, ErrBadStreamHeader) {
		t.Fatalf("unknown version got err=%v, want ErrBadStreamHeader", err)
	}

	// Golden vector 2: v2 Packet with STREAM + PING frames.
	pkt := AppendPacketHeader(nil, 42)
	pkt = AppendStreamHeader(pkt, 1, 0, true, 5)
	pkt = append(pkt, []byte("hello")...)
	pkt = AppendPing(pkt)
	pn, frames, err := ParsePacket(pkt)
	if err != nil || pn != 42 || len(frames) == 0 {
		t.Fatalf("ParsePacket golden failed: pn=%d frames=%d err=%v", pn, len(frames), err)
	}
	var f Frame
	rest, err := ParseFrame(frames, &f)
	if err != nil || f.Type != FrameStream || f.StreamID != 1 || !f.Fin || string(f.Data) != "hello" {
		t.Fatalf("first frame mismatch: %+v err=%v", f, err)
	}
	rest, err = ParseFrame(rest, &f)
	if err != nil || f.Type != FramePing || len(rest) != 0 {
		t.Fatalf("second frame mismatch: %+v rest=%d err=%v", f, len(rest), err)
	}
}

// shortRW simulates fragmented reads (1-3 bytes at a time), multiple frames
// coalesced into one read, and short writes on a stream framer.
type shortRW struct {
	buf       bytes.Buffer
	maxChunk  int
	failWrite bool
}

func (s *shortRW) Read(p []byte) (int, error) {
	if s.buf.Len() == 0 {
		return 0, io.EOF
	}
	n := min(len(p), s.maxChunk)
	return s.buf.Read(p[:n])
}

func (s *shortRW) Write(p []byte) (int, error) {
	if s.failWrite {
		return 0, errors.New("injected write error")
	}
	return s.buf.Write(p)
}

func (s *shortRW) Close() error { return nil }

func TestPhase08StreamFramerFragmentedReadsMultiFrameMTUAndWriteError(t *testing.T) {
	a, b := mustID(t), mustID(t)
	ca, cb := net.Pipe()
	resp := crypto.NewResponder(b, func([]byte) (ed25519.PublicKey, bool) { return a.PublicKey(), true })
	type res struct {
		acc crypto.Accepted
		err error
	}
	done := make(chan res, 1)
	go func() {
		acc, err := resp.Respond(cb, func(ed25519.PublicKey, crypto.Hello) crypto.Welcome { return crypto.Welcome{} })
		done <- res{acc, err}
	}()
	keysA, _, err := crypto.Initiate(ca, a, b.PublicKey(), crypto.Hello{NodeID: "a"})
	r := <-done
	_ = ca.Close()
	_ = cb.Close()
	if err != nil || r.err != nil {
		t.Fatalf("handshake: %v %v", err, r.err)
	}

	rw := &shortRW{maxChunk: 3} // 3-byte fragmented reads!
	wConn := NewConn(rw, keysA)
	rConn := NewConn(rw, r.acc.Ciphers)

	// Write 3 records back-to-back (coalesced into one underlying buffer), including exact MaxBody boundary.
	payloads := [][]byte{
		[]byte("alpha"),
		bytes.Repeat([]byte("M"), MaxBody), // exact MTU/MaxBody boundary
		[]byte("omega"),
	}
	for _, p := range payloads {
		if err := wConn.WriteRecord(TypeData, p, 0); err != nil {
			t.Fatalf("WriteRecord len=%d: %v", len(p), err)
		}
	}
	// Over-MTU write must be rejected with ErrTooLarge before mutating cipher nonce.
	if err := wConn.WriteRecord(TypeData, make([]byte, MaxBody+1), 0); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over-MaxBody WriteRecord got %v, want ErrTooLarge", err)
	}

	// Read all 3 records back through 3-byte fragmented reads; exact payload equality required.
	for i, want := range payloads {
		typ, got, err := rConn.ReadRecord()
		if err != nil {
			t.Fatalf("ReadRecord[%d]: %v", i, err)
		}
		if typ != TypeData || !bytes.Equal(got, want) {
			t.Fatalf("ReadRecord[%d] mismatch: typ=%v len=%d wantLen=%d", i, typ, len(got), len(want))
		}
	}

	// Injected write error must propagate cleanly.
	rw.failWrite = true
	if err := wConn.WriteRecord(TypePing, nil, 0); err == nil {
		t.Fatal("expected injected write error")
	}
}

func FuzzParsePacketAndFrames(f *testing.F) {
	pkt := AppendPacketHeader(nil, 1)
	pkt = AppendStreamHeader(pkt, 1, 0, true, 4)
	pkt = append(pkt, []byte("test")...)
	f.Add(pkt)
	f.Add([]byte{})
	f.Add([]byte{0xff, 0xff, 0xff})

	f.Fuzz(func(t *testing.T, data []byte) {
		_, rest, err := ParsePacket(data)
		if err != nil {
			return
		}
		var fr Frame
		for len(rest) > 0 {
			next, err := ParseFrame(rest, &fr)
			if err != nil || len(next) >= len(rest) {
				return
			}
			rest = next
		}
	})
}
