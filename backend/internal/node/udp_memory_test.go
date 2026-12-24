//go:build linux

package node

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestUDPFlowMemory reports the resident memory of one open UDP flow, both
// nodes and the client included. Two rounds of traffic pass before the
// measurement, so every buffer a flow keeps has been in use.
func TestUDPFlowMemory(t *testing.T) {
	if os.Getenv("MARMOT_MIXED") != "1" {
		t.Skip("isolated capacity lab")
	}
	origins := [2]uint16{mixedOrigin(t, 1), mixedOrigin(t, 2)}
	port, _, _ := localPair(t, "tcp", 1, 1, origins)
	block := bytes.Repeat([]byte{1}, 32768)
	resident := func() int {
		debug.FreeOSMemory()
		b, err := os.ReadFile("/proc/self/statm")
		if err != nil {
			t.Fatal(err)
		}
		pages, err := strconv.Atoi(strings.Fields(string(b))[1])
		if err != nil {
			t.Fatal(err)
		}
		return pages * os.Getpagesize()
	}
	const flows = 10000
	before := resident()
	conns := make([]net.Conn, flows)
	for i := range conns {
		c, err := net.Dial("udp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[i] = c
	}
	for range 2 {
		for i, c := range conns {
			if err := warmMixed(c, true, block, i); err != nil {
				t.Fatalf("flow %d: %v", i, err)
			}
		}
	}
	time.Sleep(time.Second)
	t.Logf("FLOWMEM %.1f KiB per flow", float64(resident()-before)/flows/1024)
}
