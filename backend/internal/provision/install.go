package provision

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"marmot/internal/config"
)

// Enrollment reserves fresh keys while nodes start, commits only signed,
// healthy reports and releases temporary identities on failure.
type Enrollment interface {
	Reserve(map[string]string) error
	Commit(context.Context, Plan) error
	Release()
}

// Remote implements the closed set of operations on hosts from the inventory.
type Remote interface {
	Check(context.Context, Host) error
	Prepare(context.Context, Host, string, []byte) (string, error)
	Configure(context.Context, Host, string, []byte) error
	Start(context.Context, Host, string) error
	Rollback(context.Context, Host, string) error
}

// Result is safe to return to the operator. Remote stdout/stderr are private.
type Result struct {
	Stage       string   `json:"stage"`
	Host        string   `json:"host,omitempty"`
	Unconfirmed []string `json:"unconfirmed,omitempty"`
}

// Install always validates all destinations before transferring the binary.
// The random attempt ID prevents a lost SSH reply from causing an unrelated
// installation to be rolled back.
func (v *Inventory) Install(ctx context.Context, p Plan, r Remote, registry Enrollment) (result Result) {
	result.Stage = "binary"
	binary, err := v.binary()
	if err != nil {
		return
	}
	return v.install(ctx, p, r, registry, binary)
}
func (v *Inventory) binary() ([]byte, error) {
	f, err := os.Open(v.Binary)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	const limit = 128 << 20
	binary, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(binary) == 0 || len(binary) > limit || fmt.Sprintf("%x", sha256.Sum256(binary)) != v.Digest {
		return nil, errors.New("invalid binary digest")
	}
	return binary, nil
}
func (v *Inventory) install(ctx context.Context, p Plan, r Remote, registry Enrollment, binary []byte) (result Result) {
	result.Stage = "config"
	if p.Validate("") != nil {
		return
	}
	if p.RequiresDevice() && !v.AllowDevices {
		return
	}
	layouts, err := p.compile()
	if err != nil {
		return
	}
	nodes := p.hosts()
	result.Stage = "preflight"
	for _, h := range nodes {
		result.Host = h.ID
		if r.Check(ctx, h) != nil {
			return
		}
	}
	attempt := rand.Text()
	if tracker, ok := registry.(interface {
		Begin(context.Context, Operation) error
	}); ok {
		op := Operation{Before: Deployment{Plan: p, Attempt: attempt, Digest: v.Digest}, Token: attempt, Target: v.Digest}
		if tracker.Begin(ctx, op) != nil {
			return
		}
	}
	var touched []Host
	defer func() {
		if result.Stage == "ready" {
			return
		}
		for i := len(touched) - 1; i >= 0; i-- {
			h := touched[i]
			clean, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err := r.Rollback(clean, h, attempt)
			cancel()
			if err != nil {
				result.Unconfirmed = append(result.Unconfirmed, h.ID)
			}
		}
	}()
	keys := map[string]string{}
	seen := map[string]bool{}
	result.Stage = "identity"
	for _, h := range nodes {
		result.Host = h.ID
		touched = append(touched, h)
		key, err := r.Prepare(ctx, h, attempt, binary)
		if err != nil {
			return
		}
		pub, err := config.ParsePublicKey(key)
		if err != nil || config.FormatPublicKey(pub) != key || seen[key] {
			return
		}
		keys[h.ID], seen[key] = key, true
	}
	result.Stage = "config"
	for _, h := range nodes {
		result.Host = h.ID
		l := layouts[h.ID]
		if len(l.files) > 0 {
			sender, ok := r.(interface {
				Assets(context.Context, Host, string, []byte) error
			})
			b, e := l.assets(keys)
			if !ok || e != nil || sender.Assets(ctx, h, attempt, b) != nil {
				return
			}
		}
		raw, err := p.render(h, keys, l)
		if err != nil || r.Configure(ctx, h, attempt, raw) != nil {
			return
		}
	}
	result.Host = ""
	result.Stage = "enroll"
	if registry.Reserve(keys) != nil {
		return
	}
	defer func() {
		if result.Stage != "ready" {
			registry.Release()
		}
	}()
	result.Stage = "start"
	if slices.ContainsFunc(p.methods(), func(m string) bool { return strings.HasPrefix(m, "openvpn-") }) {
		nodes = append(append([]Host{}, p.Entries...), p.Exits...)
	}
	for _, h := range nodes {
		result.Host = h.ID
		if r.Start(ctx, h, attempt) != nil {
			return
		}
	}
	result.Host = ""
	result.Stage = "verify"
	if registry.Commit(ctx, p) != nil {
		return
	}
	result.Stage = "ready"
	return
}

// Find checks a reviewed plan against this running controller's immutable inventory.
func (v *Inventory) Find(id, revision string) (Plan, error) {
	if revision == v.Revision && strings.TrimSpace(id) == id {
		for i := range v.Plans {
			if v.Plans[i].ID == id {
				return v.Plans[i], nil
			}
		}
	}
	return Plan{}, errors.New("unknown or stale installation plan")
}
