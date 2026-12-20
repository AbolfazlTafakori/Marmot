package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"marmot/internal/config"
	"marmot/internal/provision"
)

type bootstrapState struct {
	inventory *provision.Inventory
	remote    provision.Remote
	busy      atomic.Bool
}

func (s *Server) loadBootstrap() error {
	path := os.Getenv("MARMOT_BOOTSTRAP")
	if path == "" {
		return nil
	}
	if runtime.GOOS != "linux" || s.cfg.Node.Config().API.TLSCert == "" {
		return errors.New("fleet installation requires a Linux HTTPS controller")
	}
	v, err := provision.Load(path, s.cfg.Node.Config().Node.ID)
	if err != nil {
		return err
	}
	s.bootstrap.inventory = v
	s.bootstrap.remote = provision.SSH{Inventory: v}
	return nil
}

func (s *Server) bootstrapPlans(w http.ResponseWriter, r *http.Request, a *authCtx) {
	w.Header().Set("Cache-Control", "no-store")
	b := &s.bootstrap
	v := b.inventory
	if r.Method == http.MethodGet {
		if v == nil || r.TLS == nil {
			writeJSON(w, 200, map[string]any{"plans": []provision.Plan{}, "revision": ""})
			return
		}
		writeJSON(w, 200, map[string]any{"plans": v.Plans, "revision": v.Revision})
		return
	}
	if v == nil || r.TLS == nil {
		writeError(w, 403, "disabled", "HTTPS installation unavailable")
		return
	}
	var request struct {
		ID       string `json:"id"`
		Revision string `json:"revision"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&request) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, 400, "bad_request", "expected installation ID and revision")
		return
	}
	p, err := v.Find(request.ID, request.Revision)
	if err != nil {
		writeError(w, 409, "plan_changed", "review the installation plan again")
		return
	}
	if !b.busy.CompareAndSwap(false, true) {
		writeError(w, 409, "busy", "another installation is active")
		return
	}
	defer b.busy.Store(false)
	for _, hosts := range [][]provision.Host{p.Entries, p.Exits} {
		for _, h := range hosts {
			s.fleet.mu.RLock()
			exists := s.fleet.entries[h.ID] != nil
			s.fleet.mu.RUnlock()
			if exists {
				writeError(w, 409, "already_enrolled", "node already enrolled")
				return
			}
		}
	}
	s.audit(r, a, "fleet.install.requested", p.ID)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	result := v.Install(ctx, p, b.remote, &pendingFleet{s: s})
	s.audit(r, a, "fleet.install."+result.Stage, p.ID+" "+result.Host)
	for _, id := range result.Unconfirmed {
		s.audit(r, a, "fleet.install.rollback_unconfirmed", id)
	}
	writeJSON(w, 200, result)
}

type pendingFleet struct {
	s    *Server
	keys map[string]string
}

// Reserve accepts reports only for fresh identities. No database changes
// are visible after a failed installation.
func (p *pendingFleet) Reserve(keys map[string]string) error {
	f := p.s.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	added := map[string]*fleetEntry{}
	for id, key := range keys {
		pub, err := config.ParsePublicKey(key)
		if err != nil || pub.Equal(p.s.cfg.Node.PublicKey()) || f.entries[id] != nil {
			return errors.New("identity conflict")
		}
		for _, e := range f.entries {
			if e.key.Equal(pub) {
				return errors.New("duplicate identity")
			}
		}
		added[id] = &fleetEntry{key: pub, nonce: rand.Text(), provisional: true}
	}
	for id, e := range added {
		f.entries[id] = e
	}
	p.keys = keys
	return nil
}

func (p *pendingFleet) Release() {
	f := p.s.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, key := range p.keys {
		if e := f.entries[id]; e != nil && e.provisional && config.FormatPublicKey(e.key) == key {
			delete(f.entries, id)
		}
	}
}

// Commit requires a live session with each configured peer on both sides.
// Multiple lanes to the same host cannot hide a missing backup.
func (p *pendingFleet) Commit(parent context.Context, plan provision.Plan) error {
	ctx, cancel := context.WithTimeout(parent, 95*time.Second)
	defer cancel()
	expected := make(map[string]int, len(p.keys))
	for _, h := range plan.Entries {
		expected[h.ID] = len(plan.Exits)
	}
	for _, h := range plan.Exits {
		expected[h.ID] = len(plan.Entries)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	f := p.s.fleet
	for {
		f.mu.Lock()
		ready := true
		for id, key := range p.keys {
			e := f.entries[id]
			if e == nil || !e.provisional || config.FormatPublicKey(e.key) != key || e.report == nil || !e.report.Running || e.report.Connected != expected[id] || e.report.Sessions < 1 || e.report.Tunnels != 1 || p.s.now().Sub(e.seen) > 2*reportPeriod {
				ready = false
				break
			}
		}
		if ready {
			for _, h := range plan.Entries {
				if f.entries[h.ID].report.Ready != 1 {
					ready = false
					break
				}
			}
		}
		if ready {
			err := p.s.cfg.Store.EnrollGroup(ctx, p.keys)
			if err == nil {
				for id := range p.keys {
					f.entries[id].provisional = false
				}
			}
			f.mu.Unlock()
			return err
		}
		f.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
