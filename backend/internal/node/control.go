package node

import (
	"context"
	"encoding/hex"
	"math"
	"sync"
	"time"

	"marmot/internal/controller"
	"marmot/internal/mesh"
	"marmot/internal/session"
)

// controlEvery is the controller's tick (ADR-0015).
const controlEvery = time.Second

// Candidate preferences handed to the mesh planners: lower is tried first
// among equally diverse routes.
const (
	prefUnmeasured = 100
	prefMaxScore   = 999
	prefDemoted    = 1000
)

// dialLog collects dial and handshake results of direct routes for the
// controller between ticks.
type dialLog struct {
	mu      sync.Mutex
	samples []controller.DialSample
}

const maxDialSamples = 1024

func (d *dialLog) add(c mesh.Candidate, ok bool) {
	if c.Relayed() {
		return
	}
	d.mu.Lock()
	if len(d.samples) < maxDialSamples {
		d.samples = append(d.samples, controller.DialSample{Transport: c.Transport, Remote: c.Remote.Addr(), OK: ok})
	}
	d.mu.Unlock()
}

func (d *dialLog) take() []controller.DialSample {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.samples
	d.samples = nil
	return out
}

// sessionKey uniquely names a session (scoped by TunnelID when present) for
// the controller and in status so two tunnels on the same peer never collide.
func sessionKey(s session.PeerSession) string {
	id := s.ID()
	short := hex.EncodeToString(id[:])
	if tid := s.TunnelID(); tid != "" {
		return string(tid) + ":" + short
	}
	return short
}

// controlState is what the control loop remembers between ticks and what
// status reads. Guarded by Node.ctlMu.
type controlState struct {
	scores  map[string]map[uint64]controller.PathScore // by session key, path id
	health  map[controller.Membership]float64
	fec     map[string]int
	demoted map[string]time.Time
}

// controlLoop runs the adaptive controller until ctx ends.
func (n *Node) controlLoop(ctx context.Context) {
	defer n.wg.Done()
	ctl := controller.New()
	t := time.NewTicker(controlEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n.controlTick(ctl, time.Now())
	}
}

// controlTick gathers one snapshot, asks the controller and applies what
// it decides.
func (n *Node) controlTick(ctl *controller.Controller, now time.Time) {
	n.mu.RLock()
	refs := n.liveSessionInventoryLocked()
	cfg := n.cfg
	fec := n.cfg.FEC
	n.mu.RUnlock()
	in := controller.Input{Now: now, Dials: n.dials.take(),
		FEC: controller.FECPolicy{Mode: fec.Mode, Data: fec.DataShards, MaxParity: fec.MaxParityShards}}
	byKey := map[string]sessionRef{}
	for _, r := range refs {
		if r.s.Version() != 2 {
			continue // v1 has one active path and no FEC: nothing to tune
		}
		key := sessionKey(r.s)
		byKey[key] = r
		paths := r.s.Stats().Paths
		for i := range paths {
			p := &paths[i]
			in.Paths = append(in.Paths, controller.PathSample{
				Tunnel: r.tunnelID, Session: key, Peer: r.s.Peer(), PathID: p.ID, Profile: p.Meta.Profile, Transport: p.Meta.Transport, Local: p.Meta.Local, Remote: p.Meta.Remote,
				Relayed: isRelayed(p.Meta), Datagram: p.Datagram, RTT: p.RTT, RTTVar: p.RTTVar,
				Sent: p.PacketsSent, Lost: p.PacketsLost, Recovered: p.Recovered,
				Recv: p.PacketsRecv, RecvSpan: p.RecvSpan,
			})
		}
	}
	out := ctl.Decide(in)
	// Decisions are valid only for the snapshot sampled above. Do not
	// publish scores or preferences from a retired generation.
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.cfg != cfg || !n.snapshotCurrentLocked(refs) {
		return
	}

	n.ctlMu.Lock()
	prevFEC, prevDemoted := n.ctl.fec, n.ctl.demoted
	n.ctl = controlState{scores: map[string]map[uint64]controller.PathScore{}, health: out.Health,
		fec: map[string]int{}, demoted: out.Demoted}
	for ref, sc := range out.Scores {
		if n.ctl.scores[ref.Session] == nil {
			n.ctl.scores[ref.Session] = map[uint64]controller.PathScore{}
		}
		n.ctl.scores[ref.Session][ref.PathID] = sc
	}
	for key, d := range out.Sessions {
		n.ctl.fec[key] = d.FECParity
	}
	n.ctlMu.Unlock()

	for key, d := range out.Sessions {
		r := byKey[key]
		ceiling := 0
		if r.owner != nil && r.owner.cfg.Policy.AdaptiveLanes {
			ceiling = r.owner.cfg.Policy.TargetActiveLanes
		}
		if !r.tuneCurrent(session.Tuning{Now: now, LaneCeiling: ceiling, Ranks: d.Ranks, FECData: d.FECData, FECParity: d.FECParity}) {
			continue
		}
		if prev, ok := prevFEC[key]; d.FECParity != prev && (ok || d.FECParity > 0) {
			n.log.Info("fec level", "peer", r.s.Peer(), "session", key, "parity", d.FECParity, "data", d.FECData)
		}
	}
	for _, rp := range out.Replace {
		if r := byKey[rp.Session]; r.link != nil {
			n.log.Info("replacing lossy path", "peer", rp.Peer, "path", rp.PathID)
			r.link.requestReplace(r.s, rp.PathID)
		}
	}
	for t, until := range out.Demoted {
		if _, was := prevDemoted[t]; !was {
			n.log.Warn("transport demoted: it fails on several peer addresses", "transport", t, "until", until)
		}
	}
	for t := range prevDemoted {
		if _, still := out.Demoted[t]; !still {
			n.log.Info("transport demotion lifted", "transport", t)
		}
	}
	samples := make(map[controller.Membership][]controller.PathSample)
	for i := range in.Paths {
		p := &in.Paths[i]
		key := controller.Membership{Tunnel: p.Tunnel, Peer: p.Peer}
		samples[key] = append(samples[key], *p)
	}
	preferences := make(map[controller.Membership]func(mesh.Candidate) int)
	for k, ps := range samples {
		preferences[k] = preference(now, out.Demoted, routeScores(ps, out.Scores))
	}
	fallback := preference(now, out.Demoted, nil)
	sampled := make(map[*peerLink]session.PeerSession, len(refs))
	for _, r := range refs {
		if r.link != nil {
			sampled[r.link] = r.s
		}
	}
	assign := func(l *peerLink) {
		pref := preferences[controller.Membership{Tunnel: l.deps.tunnelID, Peer: l.id}]
		if pref == nil {
			pref = fallback
		}
		l.setPreference(sampled[l], pref)
	}
	for _, l := range n.links {
		assign(l)
	}
	for _, tr := range n.tunnels {
		if !tr.enabled {
			continue
		}
		for _, l := range tr.links {
			assign(l)
		}
	}
}

// Caller holds n.mu for the full check and application.
func (n *Node) snapshotCurrentLocked(refs []sessionRef) bool {
	if !n.running {
		return false
	}
	liveRefs := n.liveSessionInventoryLocked()
	if len(liveRefs) != len(refs) {
		return false
	}
	current := make(map[sessionRef]bool, len(refs))
	for _, r := range liveRefs {
		current[r] = true
	}
	for _, r := range refs {
		if !current[r] {
			return false
		}
	}
	return true
}

func (r sessionRef) tuneCurrent(t session.Tuning) bool {
	if r.link != nil {
		r.link.mu.Lock()
		defer r.link.mu.Unlock()
		if r.link.sess != r.s {
			return false
		}
	}
	if !live(r.s) {
		return false
	}
	r.s.Tune(t)
	return true
}

// liveSessions lists every live session from the single authoritative
// inventory (legacy links, active tunnel links, and inbound acceptor).
func (n *Node) liveSessions() []sessionRef {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.liveSessionInventoryLocked()
}

// Keep source-specific measurements separate. Also store a wildcard
// score for candidates that let the OS choose their local address.
func routeScores(paths []controller.PathSample, scores map[controller.PathRef]controller.PathScore) map[mesh.Route]float64 {
	out := map[mesh.Route]float64{}
	record := func(k mesh.Route, v float64) {
		if prev, seen := out[k]; !seen || v < prev {
			out[k] = v
		}
	}
	for i := range paths {
		p := &paths[i]
		if p.Relayed {
			continue
		}
		sc, ok := scores[controller.PathRef{Session: p.Session, Peer: p.Peer, PathID: p.PathID}]
		if !ok {
			continue
		}
		k := routeOf(session.PathMeta{Profile: p.Profile, Transport: p.Transport, Local: p.Local, Remote: p.Remote})
		if !k.Remote.IsValid() {
			continue
		}
		record(k, sc.Score)
		record(mesh.Route{Profile: k.Profile, Transport: k.Transport, Remote: k.Remote}, sc.Score)
	}
	return out
}

// preference ranks candidates for the planners: by the measured score of
// the same route, unmeasured ones in the middle, a demoted transport
// after all of them.
func preference(now time.Time, demoted map[string]time.Time, scores map[mesh.Route]float64) func(mesh.Candidate) int {
	return func(c mesh.Candidate) int {
		p := prefUnmeasured
		if s, ok := scores[c.Route()]; ok {
			p = int(math.Min(s, prefMaxScore))
		}
		if until, ok := demoted[c.Transport]; ok && now.Before(until) {
			p += prefDemoted
		}
		return p
	}
}

// healthWeight scales a peer's configured weight by the controller's
// health factor; weights are multiplied by 10 to keep the scale fine.
func healthWeight(weight int, health float64, known bool) int {
	if weight <= 0 {
		return 0
	}
	if !known {
		health = 1
	}
	return max(1, int(math.Round(float64(weight)*health*10)))
}
