package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marmot/internal/config"
	"marmot/internal/core"
	"marmot/internal/crypto"
)

func TestCarrierTrials(t *testing.T) {
	p := freePort(t)
	f, _ := twoNodes(t, "", fmt.Sprintf("  [[peers.endpoints]]\n  transport = \"tcp\"\n  ports = [%d]", p), "", fmt.Sprintf("[[transport_listen]]\ntransport = \"tcp\"\nport = %d", p))
	cfg, err := config.Parse([]byte(strings.Replace(f.kharejTOML, "[api]", "ipv4_pool = [\"127.0.0.1\"]\n[api]", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.kharej.Reload(cfg.Config); err != nil {
		t.Fatal(err)
	}
	f.waitPeerUp(f.iran, "kharej-01")
	for _, n := range []*Node{f.iran, f.kharej} {
		n.InitTrials(t.TempDir(), func(_ *config.Config, _ int) bool { return true })
	}
	port := int(freePort(t))
	scope := TrialRange{port, port}
	input := TrialRequest{scope, []string{"tcp"}, "both"}
	peer := "kharej-01"
	if _, code := f.iran.RunTrials(t.Context(), peer, input); code != "permission" {
		t.Fatal("default", code)
	}
	if err := f.kharej.AllowTrial("iran-01", scope, true); err != nil {
		t.Fatal(err)
	}
	rows, code := f.iran.RunTrials(t.Context(), peer, input)
	if code != "" || len(rows) != 2 {
		t.Fatal("probe", code, len(rows))
	}
	for _, r := range rows {
		if r.RTT <= 0 || r.BPS <= 0 || r.Port != port {
			t.Fatalf("bad row %+v", r)
		}
	}
	check := func() {
		t.Helper()
		until := time.Now().Add(4 * time.Second)
		for time.Now().Before(until) {
			l, e := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if e == nil {
				l.Close()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("listener leaked")
	}
	check()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); _, _ = f.iran.RunTrials(ctx, peer, input) }()
	time.Sleep(120 * time.Millisecond)
	if _, code := f.iran.RunTrials(ctx, peer, input); code != "busy" {
		t.Fatal("parallel accepted", code)
	}
	f.iran.CancelTrial(peer)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel")
	}
	check()
	time.Sleep(200 * time.Millisecond)
	ss, _ := f.iran.routeSessionsScoped("", []core.NodeID{core.NodeID(peer)}, core.ProtoTCP, core.ClassTunneled, trialHost)
	if len(ss) == 0 {
		t.Fatal("active route lost")
	}
	st, err := ss[0].sess.OpenStream(ctx, trialHeader())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = st.SetReadDeadline(time.Now().Add(3 * time.Second))
	d := json.NewDecoder(st)
	var ack trialReply
	if err = d.Decode(&ack); err != nil || ack.Code != "ready" {
		t.Fatal("control", err, ack.Code)
	}
	if err = json.NewEncoder(st).Encode(trialMessage{TrialRange: scope, Op: "listen", Carrier: "tcp"}); err != nil {
		t.Fatal(err)
	}
	if err = d.Decode(&ack); err != nil || ack.Port != port {
		t.Fatal("port", err, ack.Code)
	}
	_ = ss[0].sess.Close()
	check()
}

func TestOlderCarrierResponder(t *testing.T) {
	binary := os.Getenv("TRIAL_OLD")
	if binary == "" {
		t.Skip("requires baseline binary")
	}
	dir := t.TempDir()
	a, _ := crypto.GenerateIdentity()
	b, _ := crypto.GenerateIdentity()
	if e := b.SaveIdentity(filepath.Join(dir, "identity")); e != nil {
		t.Fatal("identity")
	}
	port := freePort(t)
	conf := fmt.Sprintf("[node]\nid=\"old-01\"\nidentity_key_file=\"unused\"\n[api]\nlisten=\"127.0.0.1:%d\"\n[[transport_listen]]\ntransport=\"tcp\"\nport=%d\n[[peers]]\nid=\"new-01\"\npublic_key=%q\n", freePort(t), port, config.FormatPublicKey(a.PublicKey()))
	if e := os.WriteFile(filepath.Join(dir, "old.toml"), []byte(conf), 0600); e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestOldTrialResponder$")
	cmd.Env = append(os.Environ(), "TRIAL_FIXTURE="+dir)
	cmd.Stdout = os.Stdout
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	waitUntil(t, func() bool { _, e := os.Stat(filepath.Join(dir, "ready")); return e == nil })
	c, e := config.Parse([]byte(fmt.Sprintf("[node]\nid=\"new-01\"\nidentity_key_file=\"unused\"\n[api]\nlisten=\"127.0.0.1:%d\"\n[[peers]]\nid=\"old-01\"\npublic_key=%q\nipv4_pool=[\"127.0.0.1\"]\n[[peers.endpoints]]\ntransport=\"tcp\"\nports=[%d]\n", freePort(t), config.FormatPublicKey(b.PublicKey()), port)))
	if e != nil {
		t.Fatal(e)
	}
	n, e := New(c.Config, a, Options{})
	if e != nil {
		t.Fatal(e)
	}
	n.InitTrials(dir, func(*config.Config, int) bool { return true })
	if e = n.Start(); e != nil {
		t.Fatal(e)
	}
	defer n.Stop()
	waitUntil(t, func() bool { return n.Snapshot().Peers[0].State == PeerUp })
	_, why := n.RunTrials(t.Context(), "old-01", TrialRequest{TrialRange{39000, 39010}, []string{"tcp"}, "forward"})
	if why != "unsupported" {
		t.Fatal("unexpected response", why)
	}
}

func TestTrialRequirements(t *testing.T) {
	r := new(trialRun)
	if _, why := r.options("managed-test", true); why != "managed" {
		t.Fatal("managed carrier mislabeled", why)
	}
}

func TestCarrierTie(t *testing.T) {
	rows := []TrialResult{{Score: 30, Status: "ok"}, {Score: 32, Status: "ok"}}
	if !TrialTie(rows) {
		t.Fatal("overconfident")
	}
	rows[1].Score = 45
	if TrialTie(rows) {
		t.Fatal("not tied")
	}
}
