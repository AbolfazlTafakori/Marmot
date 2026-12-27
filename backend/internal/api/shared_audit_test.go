package api

import (
	"testing"

	"marmot/internal/config"
)

// Every authenticated peer reaches this handler, with or without a grant.
func TestPeerCannotFloodAudit(t *testing.T) {
	a, b, _, _, _ := sharedFixtures(t)
	key := config.FormatPublicKey(a.node.PublicKey())
	if _, code := b.srv.sharedGrant("iran-01", key, &sharedGrant{}); code != "" {
		t.Fatal(code)
	}
	count := func() int {
		n, cur := 0, int64(0)
		for {
			rows, next, err := b.store.ListAudit(t.Context(), cur, 200)
			if err != nil {
				t.Fatal(err)
			}
			n += len(rows)
			if next == 0 {
				return n
			}
			cur = next
		}
	}
	before := count()
	for range 300 {
		b.srv.sharedIncoming("iran-01", key, []byte("garbage\n"))
		b.srv.sharedIncoming("iran-01", key, []byte(`{"action":"probe"}`))
	}
	if n := count() - before; n == 0 || n > 10 {
		t.Errorf("600 rejected messages wrote %d audit rows, want a few", n)
	}
}
