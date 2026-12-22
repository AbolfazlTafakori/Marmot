package node

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func localPair(t *testing.T, carrier string, count, lanes int, origins [2]uint16) (uint16, uint16, func() bool) {
	n, _, a, b := startTrafficLab(t, origins[0], origins[1], carrier, count, lanes, true)
	t.Cleanup(func() {
		if n == nil {
			return
		}
		n.mu.RLock()
		defer n.mu.RUnlock()
		for _, tr := range n.tunnels {
			if link := tr.links["exit-r14"]; link != nil {
				if sess := link.session(); sess != nil {
					st := sess.Stats()
					t.Logf("native tx=%d rx=%d evictions=%d rejects=%d", st.DatagramsSent, st.DatagramsRecv, st.DatagramQueueEvictions, st.DatagramQueueRejects)
				}
			}
		}
	})
	check := func() bool {
		ts := n.Tunnels()
		if len(ts) != count {
			return false
		}
		for _, x := range ts {
			if x.ActiveLanes != lanes || x.StandbyLanes != 0 {
				return false
			}
		}
		return true
	}
	waitPhase06(t, 8*time.Second, check)
	return a, b, check
}

// The optional Linux lab keeps origin and generator scheduling off the
// node CPUs. Control uses a private temporary directory and stdin EOF.
func isolatedPair(t *testing.T, cpu, carrier string, count, lanes int, origins [2]uint16) (uint16, uint16) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.Command("taskset", "-c", cpu, exe, "-test.v", "-test.run=^TestMixedNodeChild$", "-test.timeout=3m")
	cmd.Env = append(os.Environ(), "GOMAXPROCS=", "MARMOT_PAIR_DIR="+dir, fmt.Sprintf("MARMOT_PAIR_ARGS=%s %d %d %d %d", carrier, count, lanes, origins[0], origins[1]))
	var log bytes.Buffer
	cmd.Stdout = &log
	cmd.Stderr = &log
	stop, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		stop.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
		t.Log(log.String())
	})
	for until := time.Now().Add(20 * time.Second); time.Now().Before(until); {
		select {
		case <-done:
			t.Fatal("node process stopped during setup")
		case <-time.After(20 * time.Millisecond):
		}
		data, err := os.ReadFile(filepath.Join(dir, "ready"))
		if err == nil {
			var a, b uint16
			if _, err = fmt.Sscan(string(data), &a, &b); err == nil {
				return a, b
			}
		}
	}
	t.Fatal("node startup timeout")
	return 0, 0
}

func TestMixedNodeChild(t *testing.T) {
	dir := os.Getenv("MARMOT_PAIR_DIR")
	if dir == "" || os.Getenv("MARMOT_MIXED") != "1" {
		t.Skip("child process only")
	}
	var carrier string
	var count, lanes int
	var origins [2]uint16
	if _, err := fmt.Sscan(os.Getenv("MARMOT_PAIR_ARGS"), &carrier, &count, &lanes, &origins[0], &origins[1]); err != nil {
		t.Fatal(err)
	}
	a, b, check := localPair(t, carrier, count, lanes, origins)
	if err := os.WriteFile(filepath.Join(dir, "ready"), []byte(fmt.Sprintln(a, b)), 0600); err != nil {
		t.Fatal(err)
	}
	var buf [1]byte
	_, _ = os.Stdin.Read(buf[:])
	if !check() {
		t.Error("unexpected lane count after load")
	}
}
