package session

import (
	"fmt"
	"math/rand/v2"
	"sync/atomic"
	"testing"
	"time"
)

// Both directions get independent, repeatable packet schedules. Timers model
// propagation in parallel (sleeping inside Send would serialize the packets).
func TestImpairedDatagramTransfer(t *testing.T) {
	for _, profile := range []struct {
		rtt, spread, percent int
		burst                bool
	}{
		{20, 3, 0, false}, {80, 12, 1, false}, {180, 30, 3, false}, {180, 50, 5, false}, {80, 15, 5, true},
	} {
		t.Run(fmt.Sprintf("RTT%d-jitter%d-loss%d-burst%t", profile.rtt, profile.spread, profile.percent, profile.burst), func(t *testing.T) {
			t.Parallel()
			var sent, drops, overflow atomic.Int64
			seed := uint64(87)
			setup := func(c *dgConn) {
				seed++
				rng := rand.New(rand.NewPCG(seed, 721))
				seq := 0
				c.impair = func(b []byte) {
					seq++
					sent.Add(1)
					drop := rng.IntN(100) < profile.percent
					if profile.burst {
						drop = seq%100 < profile.percent && seq >= 100
					}
					if drop {
						drops.Add(1)
						return
					}
					delay := profile.rtt/2 + rng.IntN(2*profile.spread+1) - profile.spread
					payload := append([]byte(nil), b...)
					time.AfterFunc(time.Duration(delay)*time.Millisecond, func() {
						select {
						case <-c.closed:
						case c.out <- payload:
						default:
							overflow.Add(1)
						}
					})
				}
			}
			a, b := newV2Datagram(t, 2, 0, 4, 2, setup)
			echo(b)
			if err := roundTrip(t, a, testHeader, 256<<10, 991); err != nil {
				t.Fatal(err)
			}
			t.Logf("sent=%d dropped=%d overflow=%d", sent.Load(), drops.Load(), overflow.Load())
			if overflow.Load() != 0 || profile.percent > 0 && drops.Load() == 0 {
				t.Fatal("invalid loss profile")
			}
		})
	}
}
