package frame

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"testing"

	"marmot/internal/crypto"
)

// pipePair returns two record conns joined by an in-memory pipe.
func pipePair(t testing.TB) (*Conn, *Conn) {
	t.Helper()
	a, b := mustID(t), mustID(t)
	ca, cb := net.Pipe()
	resp := crypto.NewResponder(b, func(x []byte) (ed25519.PublicKey, bool) { return a.PublicKey(), true })
	type res struct {
		acc crypto.Accepted
		err error
	}
	done := make(chan res, 1)
	go func() {
		acc, err := resp.Respond(cb, func(ed25519.PublicKey, crypto.Hello) crypto.Welcome { return crypto.Welcome{} })
		done <- res{acc, err}
	}()
	keys, _, err := crypto.Initiate(ca, a, b.PublicKey(), crypto.Hello{NodeID: "a"})
	r := <-done
	if err != nil || r.err != nil {
		t.Fatalf("handshake: %v %v", err, r.err)
	}
	return NewConn(ca, keys), NewConn(cb, r.acc.Ciphers)
}

func mustID(t testing.TB) *crypto.Identity {
	id, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestConnRoundTrip(t *testing.T) {
	a, b := pipePair(t)
	defer a.Close()
	defer b.Close()

	payload := bytes.Repeat([]byte("x"), MaxDataPayload)
	cases := []struct {
		typ  Type
		body []byte
		pad  int
	}{
		{TypePing, Ping{ID: 1, SentUs: 2}.Append(nil), 0},
		{TypeData, append(AppendOffset(nil, 99), payload...), 0},
		{TypeAck, AppendOffset(nil, 7), 100},
		{TypeClose, CloseBody{Code: CloseShutdown, Reason: "bye"}.Append(nil), 0},
	}
	go func() {
		for _, c := range cases {
			if err := a.WriteRecord(c.typ, c.body, c.pad); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for _, c := range cases {
		typ, body, err := b.ReadRecord()
		if err != nil {
			t.Fatal(err)
		}
		if typ != c.typ || !bytes.Equal(body, c.body) {
			t.Fatalf("got %v len %d, want %v len %d", typ, len(body), c.typ, len(c.body))
		}
	}
}

type countWriter struct {
	io.ReadWriteCloser
	sizes []int
}

func (w *countWriter) Write(p []byte) (int, error) {
	w.sizes = append(w.sizes, len(p))
	return w.ReadWriteCloser.Write(p)
}

func TestConnSplashPadding(t *testing.T) {
	ca, cb := net.Pipe()
	defer func() { _ = ca.Close(); _ = cb.Close() }()

	aID, bID := mustID(t), mustID(t)
	resp := crypto.NewResponder(bID, func(x []byte) (ed25519.PublicKey, bool) { return aID.PublicKey(), true })
	done := make(chan crypto.Accepted, 1)
	go func() {
		acc, err := resp.Respond(cb, func(ed25519.PublicKey, crypto.Hello) crypto.Welcome { return crypto.Welcome{} })
		if err == nil {
			done <- acc
		}
	}()
	keys, _, err := crypto.Initiate(ca, aID, bID.PublicKey(), crypto.Hello{NodeID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	acc := <-done

	cw := &countWriter{ReadWriteCloser: ca}
	fc := NewConn(cw, keys)
	fc.SetSplash(2)
	rc := NewConn(cb, acc.Ciphers)

	go func() {
		typ, body, err := rc.ReadRecord()
		if err != nil || typ != TypePing || len(body) != 12 {
			t.Errorf("read ping: typ=%v len=%d err=%v", typ, len(body), err)
			return
		}
		for range 3 {
			typ, body, err := rc.ReadRecord()
			if err != nil || typ != TypeData || len(body) != 12 {
				t.Errorf("read data: typ=%v len=%d err=%v", typ, len(body), err)
				return
			}
		}
	}()

	ping := Ping{ID: 1, SentUs: 2}.Append(nil)
	if err := fc.WriteRecord(TypePing, ping, 0); err != nil {
		t.Fatal(err)
	}
	dataBody := append(AppendOffset(nil, 0), 'a', 'b', 'c', 'd')
	for range 3 {
		if err := fc.WriteRecord(TypeData, dataBody, 0); err != nil {
			t.Fatal(err)
		}
	}
	if cw.sizes[0] >= 100 {
		t.Fatalf("control record unexpectedly splash-padded: %d", cw.sizes[0])
	}
	for i := 1; i <= 2; i++ {
		if cw.sizes[i] < 2+splashMinTarget+tagSize || cw.sizes[i] > 2+splashMaxTarget+tagSize {
			t.Fatalf("splash record %d size %d out of range", i, cw.sizes[i])
		}
	}
	if cw.sizes[3] >= 100 {
		t.Fatalf("post-splash record unexpectedly padded: %d", cw.sizes[3])
	}
}

func TestWriteRecordTooLarge(t *testing.T) {
	a, b := pipePair(t)
	defer a.Close()
	defer b.Close()
	if err := a.WriteRecord(TypeData, make([]byte, MaxBody+1), 0); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v", err)
	}
	if err := a.WriteRecord(TypeData, nil, -1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("negative pad: %v", err)
	}
}

func TestRecordWrongKeyRejected(t *testing.T) {
	x, y := pipePair(t)
	defer x.Close()
	defer y.Close()
	_, q := pipePair(t)
	defer q.Close()

	go x.WriteRecord(TypePing, Ping{}.Append(nil), 0)
	var hdr [2]byte
	if _, err := io.ReadFull(y.rw, hdr[:]); err != nil {
		t.Fatal(err)
	}
	ct := make([]byte, int(hdr[0])<<8|int(hdr[1]))
	if _, err := io.ReadFull(y.rw, ct); err != nil {
		t.Fatal(err)
	}
	if _, err := q.keys.Recv.Open(nil, ct); err == nil {
		t.Fatal("record decrypted under another path's key")
	}
}

func TestBodyCodecs(t *testing.T) {
	off, data, err := ParseData(append(AppendOffset(nil, 5), 'h', 'i'))
	if err != nil || off != 5 || string(data) != "hi" {
		t.Fatalf("data: %d %q %v", off, data, err)
	}
	if v, err := ParseAck(AppendOffset(nil, 9)); err != nil || v != 9 {
		t.Fatalf("ack %d %v", v, err)
	}
	a := Activate{Offset: 1 << 40, Epoch: 3}
	if got, err := ParseActivate(a.Append(nil)); err != nil || got != a {
		t.Fatalf("activate %+v %v", got, err)
	}
	c := CloseBody{Code: 2, Reason: string(bytes.Repeat([]byte("r"), 300))}
	got, err := ParseClose(c.Append(nil))
	if err != nil || got.Code != 2 || len(got.Reason) != 255 {
		t.Fatalf("close %+v %v", got, err)
	}
	for _, bad := range [][]byte{nil, {1}, {0, 0, 5, 'a'}} {
		if _, err := ParseClose(bad); err == nil {
			t.Fatalf("ParseClose(%v) ok", bad)
		}
	}
	if TypeData.String() != "DATA" || Type(0x99).String() != "TYPE(0x99)" {
		t.Fatal("Type.String")
	}
}

func FuzzBodies(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 1, 2, 3, 4, 5})
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _, _ = ParseData(b)
		_, _ = ParseAck(b)
		_, _ = ParsePing(b)
		_, _ = ParseActivate(b)
		if c, err := ParseClose(b); err == nil {
			if !bytes.Equal(c.Append(nil), b) {
				t.Fatal("close re-encode mismatch")
			}
		}
	})
}

func BenchmarkWriteReadRecord(b *testing.B) {
	x, y := pipePair(b)
	defer x.Close()
	defer y.Close()
	body := append(AppendOffset(nil, 0), make([]byte, MaxDataPayload)...)
	go func() {
		for {
			if _, _, err := y.ReadRecord(); err != nil {
				return
			}
		}
	}()
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := x.WriteRecord(TypeData, body, 0); err != nil {
			b.Fatal(err)
		}
	}
}

// TestWriteRecords checks that records sealed in place and written together
// read back like separately written ones, and mix with WriteRecord.
func TestWriteRecords(t *testing.T) {
	a, b := pipePair(t)
	defer a.Close()
	defer b.Close()
	go func() {
		var types []Type
		var bufs [][]byte
		for i := range 5 {
			buf := make([]byte, RecordHead+i+1, RecordHead+i+1+RecordTail)
			for j := range i + 1 {
				buf[RecordHead+j] = byte(i)
			}
			types, bufs = append(types, TypePacket), append(bufs, buf)
		}
		if err := a.WriteRecords(types, bufs); err != nil {
			t.Error(err)
		}
		if err := a.WriteRecords(types[:1], [][]byte{make([]byte, RecordHead+MaxBody+1, RecordHead+MaxBody+1+RecordTail)}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("oversized record: %v", err)
		}
		if err := a.WriteRecord(TypePacket, []byte("last"), 7); err != nil {
			t.Error(err)
		}
	}()
	for i := range 5 {
		typ, body, err := b.ReadRecord()
		if err != nil || typ != TypePacket || !bytes.Equal(body, bytes.Repeat([]byte{byte(i)}, i+1)) {
			t.Fatalf("record %d: %v %x %v", i, typ, body, err)
		}
	}
	if _, body, err := b.ReadRecord(); err != nil || string(body) != "last" {
		t.Fatalf("%q %v", body, err)
	}
}
