package core

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

// TestPipeHalfCloseServerRespondsAfterEOF proves that Pipe propagates a clean
// EOF as CloseWrite on half-close-capable connections (like *net.TCPConn and v2
// streams) so a server that waits for client EOF before writing a large
// response succeeds completely.
func TestPipeHalfCloseServerRespondsAfterEOF(t *testing.T) {
	// Backend server: reads until client EOF, then writes 256 KiB and closes.
	wantResp := bytes.Repeat([]byte("half-close-response-chunk-012345"), 8192) // 256 KiB
	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srvLn.Close()

	srvErr := make(chan error, 1)
	go func() {
		c, err := srvLn.Accept()
		if err != nil {
			srvErr <- err
			return
		}
		defer c.Close()
		req, err := io.ReadAll(c)
		if err != nil {
			srvErr <- err
			return
		}
		if string(req) != "send-after-eof" {
			srvErr <- io.ErrUnexpectedEOF
			return
		}
		_, err = c.Write(wantResp)
		srvErr <- err
	}()

	// Proxy listener using core.Pipe between client TCPConn and backend TCPConn.
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()

	go func() {
		in, err := proxyLn.Accept()
		if err != nil {
			return
		}
		out, err := net.Dial("tcp", srvLn.Addr().String())
		if err != nil {
			_ = in.Close()
			return
		}
		Pipe(in, out)
	}()

	cli, err := net.DialTimeout("tcp", proxyLn.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	_ = cli.SetDeadline(time.Now().Add(5 * time.Second))

	if _, err := cli.Write([]byte("send-after-eof")); err != nil {
		t.Fatal(err)
	}
	if err := cli.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(cli)
	if err != nil {
		t.Fatalf("client read after CloseWrite failed: %v (got %d/%d bytes)", err, len(got), len(wantResp))
	}
	if !bytes.Equal(got, wantResp) {
		t.Fatalf("response mismatch: got %d bytes, want %d bytes", len(got), len(wantResp))
	}
	if err := <-srvErr; err != nil {
		t.Fatalf("server error: %v", err)
	}
}
