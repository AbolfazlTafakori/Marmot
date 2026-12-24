package session

import (
	"fmt"
	"math/rand/v2"
	"os"
	"testing"
	"time"

	"marmot/internal/frame"
)

// ccSim drives the real pacing, window and loss code of one datagram path
// over a drop-tail bottleneck in virtual time, so results are repeatable
// and do not depend on the host.
type ccSim struct {
	rate  float64 // bottleneck bytes per second
	rtt   time.Duration
	loss  float64 // random loss probability
	queue int     // bottleneck buffer in bytes
	seed  uint64
	// trickle is how long the application sends one packet every 20 ms
	// before it has unlimited data.
	trickle time.Duration
	// window, if set, is a flow control limit on bytes in flight.
	window int
	lanes  int           // paths of one session over the link, 0 means 1
	jitter time.Duration // random extra delay of each packet
	uneven bool          // half of the lanes at a time have little to send
	trace  func(string, ...any)
	// change, if set, may alter the link as time passes.
	change func(l *ccSim, at time.Duration)
}

type ccResult struct {
	use   float64       // delivered share of the bottleneck rate
	delay time.Duration // mean queueing delay
	drops int           // overflow drops
}

// run saturates the path for total and measures after warm.
func (l ccSim) run(warm, total time.Duration) ccResult {
	const size, step = 1150, 500 * time.Microsecond
	rng := rand.New(rand.NewPCG(l.seed+1, 99))
	base := time.Now()
	s := &MPSession{paths: map[uint64]*mpPath{}, streams: map[uint32]*mpStream{}}
	type arrival struct {
		at time.Duration
		pn uint64
	}
	type lane struct {
		p    *mpPath
		wire []arrival // in arrival order at the sender, as ACK events
		acks rangeSet
	}
	lanes := make([]*lane, max(l.lanes, 1))
	for i := range lanes {
		p := newMPPath(uint64(i+1), PathMeta{Transport: "udp", Remote: "192.0.2.1:7000"}, nil, true, size, base)
		p.pace, p.tokens, p.paceAt = true, paceBurst*size, base
		s.paths[p.id], lanes[i] = p, &lane{p: p}
	}
	s.reorderLocked()

	var busy time.Duration // when the bottleneck finishes its queue
	var res ccResult
	var got, measured int
	var delay time.Duration
	for at := time.Duration(0); at < total; at += step {
		if l.change != nil {
			l.change(&l, at)
		}
		now := base.Add(at)
		for i := range lanes {
			// Another lane goes first each time, as writers do.
			ln := lanes[(i+int(at/step))%len(lanes)]
			p := ln.p
			newest, acked := uint64(0), false
			for len(ln.wire) > 0 && ln.wire[0].at <= at {
				ln.acks.add(ln.wire[0].pn, ln.wire[0].pn+1)
				newest, acked = max(newest, ln.wire[0].pn), true
				if at >= warm {
					got += size
				}
				ln.wire = ln.wire[1:]
			}
			if acked {
				ln.acks.limit(maxRecvRanges)
				f := &frame.Frame{}
				spans := ln.acks.spans()
				for i := len(spans) - 1; i >= 0 && len(f.Ranges) < frame.MaxAckRanges; i-- {
					f.Ranges = append(f.Ranges, frame.AckRange{Lo: spans[i].lo, Hi: spans[i].hi - 1})
				}
				if err := s.onAckLocked(p, f, now); err != nil {
					panic(err)
				}
			}
			if !p.lossTime.IsZero() && !now.Before(p.lossTime) {
				s.detectLostLocked(p, now)
			}
			if at%time.Second == 0 {
				p.sampleLoss()
			}
			p.paceRefill(now)
			for p.hasRoom() && p.paceReady() {
				if at < l.trickle && (at%(20*time.Millisecond) != 0 || p.lastElicit.Equal(now)) {
					p.markIdle()
					break
				}
				if l.uneven && (int(at/(400*time.Millisecond))+int(p.id))%2 == 0 && p.inflight > 20*size {
					p.markIdle()
					break
				}
				if l.window > 0 && p.inflight >= l.window {
					p.markIdle()
					break
				}
				p.tokens -= size
				sp := s.newSentLocked()
				sp.pn, sp.at, sp.size, sp.ackEliciting = p.nextPN, now, size, true
				p.stampSend(sp, now)
				p.nextPN++
				p.track(sp)
				busy = max(busy, at)
				if (busy-at).Seconds()*l.rate > float64(l.queue) {
					res.drops++
					continue
				}
				busy += time.Duration(size / l.rate * float64(time.Second))
				if at >= warm {
					delay += busy - at
					measured++
				}
				if rng.Float64() >= l.loss {
					due := busy + l.rtt
					if l.jitter > 0 {
						due += time.Duration(rng.Int64N(int64(l.jitter)))
					}
					if n := len(ln.wire); n > 0 {
						due = max(due, ln.wire[n-1].at) // the route keeps the order
					}
					ln.wire = append(ln.wire, arrival{due, sp.pn})
				}
			}
			if l.trace != nil && at%(250*time.Millisecond) == 0 {
				c := &p.pacer
				l.trace("%5v %d r=%.0f pr=%.0f full=%v ph=%d cw=%dK if=%dK rtt=%v min=%v base=%v lf=%.2f lost=%d probe=%v", at, p.id, c.rate()*8/1e6, p.paceRate()*8/1e6,
					c.full, c.phase, p.cwnd>>10, p.inflight>>10, p.latestRTT.Milliseconds(), p.minRTT.Milliseconds(), p.baseRTT().Milliseconds(), p.lossFactor, p.pktsLost, !p.probe.since.IsZero())
			}
		}
	}
	res.use = float64(got) / (l.rate * (total - warm).Seconds())
	res.delay = delay / time.Duration(max(measured, 1))
	return res
}

// TestLanesShareABottleneck checks what users of a real path feel: how soon a
// transfer is fast, whether it stays so, and how long others wait beside it.
func TestLanesShareABottleneck(t *testing.T) {
	const mbit = 1e6 / 8
	link := ccSim{rate: 300 * mbit, rtt: 80 * time.Millisecond, queue: 6 << 20}
	// One early round trip is shorter than any the path has later.
	early := func(l *ccSim, at time.Duration) {
		l.rtt = 80 * time.Millisecond
		if at < 200*time.Millisecond {
			l.rtt = 66 * time.Millisecond
		}
	}
	for _, tc := range []struct {
		name    string
		mod     func(l *ccSim)
		from    time.Duration
		minUse  float64
		maxWait time.Duration
	}{
		{"steady", func(*ccSim) {}, 3 * time.Second, 0.88, 30 * time.Millisecond},
		{"start", func(*ccSim) {}, time.Second, 0.8, 40 * time.Millisecond},
		{"short first sample", func(l *ccSim) { l.change = early }, 1500 * time.Millisecond, 0.78, 40 * time.Millisecond},
		{"jitter", func(l *ccSim) { l.jitter = 15 * time.Millisecond }, 2 * time.Second, 0.85, 40 * time.Millisecond},
		{"loss 2%", func(l *ccSim) { l.loss = 0.02 }, 2 * time.Second, 0.85, 40 * time.Millisecond},
		{"after a trickle", func(l *ccSim) { l.trickle = 5 * time.Second; l.change = early }, 6500 * time.Millisecond, 0.8, 40 * time.Millisecond},
		{"longer route", func(l *ccSim) {
			l.change = func(l *ccSim, at time.Duration) {
				if at > 3*time.Second {
					l.rtt = 110 * time.Millisecond
				}
			}
		}, 5 * time.Second, 0.8, 50 * time.Millisecond},
		{"uneven lanes", func(l *ccSim) { l.uneven = l.lanes > 1 }, 4 * time.Second, 0.7, 40 * time.Millisecond},
		// Long enough to measure the empty path a few times.
		{"long run", func(l *ccSim) { l.jitter = 5 * time.Millisecond }, 25 * time.Second, 0.92, 30 * time.Millisecond},
		{"slow link", func(l *ccSim) { l.rate, l.queue = 20*mbit, 1<<20 }, 3 * time.Second, 0.85, 80 * time.Millisecond},
	} {
		for _, lanes := range []int{1, 4} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, lanes), func(t *testing.T) {
				t.Parallel()
				l := link
				l.lanes = lanes
				tc.mod(&l)
				if os.Getenv("MARMOT_CC_TRACE") != "" {
					l.trace = t.Logf
				}
				r := l.run(tc.from, tc.from+8*time.Second)
				t.Logf("use=%.2f queue=%v drops=%d", r.use, r.delay.Round(time.Millisecond), r.drops)
				if r.use < tc.minUse {
					t.Errorf("used %.0f%% of the link, want %.0f%%", 100*r.use, 100*tc.minUse)
				}
				if r.delay > tc.maxWait {
					t.Errorf("queueing delay %v, want at most %v", r.delay, tc.maxWait)
				}
			})
		}
	}
}

func TestDatagramCongestionControl(t *testing.T) {
	const mbit = 1e6 / 8
	for _, tc := range []struct {
		name    string
		link    ccSim
		warm    time.Duration
		minUse  float64
		maxWait time.Duration
	}{
		{"clean", ccSim{rate: 200 * mbit, rtt: 80 * time.Millisecond, queue: 4 << 20}, 20 * time.Second, 0.9, 120 * time.Millisecond},
		{"loss 0.2%", ccSim{rate: 200 * mbit, rtt: 80 * time.Millisecond, loss: 0.002, queue: 4 << 20}, 20 * time.Second, 0.85, 120 * time.Millisecond},
		{"loss 1%", ccSim{rate: 200 * mbit, rtt: 80 * time.Millisecond, loss: 0.01, queue: 4 << 20}, 20 * time.Second, 0.85, 120 * time.Millisecond},
		{"loss 3%", ccSim{rate: 200 * mbit, rtt: 80 * time.Millisecond, loss: 0.03, queue: 4 << 20}, 20 * time.Second, 0.8, 120 * time.Millisecond},
		{"long path", ccSim{rate: 300 * mbit, rtt: 180 * time.Millisecond, loss: 0.005, queue: 8 << 20}, 20 * time.Second, 0.8, 250 * time.Millisecond},
		{"reroute to longer path", ccSim{rate: 200 * mbit, rtt: 30 * time.Millisecond, queue: 4 << 20,
			change: func(l *ccSim, at time.Duration) {
				if at > 5*time.Second {
					l.rtt = 150 * time.Millisecond
				}
			}}, 20 * time.Second, 0.85, 200 * time.Millisecond},
		{"capacity drop", ccSim{rate: 200 * mbit, rtt: 60 * time.Millisecond, queue: 1 << 20,
			change: func(l *ccSim, at time.Duration) {
				if at > 5*time.Second {
					l.rate = 50 * mbit
				}
			}}, 20 * time.Second, 0.8, 200 * time.Millisecond},
		{"shallow buffer", ccSim{rate: 200 * mbit, rtt: 80 * time.Millisecond, loss: 0.002, queue: 100 << 10}, 20 * time.Second, 0.75, 20 * time.Millisecond},
		{"slow link", ccSim{rate: 10 * mbit, rtt: 60 * time.Millisecond, loss: 0.005, queue: 1 << 20}, 20 * time.Second, 0.85, 60 * time.Millisecond},
		{"2 Gbit/s", ccSim{rate: 2000 * mbit, rtt: 10 * time.Millisecond, queue: 8 << 20}, 20 * time.Second, 0.85, 20 * time.Millisecond},
		{"flow control limited", ccSim{rate: 200 * mbit, rtt: 80 * time.Millisecond, queue: 8 << 20, window: 4 << 20}, 20 * time.Second, 0.85, 20 * time.Millisecond},
		{"bulk after idle", ccSim{rate: 200 * mbit, rtt: 80 * time.Millisecond, loss: 0.002, queue: 4 << 20, trickle: 20 * time.Second}, 21 * time.Second, 0.85, 120 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := tc.link.run(tc.warm, tc.warm+10*time.Second)
			t.Logf("%-24s use=%.2f queue=%v drops=%d", tc.name, r.use, r.delay.Round(time.Millisecond), r.drops)
			if r.use < tc.minUse {
				t.Errorf("used %.0f%% of the link, want %.0f%%", 100*r.use, 100*tc.minUse)
			}
			if r.delay > tc.maxWait {
				t.Errorf("queueing delay %v, want at most %v", r.delay, tc.maxWait)
			}
		})
	}
}
