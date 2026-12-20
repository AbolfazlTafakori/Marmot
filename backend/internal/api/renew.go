package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"marmot/internal/config"
	"marmot/internal/provision"
	"marmot/internal/store"
)

// Probe on startup after nodes have had a chance to report. Only public
// deployment metadata lives in SQLite. The SSH probe checks actual PEM dates.
func (s *Server) renewalLoop(ctx context.Context) {
	timer := time.NewTimer(2 * reportPeriod)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		delay := 12 * time.Hour
		if err := s.renewGroups(ctx); err != nil {
			s.log.Warn("certificate maintenance deferred", "err", err)
			delay = time.Hour
		}
		timer.Reset(delay)
	}
}

func (s *Server) renewGroups(ctx context.Context) error {
	rows, err := s.cfg.Store.Deployments(ctx)
	if err != nil {
		return err
	}
	var problems error
	for _, data := range rows {
		var d provision.Deployment
		if json.Unmarshal(data, &d) != nil {
			return errors.New("invalid deployment record")
		}
		if !d.Plan.UsesCertificates() {
			continue
		}
		if err := s.renewOne(ctx, d); err != nil {
			problems = errors.Join(problems, err)
		}
	}
	return problems
}

func (s *Server) renewOne(parent context.Context, d provision.Deployment) error {
	b := &s.bootstrap
	if !b.busy.CompareAndSwap(false, true) {
		return errors.New("deployment busy")
	}
	defer b.busy.Store(false)
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	defer cancel()
	pending, err := s.cfg.Store.PendingDeployment(ctx)
	if err != nil || len(pending) > 0 {
		return errors.New("waiting for recovery")
	}
	remote, ok := b.remote.(provision.CertificateRemote)
	if !ok || d.Plan.Validate(s.cfg.Node.Config().Node.ID) != nil || len(d.Keys) != len(d.Plan.Entries)+len(d.Plan.Exits) {
		return errors.New("invalid renewal group")
	}
	f := s.fleet
	f.mu.RLock()
	fresh, busy := true, false
	for _, h := range d.Order() {
		e := f.entries[h.ID]
		if e == nil || config.FormatPublicKey(e.key) != d.Keys[h.ID] || e.report == nil || !e.report.Running || s.now().Sub(e.seen) > 2*reportPeriod {
			fresh = false
			break
		}
		busy = busy || e.report.Streams != 0
	}
	f.mu.RUnlock()
	if !fresh {
		return errors.New("waiting for fresh reporting nodes")
	}
	tracker := &pendingFleet{s: s}
	result := d.RenewWithTraffic(ctx, remote, tracker, busy)
	if result.Stage == "current" {
		return nil
	}
	if tracker.token != "" && result.Stage != "ready" && len(result.Unconfirmed) == 0 {
		if err := s.cfg.Store.AbortDeployment(ctx, tracker.token); err != nil {
			return err
		}
	}
	if err := s.cfg.Store.AddAudit(ctx, store.AuditEntry{Admin: "system", Action: "fleet.certificate." + result.Stage, Target: d.Plan.ID + " " + result.Host}); err != nil {
		return err
	}
	if result.Stage != "ready" {
		return errors.New("certificate rotation incomplete")
	}
	return nil
}
