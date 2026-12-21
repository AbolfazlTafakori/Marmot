package provision

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"time"
)

// Deployment pins a successful install independently of mutable panel drafts.
type Deployment struct {
	Resources map[int]allocation `json:",omitempty"`
	Attempts  map[string]string  `json:",omitempty"`
	Slot      int                `json:",omitempty"`
	Alternate bool               `json:",omitempty"`
	Plan      Plan
	Attempt   string
	Digest    string
	Keys      map[string]string
}

// Operation is persisted before mutation. Upgrade rollback always uses
// the previous committed digest, even after the controller binary changes.
type Operation struct {
	Resources map[int]allocation `json:",omitempty"`
	Next      *Plan              `json:",omitempty"`
	Slot      int                `json:",omitempty"`
	used      *big.Int
	limit     int
	Live      bool `json:",omitempty"`
	Before    Deployment
	Token     string
	Target    string
	Upgrade   bool
	Renew     bool
}

var errDrain = errors.New("node could not reserve an idle interval")
var errLegacy = errors.New("node lacks maintenance socket")

var tokenPattern = regexp.MustCompile("^[A-Za-z0-9]{20,64}$")

// Valid prevents corrupted journal data from reaching the SSH process.
func (op Operation) Valid(self string) bool {
	d := op.Before
	for id, attempt := range d.Attempts {
		if !tokenPattern.MatchString(attempt) || !d.Plan.has(id) || attempt == op.Token {
			return false
		}
	}
	targetPlan := d.Plan
	if op.Next != nil {
		targetPlan = *op.Next
	}
	if d.Slot < 0 || d.Slot >= d.Plan.capacity() || op.Slot < 0 || op.Slot >= targetPlan.capacity() || op.Live && !op.Upgrade && !op.Renew && op.Next == nil {
		return false
	}
	if d.Plan.Validate(self) != nil || !tokenPattern.MatchString(op.Token) || !tokenPattern.MatchString(d.Attempt) || !digest.MatchString(op.Target) || !digest.MatchString(d.Digest) {
		return false
	}
	switch {
	case op.Next != nil:
		if op.Upgrade || op.Renew || op.Token == d.Attempt || op.Target != d.Digest || !d.Plan.CanReplace(*op.Next, self) {
			return false
		}
		if op.Live {
			return d.Plan.liveExtension(*op.Next) || d.Plan.liveMembers(*op.Next)
		}
		return op.Slot == 0
	case op.Renew:
		return !op.Upgrade && d.Plan.UsesCertificates() && op.Token != d.Attempt && op.Target == d.Digest
	case op.Upgrade:
		return op.Token != d.Attempt && op.Target != d.Digest
	default:
		return op.Token == d.Attempt && op.Target == d.Digest
	}
}

// Updater ensures only a matching managed installation can be changed.
type Updater interface {
	Inspect(context.Context, Host, Operation) error
	Replace(context.Context, Host, Operation, []byte) error
	Restore(context.Context, Host, Operation) error
}

// Journal guards operations with durable intent, signed health and atomic commit.
type Journal interface {
	Begin(context.Context, Operation) error
	Healthy(context.Context, Host, Deployment) error
	Complete(context.Context, Operation) error
}

// Order restarts lower priority exits before primary, then entries.
func (d Deployment) Order() []Host {
	nodes := slices.Clone(d.Plan.Exits)
	slices.Reverse(nodes)
	return append(nodes, d.Plan.Entries...)
}

// Upgrade rolls back all touched nodes if a replacement, report or commit fails.
func (v *Inventory) Upgrade(ctx context.Context, d Deployment, r Updater, j Journal) (result Result) {
	result.Stage = "binary"
	binary, err := v.binary()
	if err != nil {
		return
	}
	op := Operation{Before: d, Token: rand.Text(), Target: v.Digest, Upgrade: true}
	result.Stage = "preflight"
	if !op.Valid("") {
		return
	}
	if g, ok := r.(generationRemote); ok {
		live, e := generationSupport(ctx, g, &op)
		if e != nil {
			return
		}
		if live {
			return switchGeneration(ctx, g, j, op, binary)
		}
	}
	nodes := d.Order()
	for _, h := range nodes {
		result.Host = h.ID
		if e := r.Inspect(ctx, h, op); e != nil {
			if errors.Is(e, errLegacy) {
				result.Stage = "legacy"
			}
			return
		}
	}
	result.Host = ""
	if j.Begin(ctx, op) != nil {
		return
	}
	var touched []Host
	defer func() {
		if result.Stage != "ready" {
			result.Unconfirmed = undo(context.Background(), touched, func(c context.Context, h Host) error { return r.Restore(c, h, op) })
		}
	}()
	for _, h := range nodes {
		result.Stage = "upgrade"
		result.Host = h.ID
		touched = append(touched, h)
		if e := r.Replace(ctx, h, op, binary); e != nil {
			if errors.Is(e, errDrain) {
				result.Stage = "drain"
			}
			return
		}
		result.Stage = "verify"
		if j.Healthy(ctx, h, d) != nil {
			return
		}
	}
	result.Host = ""
	if j.Complete(ctx, op) != nil {
		return
	}
	result.Stage = "ready"
	return
}

func undo(parent context.Context, nodes []Host, fn func(context.Context, Host) error) []string {
	var failed []string
	for i := len(nodes) - 1; i >= 0; i-- {
		h := nodes[i]
		ctx, cancel := context.WithTimeout(parent, 100*time.Second)
		err := fn(ctx, h)
		cancel()
		if err != nil {
			failed = append(failed, h.ID)
		}
	}
	return failed
}

// Recover is idempotent and safe to repeat across process restarts.
func (op Operation) Recover(ctx context.Context, self string, r Remote) ([]string, error) {
	if !op.Valid(self) {
		return nil, errors.New("invalid deployment journal")
	}
	if op.Upgrade || op.Renew || op.Next != nil {
		u, ok := r.(Updater)
		if !ok {
			return nil, errors.New("updater unavailable")
		}
		failed := undo(ctx, op.Before.Order(), func(c context.Context, h Host) error { return u.Restore(c, h, op) })
		if op.Next != nil {
			for _, h := range op.Next.hosts() {
				if !op.Before.Plan.has(h.ID) && r.Rollback(ctx, h, op.Token) != nil {
					failed = append(failed, h.ID)
				}
			}
		}
		return failed, nil
	}
	return undo(ctx, op.Before.Plan.hosts(), func(c context.Context, h Host) error { return r.Rollback(c, h, op.Token) }), nil
}
