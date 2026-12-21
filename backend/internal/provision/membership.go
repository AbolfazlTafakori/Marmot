package provision

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"

	"marmot/internal/config"
)

func (d Deployment) installID(id string) string {
	if attempt := d.Attempts[id]; attempt != "" {
		return attempt
	}
	return d.Attempt
}

// MemberRemote keeps fresh provisioning separate from pinned maintenance.
type MemberRemote interface {
	Remote
	CertificateRemote
	Bundle(context.Context, Host, string, []byte) error
	Detach(context.Context, Host, Operation) error
}

// Bundle installs a configuration and its matching generated assets.
func (s SSH) Bundle(ctx context.Context, h Host, id string, data []byte) error {
	_, e := s.command(ctx, h, "bundle", id, data)
	return e
}

// Detach disables the service and archives its installation for recovery.
func (s SSH) Detach(ctx context.Context, h Host, op Operation) error {
	_, e := s.command(ctx, h, "detach", op.Token, nil, op)
	return e
}

type membershipRemote struct{ MemberRemote }

func (m membershipRemote) Activate(ctx context.Context, h Host, op Operation) error {
	if !op.Before.Plan.has(h.ID) {
		return m.Start(ctx, h, op.Token)
	}
	return m.MemberRemote.Activate(ctx, h, op)
}

// WithMembers builds the new identity set without mutating the rollback snapshot.
func (d Deployment) WithMembers(next Plan, token string, added map[string]string) (Deployment, error) {
	out := Deployment{Plan: next, Digest: d.Digest, Attempt: d.Attempt, Attempts: map[string]string{}, Keys: map[string]string{}}
	for _, h := range next.hosts() {
		if d.Plan.has(h.ID) {
			out.Keys[h.ID] = d.Keys[h.ID]
			if a := d.Attempts[h.ID]; a != "" {
				out.Attempts[h.ID] = a
			}
		} else {
			out.Keys[h.ID] = added[h.ID]
			out.Attempts[h.ID] = token
		}
		if out.Keys[h.ID] == "" {
			return Deployment{}, errors.New("missing member key")
		}
	}
	return out, nil
}

// ChangeMembers journals all mutations, including fresh installations, before
// touching the first host. A detached host keeps its original state on disk.
func (v *Inventory) ChangeMembers(ctx context.Context, d Deployment, next Plan, r MemberRemote, j interface {
	Journal
	Enrollment
}) (result Result) {
	op := Operation{Before: d, Token: rand.Text(), Target: d.Digest, Next: &next}
	result.Stage = "config"
	if !op.Valid("") || !d.Plan.MembershipChanged(next) || next.RequiresDevice() && !v.AllowDevices {
		return
	}
	var binary []byte
	var fresh, retired []Host
	for _, h := range next.hosts() {
		if !d.Plan.has(h.ID) {
			fresh = append(fresh, h)
		}
	}
	for _, h := range d.Plan.hosts() {
		if !next.has(h.ID) {
			retired = append(retired, h)
		}
	}
	if len(fresh) > 0 {
		result.Stage = "binary"
		if v.Digest != d.Digest {
			return
		}
		var err error
		binary, err = v.binary()
		if err != nil {
			return
		}
	}
	result.Stage = "preflight"
	for _, h := range fresh {
		result.Host = h.ID
		if r.Check(ctx, h) != nil {
			return
		}
	}
	if j.Begin(ctx, op) != nil {
		return
	}
	var touched []Host
	defer func() {
		if result.Stage == "ready" {
			return
		}
		result.Unconfirmed = undo(context.Background(), touched, func(c context.Context, h Host) error {
			if !d.Plan.has(h.ID) {
				return r.Rollback(c, h, op.Token)
			}
			return r.Restore(c, h, op)
		})
	}()
	added := map[string]string{}
	result.Stage = "identity"
	for _, h := range fresh {
		result.Host = h.ID
		touched = append(touched, h)
		key, err := r.Prepare(ctx, h, op.Token, binary)
		if err != nil {
			return
		}
		pub, err := config.ParsePublicKey(key)
		if err != nil || config.FormatPublicKey(pub) != key || containsKey(added, key) || containsKey(d.Keys, key) {
			return
		}
		added[h.ID] = key
	}
	result.Stage = "enroll"
	if j.Reserve(added) != nil {
		return
	}
	defer func() {
		if result.Stage != "ready" {
			j.Release()
		}
	}()
	updated, err := d.WithMembers(next, op.Token, added)
	if err != nil {
		return
	}
	result.Stage = "config"
	data, err := payloadsAt(updated, 0)
	if err != nil {
		return
	}
	result.Stage = "stage"
	for _, h := range updated.Order() {
		result.Host = h.ID
		if d.Plan.has(h.ID) {
			touched = append(touched, h)
			if r.Stage(ctx, h, op, data[h.ID]) != nil {
				return
			}
		} else if r.Bundle(ctx, h, op.Token, data[h.ID]) != nil {
			return
		}
	}
	result.Stage = "drain"
	for _, h := range retired {
		result.Host = h.ID
		touched = append(touched, h)
		if r.Detach(ctx, h, op) != nil {
			return
		}
	}
	return updated.activateAndVerify(ctx, membershipRemote{r}, j, op)
}

func containsKey(keys map[string]string, key string) bool {
	for v := range maps.Values(keys) {
		if v == key {
			return true
		}
	}
	return false
}
