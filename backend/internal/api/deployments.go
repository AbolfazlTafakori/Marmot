package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"marmot/internal/config"
	"marmot/internal/provision"
	"marmot/internal/store"
)

func (p *pendingFleet) Begin(ctx context.Context, op provision.Operation) error {
	if !op.Valid(p.s.cfg.Node.Config().Node.ID) {
		return errors.New("unsafe operation")
	}
	raw, err := json.Marshal(op)
	if err != nil {
		return err
	}
	if err := p.s.cfg.Store.BeginDeployment(ctx, op.Token, raw); err != nil {
		return err
	}
	p.token = op.Token
	p.deployment = op.Before
	return nil
}

func (p *pendingFleet) finish(ctx context.Context, keys map[string]string) error {
	raw, err := json.Marshal(p.deployment)
	if err != nil {
		return err
	}
	return p.s.cfg.Store.FinishDeployment(ctx, p.deployment.Plan.ID, p.token, raw, keys)
}

func (p *pendingFleet) Complete(ctx context.Context, op provision.Operation) error {
	if (!op.Upgrade && !op.Renew && op.Next == nil) || op.Token != p.token {
		return errors.New("operation changed")
	}
	if op.Next != nil && op.Before.Plan.MembershipChanged(*op.Next) {
		return p.finishMembers(ctx, op)
	}
	p.deployment.Digest = op.Target
	if op.Live || op.Next != nil {
		p.deployment.Resources = op.Resources
	}
	if op.Next != nil {
		p.deployment.Plan = *op.Next
		p.deployment.Slot = 0
		p.deployment.Alternate = false
	}
	if op.Live {
		p.deployment.Alternate = op.Slot == 1
		p.deployment.Slot = op.Slot
	}
	return p.finish(ctx, nil)
}

func (p *pendingFleet) finishMembers(ctx context.Context, op provision.Operation) error {
	d, err := op.Before.WithMembers(*op.Next, op.Token, p.keys)
	if err != nil {
		return err
	}
	d.Resources = op.Resources
	d.Slot, d.Alternate = op.Slot, op.Slot == 1
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	f := p.s.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	removed := map[string]string{}
	for id, key := range op.Before.Keys {
		if d.Keys[id] == "" {
			removed[id] = key
		}
		e := f.entries[id]
		if e == nil || config.FormatPublicKey(e.key) != key {
			return errors.New("original identity changed")
		}
	}
	for id, key := range p.keys {
		e := f.entries[id]
		if e == nil || !e.provisional || config.FormatPublicKey(e.key) != key {
			return errors.New("new identity changed")
		}
	}
	var cleanup []byte
	if op.Live && len(removed) > 0 {
		cleanup, err = json.Marshal(op)
		if err != nil {
			return err
		}
	}
	if err := p.s.cfg.Store.CommitMembership(ctx, d.Plan.ID, p.token, raw, p.keys, removed, cleanup); err != nil {
		return err
	}
	for id := range removed {
		delete(f.entries, id)
	}
	for id := range p.keys {
		f.entries[id].provisional = false
	}
	p.deployment = d
	return nil
}

// Healthy rotates the challenge after the new instance has passed local
// health. Buffered reports from the previous process cannot satisfy it.
func (p *pendingFleet) Healthy(parent context.Context, h provision.Host, d provision.Deployment) error {
	f := p.s.fleet
	f.mu.Lock()
	e := f.entries[h.ID]
	if e == nil || config.FormatPublicKey(e.key) != d.Keys[h.ID] {
		f.mu.Unlock()
		return errors.New("enrollment changed")
	}
	e.nonce = rand.Text()
	nonce := e.nonce
	e.checking = true
	f.mu.Unlock()
	defer func() { f.mu.Lock(); e.checking = false; f.mu.Unlock() }()
	entry := slices.ContainsFunc(d.Plan.Entries, func(a provision.Host) bool { return a.ID == h.ID })
	want := len(d.Plan.Entries)
	if entry {
		want = len(d.Plan.Exits)
	}
	ctx, cancel := context.WithTimeout(parent, 95*time.Second)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		f.mu.RLock()
		r := e.report
		ready := f.entries[h.ID] == e && e.nonce != nonce && r != nil && r.Running && r.Connected == want && r.Tunnels == d.Plan.TunnelCount() && r.Ready == r.Tunnels
		f.mu.RUnlock()
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func (s *Server) runDeployment(w http.ResponseWriter, r *http.Request, a *authCtx, v *provision.Inventory, p provision.Plan, d provision.Deployment, upgrade bool, next *provision.Plan) {
	b := &s.bootstrap
	var result provision.Result
	tracker := &pendingFleet{s: s}
	action := "fleet.install."
	if upgrade || next != nil {
		action = "fleet.upgrade."
		remote, ok := b.remote.(provision.Updater)
		if !ok || d.Digest == "" || upgrade && d.Digest == v.Digest || len(d.Keys) != len(p.Entries)+len(p.Exits) {
			writeError(w, 409, "no_upgrade", "no matching upgrade")
			return
		}
		var configRemote provision.CertificateRemote
		if next != nil {
			action = "fleet.reconfigure."
			configRemote, ok = b.remote.(provision.CertificateRemote)
			if !ok || upgrade || !d.Plan.CanReplace(*next, s.cfg.Node.Config().Node.ID) {
				writeError(w, 422, "invalid_plan", "preserve existing management identities and roles")
				return
			}
			if next.RequiresDevice() && !v.AllowDevices {
				writeError(w, 403, "disabled", "device management disabled")
				return
			}
		}
		s.fleet.mu.RLock()
		current := true
		busy := ""
		for id, key := range d.Keys {
			e := s.fleet.entries[id]
			if e == nil || config.FormatPublicKey(e.key) != key || e.report == nil || !e.report.Running || s.now().Sub(e.seen) > 2*reportPeriod {
				current = false
				break
			}
			if next != nil && e.report.Streams > 0 {
				busy = id
			}
		}
		s.fleet.mu.RUnlock()
		if !current {
			writeError(w, 409, "unhealthy", "waiting for fresh reports from all original nodes")
			return
		}
		s.audit(r, a, action+"requested", p.ID)
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Minute)
		defer cancel()
		switch {
		case next != nil && d.Plan.MembershipChanged(*next):
			memberRemote, supported := b.remote.(provision.MemberRemote)
			if !supported {
				writeError(w, 409, "unsupported", "membership management unavailable")
				return
			}
			result = v.ChangeMembersWithTraffic(ctx, d, *next, memberRemote, tracker, busy)
		case next != nil:
			result = d.ReconfigureWithTraffic(ctx, *next, configRemote, tracker, busy)
		default:
			result = v.Upgrade(ctx, d, remote, tracker)
		}
	} else {
		if d.Digest != "" {
			writeError(w, 409, "installed", "already installed")
			return
		}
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
		s.audit(r, a, action+"requested", p.ID)
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		result = v.Install(ctx, p, b.remote, tracker)
	}
	if result.Stage != "ready" && len(result.Unconfirmed) == 0 && tracker.token != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.cfg.Store.AbortDeployment(ctx, tracker.token); err != nil {
			s.log.Error("cannot clear deployment journal", "err", err)
		}
	}
	if result.Stage == "ready" && next != nil && d.Plan.MembershipChanged(*next) {
		s.retireMembers(r.Context())
	}
	s.audit(r, a, action+result.Stage, p.ID+" "+result.Host)
	for _, id := range result.Unconfirmed {
		s.audit(r, a, action+"rollback_unconfirmed", id)
	}
	writeJSON(w, 200, result)
}

func (s *Server) deployed(ctx context.Context, v *provision.Inventory) (map[string]provision.Deployment, map[string]string, error) {
	rows, err := s.cfg.Store.Deployments(ctx)
	if err != nil {
		return nil, nil, err
	}
	groups := map[string]provision.Deployment{}
	versions := map[string]string{}
	for id, data := range rows {
		var d provision.Deployment
		if json.Unmarshal(data, &d) != nil || d.Plan.ID != id || d.Plan.Validate(s.cfg.Node.Config().Node.ID) != nil {
			return nil, nil, errors.New("invalid installed deployment")
		}
		groups[id] = d
		versions[id] = d.Digest
		found := false
		for i := range v.Plans {
			if v.Plans[i].ID == id {
				v.Plans[i] = d.Plan
				found = true
				break
			}
		}
		if !found {
			v.Plans = append(v.Plans, d.Plan)
		}
	}
	if len(rows) > 0 {
		raw, _ := json.Marshal(rows)
		v.Revision = fmt.Sprintf("%x", sha256.Sum256(append([]byte(v.Revision), raw...)))
	}
	return groups, versions, nil
}

func (s *Server) recoverDeployment(ctx context.Context) error {
	b := &s.bootstrap
	if !b.busy.CompareAndSwap(false, true) {
		return nil
	}
	defer b.busy.Store(false)
	data, err := s.cfg.Store.PendingDeployment(ctx)
	if err == nil && len(data) == 0 {
		s.retireMembers(ctx)
	}
	if err != nil || len(data) == 0 {
		return err
	}
	var op provision.Operation
	if json.Unmarshal(data, &op) != nil {
		return errors.New("unreadable deployment journal")
	}
	failed, err := op.Recover(ctx, s.cfg.Node.Config().Node.ID, b.remote)
	if err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("rollback pending on %v", failed)
	}
	if err := s.cfg.Store.AbortDeployment(ctx, op.Token); err != nil {
		return err
	}
	return s.cfg.Store.AddAudit(ctx, store.AuditEntry{Admin: "system", Action: "fleet.recovered", Target: op.Before.Plan.ID})
}

func (s *Server) retireMembers(parent context.Context) {
	r, ok := s.bootstrap.remote.(provision.MemberRemote)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	jobs, err := s.cfg.Store.Retirements(ctx)
	if err != nil {
		s.log.Warn("cannot read retirements", "err", err)
		return
	}
	for token, raw := range jobs {
		var op provision.Operation
		if json.Unmarshal(raw, &op) != nil || op.Token != token {
			s.log.Warn("invalid retirement journal")
			continue
		}
		done, err := op.Retire(ctx, s.cfg.Node.Config().Node.ID, r)
		if done && err == nil {
			err = s.cfg.Store.FinishRetirement(ctx, token)
		}
		if err != nil {
			s.log.Warn("retirement pending", "group", op.Before.Plan.ID, "err", err)
		}
	}
}
func (s *Server) recoveryLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := s.recoverDeployment(ctx); err != nil {
			s.log.Warn("fleet recovery pending", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
