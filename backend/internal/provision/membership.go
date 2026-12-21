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
func (v *Inventory) ChangeMembers(ctx context.Context, d Deployment, next Plan, r MemberRemote, j membershipJournal) Result {
	return v.ChangeMembersWithTraffic(ctx, d, next, r, j, "")
}

type membershipJournal interface {
	Journal
	Enrollment
}

// ChangeMembersWithTraffic prefers parallel generations even when the last report was idle.
// A positive stream count rules out a restart on unsupported installations.
func (v *Inventory) ChangeMembersWithTraffic(ctx context.Context, d Deployment, next Plan, r MemberRemote, j membershipJournal, busy string) (result Result) {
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
	g, supported := r.(generationRemote)
	if supported && d.Plan.liveMembers(next) {
		live, err := generationSupport(ctx, g, &op)
		if err != nil {
			return
		}
		if live {
			for _, h := range d.Order() {
				if _, err = g.step(ctx, h, op, "probe-members", nil); errors.Is(err, errLegacy) {
					live = false
					break
				} else if err != nil {
					return
				}
			}
		}
		if live {
			current := d.Slot
			if d.Alternate {
				current = 1
			}
			if d.Plan.width() != next.width() {
				op.limit = next.capacity()
			}
			for i := 0; i < op.limit; i++ {
				if i != current && op.used.Bit(i) == 0 && next.available(i) && op.planSlot(next, i) {
					op.Live, op.Slot = true, i
					break
				}
			}
			if !op.Live {
				return Result{Stage: "drain"}
			}
		}
	}
	if !op.Live && busy != "" {
		return Result{Stage: "drain", Host: busy}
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
	updated.Resources = op.Resources
	data, err := payloadsAt(updated, op.Slot)
	if err != nil {
		return
	}
	if op.Live {
		updated.Slot, updated.Alternate = op.Slot, op.Slot == 1
		var retained []Host
		for _, h := range updated.Order() {
			if d.Plan.has(h.ID) {
				retained = append(retained, h)
				continue
			}
			result.Host = h.ID
			if r.Bundle(ctx, h, op.Token, data[h.ID]) != nil {
				return
			}
		}
		roll := generationRollout{op: op, deployment: updated, retained: retained, retired: retired, payloads: data}
		roll.startFresh = func() Result {
			for _, h := range updated.Order() {
				if !d.Plan.has(h.ID) && r.Start(ctx, h, op.Token) != nil {
					return Result{Stage: "start", Host: h.ID}
				}
			}
			return Result{Stage: "ready"}
		}
		return roll.run(ctx, g, j, &touched)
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

// Retire is forward-only. A committed removal must never invoke Restore.
func (op Operation) Retire(ctx context.Context, self string, r MemberRemote) (bool, error) {
	if !op.Live || op.Next == nil || !op.Valid(self) || !op.Before.Plan.MembershipChanged(*op.Next) {
		return false, errors.New("invalid retirement")
	}
	done := true
	var failures error
	for _, h := range op.Before.Order() {
		if op.Next.has(h.ID) {
			continue
		}
		if err := r.Detach(ctx, h, op); err != nil {
			done = false
			if !errors.Is(err, errDrain) {
				failures = errors.Join(failures, err)
			}
		}
	}
	if done && op.removesEntry() {
		g, ok := r.(generationRemote)
		if !ok {
			return false, errors.New("handoff cleanup unavailable")
		}
		for _, h := range op.Next.Entries {
			if _, err := g.step(ctx, h, op, "end-handoff", nil); err != nil {
				done = false
				failures = errors.Join(failures, err)
			}
		}
	}
	return done, failures
}

func containsKey(keys map[string]string, key string) bool {
	for v := range maps.Values(keys) {
		if v == key {
			return true
		}
	}
	return false
}
