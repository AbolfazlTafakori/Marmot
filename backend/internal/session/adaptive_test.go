package session

import (
	"testing"
	"time"
)

func TestAdaptiveDecision(t *testing.T) {
	for _, c := range []struct {
		name               string
		rate               uint64
		slow, fast, active int
		reason             string
	}{
		{"delayed ack", 150000, 39, 20, 2, "gain"},
		{"independent", 180000, 21, 20, 2, "gain"},
		{"shared", 101000, 70, 65, 1, "shared-queue-suspected"},
		{"uneven queue growth", 101000, 80, 31, 1, "latency-cost"},
		{"asymmetric", 101000, 70, 20, 1, "latency-cost"},
		{"plateau", 110000, 20, 20, 1, "no-gain"},
		{"queue despite gain", 180000, 50, 45, 1, "latency-cost"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var a laneTrial
			now := time.Unix(1, 0)
			var ack uint64
			sample := func(rate uint64, slow, fast int) {
				ack += rate
				now = now.Add(time.Second)
				a.tick(now, ack, 123, 2, time.Duration(slow)*time.Millisecond, time.Duration(fast)*time.Millisecond)
			}
			for range 4 {
				sample(100000, 20, 20)
			}
			if a.active != 2 {
				t.Fatal("missing probe")
			}
			sample(1<<20, 100, 100)
			sample(c.rate, c.slow, c.fast)
			sample(50000, 200, 200)
			sample(c.rate, c.slow, c.fast)
			if a.active != c.active || a.reason != c.reason {
				t.Fatalf("%+v", a)
			}
			for range 29 {
				sample(100000, 20, 20)
				if a.active != c.active {
					t.Fatal("flap")
				}
			}
			sample(100000, 20, 20)
			if a.active != 1 {
				t.Fatal("expected baseline after cooldown")
			}
			for range 3 {
				sample(100000, 20, 20)
			}
			for range 4 {
				sample(180000, 20, 20)
			}
			if a.active != 2 || a.reason != "gain" {
				t.Fatalf("no recovery %+v", a)
			}
		})
	}
}

func TestAdaptiveResetAndIsolation(t *testing.T) {
	var a laneTrial
	now := time.Unix(5, 0)
	for i := range 4 {
		a.tick(now.Add(time.Duration(i)*time.Second), uint64(i)*100000, 1, 3, time.Millisecond, time.Millisecond)
	}
	if a.active != 2 {
		t.Fatal(a)
	}
	for _, c := range []struct {
		secs     int
		ack, set uint64
		limit    int
	}{
		{4, 300000, 1, 3}, {4, 1, 1, 3}, {10, 500000, 1, 3}, {4, 500000, 2, 3}, {4, 500000, 1, 2},
	} {
		b := a
		b.tick(now.Add(time.Duration(c.secs)*time.Second), c.ack, c.set, c.limit, time.Millisecond, time.Millisecond)
		if b.active != 1 || b.count != 0 {
			t.Fatal(b)
		}
	}
	first, second := &mpPath{id: 1}, &mpPath{id: 2}
	s := &MPSession{order: []*mpPath{first, second}, trial: laneTrial{active: 1}}
	if s.eligibleNewLocked(second) {
		t.Fatal("warm spill contaminated baseline")
	}
	first.suspect = true
	if !s.eligibleNewLocked(second) {
		t.Fatal("standby failed to take over")
	}
	s.adaptLocked(Tuning{})
	if s.trial.active != 0 {
		t.Fatal("disable retained trial")
	}
}

func TestAdaptiveStepDownMultiple(t *testing.T) {
	a := laneTrial{limit: 4, active: 3, stable: 3, testLower: true, last: time.Unix(0, 0)}
	for i := 1; i <= 8; i++ {
		a.tick(time.Unix(int64(i), 0), uint64(i)*100000, 0, 4, time.Millisecond, time.Millisecond)
	}
	if a.active != 2 || a.stable != 2 {
		t.Fatal(a)
	}
}

func TestAdaptiveDecisionRecordedPressure(t *testing.T) {
	for _, tc := range []struct {
		name  string
		probe uint64
		delay time.Duration
		want  int
	}{
		{"observed", 8540000, 37446485, 2},
		{"queue despite improvement", 8540000, 60000000, 1},
		{"plateau", 7000000, 37446485, 1},
		{"small gain cannot excuse queue", 7850000, 37446485, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a laneTrial
			now := time.Unix(1, 0)
			var ack uint64
			sample := func(rate uint64, d time.Duration) {
				ack += rate
				now = now.Add(time.Second)
				a.tick(now, ack, 1, 2, d, d)
			}
			for range 4 {
				sample(6960000, 27341850)
			}
			sample(10000000, time.Millisecond)
			sample(tc.probe, tc.delay)
			sample(15000000, time.Millisecond)
			sample(tc.probe, tc.delay)
			if a.active != tc.want || a.stable != tc.want || a.retry.IsZero() {
				t.Fatalf("%+v", a)
			}
		})
	}
}

func TestAdaptiveBudgetContinuity(t *testing.T) {
	const base = 20 * time.Millisecond
	last := laneDelayBudget(base, 100000, 100000)
	for rate := 100001; rate <= 150000; rate++ {
		got := laneDelayBudget(base, 100000, float64(rate))
		if got < last || got-last > 2*time.Microsecond || got > 5*time.Millisecond+maxAckDelay || rate <= 112000 && got != 5*time.Millisecond {
			t.Fatalf("rate %d budget %s -> %s", rate, last, got)
		}
		last = got
	}
	if last != 5*time.Millisecond+maxAckDelay {
		t.Fatal(last)
	}
}
