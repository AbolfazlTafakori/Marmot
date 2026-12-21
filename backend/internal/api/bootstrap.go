package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"sync/atomic"
	"time"

	"marmot/internal/config"
	"marmot/internal/provision"
	"marmot/internal/serviceprofile"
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
	if v == nil || r.TLS == nil {
		if r.Method == http.MethodGet {
			writeJSON(w, 200, map[string]any{"plans": []provision.Plan{}, "revision": ""})
			return
		}

		writeError(w, 403, "disabled", "HTTPS installation unavailable")
		return
	}
	if r.Method != http.MethodGet {
		if !b.busy.CompareAndSwap(false, true) {
			writeError(w, 409, "busy", "another installation is active")
			return
		}
		defer b.busy.Store(false)
	}
	self := s.cfg.Node.Config().Node.ID
	plans, err := s.cfg.Store.DeploymentPlans(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	snapshot := *v
	snapshot.Plans = slices.Clone(v.Plans)
	editable := []string{}
	for _, raw := range plans {
		var p provision.Plan
		if json.Unmarshal(raw, &p) != nil || p.Validate(self) != nil {
			writeError(w, 409, "invalid_plan", "saved plan no longer valid")
			return
		}
		if _, err := v.Find(p.ID, v.Revision); err == nil {
			writeError(w, 409, "conflict", "duplicate local and panel plan")
			return
		}
		snapshot.Plans = append(snapshot.Plans, p)
		editable = append(editable, p.ID)
	}
	if len(plans) > 0 {
		raw, _ := json.Marshal(plans)
		snapshot.Revision = fmt.Sprintf("%x", sha256.Sum256(append([]byte(v.Revision), raw...)))
	}
	v = &snapshot
	groups, versions, err := s.deployed(r.Context(), v)
	if err != nil {
		s.internal(w, err)
		return
	}
	pending, err := s.cfg.Store.PendingDeployment(r.Context())
	if err != nil {
		s.internal(w, err)
		return
	}
	if len(pending) > 0 && r.Method != http.MethodGet {
		writeError(w, 409, "recovery", "pending rollback")
		return
	}
	editable = slices.DeleteFunc(editable, func(id string) bool { return versions[id] != "" })
	if r.Method == http.MethodGet {
		if v.Plans == nil {
			v.Plans = []provision.Plan{}
		}
		widths := map[string]int{}
		for i := range v.Plans {
			plan := &v.Plans[i]
			widths[plan.ID] = plan.PortWidth()
		}
		var modes, devices []string
		for _, m := range provision.Modes() {
			if (provision.Plan{Mode: m}).RequiresDevice() {
				devices = append(devices, m)
				if !v.AllowDevices {
					continue
				}
			}
			modes = append(modes, m)
		}
		writeJSON(w, 200, map[string]any{"widths": widths, "installed": versions, "candidate": v.Digest, "pending": len(pending) > 0, "plans": v.Plans, "revision": v.Revision, "editable": editable, "modes": modes, "devices": devices, "managed": serviceprofile.Modes()})
		return
	}
	if r.Method == http.MethodPut {
		var req struct {
			Revision string         `json:"revision"`
			Plan     provision.Plan `json:"plan"`
			Delete   bool           `json:"delete"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
			writeError(w, 400, "bad_request", "invalid plan")
			return
		}
		if req.Revision != v.Revision {
			writeError(w, 409, "plan_changed", "review plans again")
			return
		}
		if err := req.Plan.Validate(self); err != nil {
			writeError(w, 422, "invalid_plan", err.Error())
			return
		}
		if !req.Delete && req.Plan.RequiresDevice() && !v.AllowDevices {
			writeError(w, 403, "disabled", "device management disabled")
			return
		}
		id := req.Plan.ID
		if !slices.Contains(editable, id) {
			if _, err := v.Find(id, v.Revision); err == nil || req.Delete || len(v.Plans) >= 64 {
				writeError(w, 409, "conflict", "reserved plan or capacity reached")
				return
			}
		}
		raw, _ := json.Marshal(req.Plan)
		action := "fleet.plan.save"
		if req.Delete {
			raw = nil
			action = "fleet.plan.delete"
		}
		if err := s.cfg.Store.SaveDeploymentPlan(r.Context(), id, raw); err != nil {
			s.internal(w, err)
			return
		}
		s.audit(r, a, action, id)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var request struct {
		Next     *provision.Plan `json:"reconfigure"`
		Upgrade  bool            `json:"upgrade"`
		ID       string          `json:"id"`
		Revision string          `json:"revision"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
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
	s.runDeployment(w, r, a, v, p, groups[p.ID], request.Upgrade, request.Next)
}

type pendingFleet struct {
	token      string
	deployment provision.Deployment
	s          *Server
	keys       map[string]string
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
			if e == nil || !e.provisional || config.FormatPublicKey(e.key) != key || e.report == nil || !e.report.Running || e.report.Connected != expected[id] || e.report.Sessions < 1 || e.report.Tunnels != p.deployment.Plan.TunnelCount() || e.report.Ready != e.report.Tunnels || p.s.now().Sub(e.seen) > 2*reportPeriod {
				ready = false
				break
			}
		}
		if ready {
			var err error
			if p.token == "" {
				err = p.s.cfg.Store.EnrollGroup(ctx, p.keys)
			} else {
				p.deployment.Keys = p.keys
				err = p.finish(ctx, p.keys)
			}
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
