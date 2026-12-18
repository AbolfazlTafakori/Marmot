package session

import (
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marmot/internal/core"
)

// laneClock serializes a direction at a fixed byte rate. Sharing one clock
// between lanes models a common bottleneck without changing host networking.
type laneClock struct {
	mu   sync.Mutex
	free time.Time
}

func (q *laneClock) schedule(size int, latency time.Duration) time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	if q.free.Before(now) {
		q.free = now
	}
	q.free = q.free.Add(time.Duration(size) * time.Second / (8 << 20))
	return time.Until(q.free.Add(latency))
}

func TestLaneComparison(t *testing.T) {
	if os.Getenv("MARMOT_LANE_COMPARE") != "1" {
		t.Skip("opt-in comparative lab")
	}
	for _, network := range []string{"equal", "asymmetric", "shared"} {
		for _, flows := range []int{1, 4} {
			for run := range 5 {
				for phase := range 3 {
					mode := (run + phase) % 3
					lanes := []int{1, 2, 2}[mode]
					active := []int{1, 1, 2}[mode]
					t.Run(fmt.Sprintf("%s/%d/%d/%d", network, flows, run, mode), func(t *testing.T) {
						var clocks [4]laneClock
						var overflow atomic.Int64
						idx := 0
						setup := func(c *dgConn) {
							i := idx
							idx++
							delay := 5 * time.Millisecond
							if network == "asymmetric" && i >= 2 {
								delay = 35 * time.Millisecond
							}
							if network == "shared" {
								i %= 2
							}
							c.impair = func(b []byte) {
								copyOf := slices.Clone(b)
								time.AfterFunc(clocks[i].schedule(len(b), delay), func() {
									select {
									case <-c.closed:
									case c.out <- copyOf:
									default:
										overflow.Add(1)
									}
								})
							}
						}
						a, b := newV2Datagram(t, lanes, 0, 0, 0, setup)
						a.(*MPSession).SetActiveLanes(active)
						b.(*MPSession).SetActiveLanes(active)
						echo(b)
						if err := roundTrip(t, a, testHeader, 32<<10, 11); err != nil {
							t.Fatal(err)
						}
						var times []time.Duration
						errs := make(chan error, flows)
						start := time.Now()
						for i := range flows {
							go func() { errs <- roundTrip(t, a, testHeader, (2<<20)/flows, uint64(23+i)) }()
						}
						done := make(chan time.Duration, 1)
						go func() {
							for range flows {
								if err := <-errs; err != nil {
									t.Errorf("bulk: %v", err)
								}
							}
							done <- time.Since(start)
						}()
						vip := testHeader
						vip.Class = core.ClassVIP
						var elapsed time.Duration
						for elapsed == 0 {
							begin := time.Now()
							if err := roundTrip(t, a, vip, 128, uint64(len(times)+1)); err != nil {
								t.Fatal(err)
							}
							times = append(times, time.Since(begin))
							select {
							case elapsed = <-done:
							default:
							}
						}
						slices.Sort(times)
						st := a.Stats()
						if len(st.Paths) != lanes || overflow.Load() != 0 {
							t.Fatalf("lost lane or simulator overflow: lanes=%d overflow=%d", len(st.Paths), overflow.Load())
						}
						ack := make([]uint64, lanes)
						for i := range st.Paths {
							ack[i] = st.Paths[i].UsefulBytesAcked
						}
						t.Logf("LAB network=%s flows=%d mode=%d run=%d MiBs=%.3f vip_p95_ms=%.3f probes=%d ack=%v", network, flows, mode, run, 2/elapsed.Seconds(), float64(times[(95*len(times)-1)/100].Microseconds())/1000, len(times), ack)
					})
				}
			}
		}
	}
}

// TestAdaptiveLaneLab exercises the live ACK and RTT counters with a continuous
// stream. Run separately from CPU profiling and race instrumentation.
func TestAdaptiveLaneLab(t *testing.T) {
	if os.Getenv("MARMOT_ADAPTIVE_LAB") != "1" {
		t.Skip("opt-in timing lab")
	}
	for _, net := range []string{"equal", "shared", "asymmetric"} {
		t.Run(net, func(t *testing.T) {
			var clocks [4]laneClock
			var overflow atomic.Int64
			idx := 0
			setup := func(c *dgConn) {
				i := idx
				idx++
				delay := 5 * time.Millisecond
				if net == "shared" {
					i %= 2
				}
				if net == "asymmetric" && i >= 2 {
					delay = 35 * time.Millisecond
				}
				c.impair = func(b []byte) {
					packet := slices.Clone(b)
					time.AfterFunc(clocks[i].schedule(len(b), delay), func() {
						select {
						case c.out <- packet:
						default:
							overflow.Add(1)
						}
					})
				}
			}
			a, b := newV2Datagram(t, 2, 0, 0, 0, setup)
			echo(b)
			if err := roundTrip(t, a, testHeader, 64<<10, 1); err != nil {
				t.Fatal(err)
			}
			b.(*MPSession).SetActiveLanes(2)
			tune := func() { a.Tune(Tuning{Now: time.Now(), LaneCeiling: 2}) }
			tune()
			done := make(chan error, 1)
			stop := make(chan struct{})
			go func() {
				for n := uint64(2); ; n++ {
					if err := roundTrip(t, a, testHeader, 4<<20, n); err != nil {
						done <- err
						return
					}
					select {
					case <-stop:
						done <- nil
						return
					default:
					}
				}
			}()
			for range 7 {
				time.Sleep(time.Second)
				tune()
			}
			close(stop)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			mp := a.(*MPSession)
			mp.mu.Lock()
			trial := mp.trial
			mp.mu.Unlock()
			t.Logf("active=%d reason=%s baseline=%.2f probe=%.2f MiB/s delay=%s -> %s", trial.active, trial.reason, middle(trial.base.rate)/(1<<20), middle(trial.probe.rate)/(1<<20), middle(trial.base.delay), middle(trial.probe.delay))
			if overflow.Load() != 0 || len(a.Stats().Paths) != 2 || trial.retry.IsZero() {
				t.Fatal("incomplete trial or dropped packets")
			}
			if net == "asymmetric" && trial.reason == "shared-queue-suspected" {
				t.Error("asymmetric path mislabeled as shared")
			}
			if (net == "equal") != (trial.active == 2) {
				t.Errorf("unexpected lane count for %s", net)
			}
		})
	}
}
