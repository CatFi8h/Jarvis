package watch

import (
	"context"
	"testing"
	"time"
)

func newTestScheduler(p Provider, st Store, set fakeSettings) (*Scheduler, *clock) {
	c := &clock{t: time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)}
	return NewScheduler(NewRegistry(p), st, set, c.Now), c
}

// run advances the fake clock in tick steps for d, ticking each time.
func run(s *Scheduler, c *clock, d time.Duration) {
	for end := c.Now().Add(d); c.Now().Before(end); c.Add(tickEvery) {
		s.Tick(context.Background())
	}
}

func TestOneRequestPerTargetPerInterval(t *testing.T) {
	p := newFakeProvider()
	// Three users watch the same route+date; a fourth watches another one.
	st := newFakeStore(fakeWatch(1, 100, "A"), fakeWatch(2, 200, "A"), fakeWatch(3, 300, "A"), fakeWatch(4, 400, "B"))
	s, c := newTestScheduler(p, st, fakeSettings{"fake.check_interval": time.Minute, "fake.max_rps": 10.0})

	s.Tick(context.Background())
	if p.count("A") != 1 || p.count("B") != 1 {
		t.Fatalf("first tick polls A=%d B=%d, want 1 each", p.count("A"), p.count("B"))
	}
	// Jitter keeps the next poll within [0.8, 1.2] × interval: nothing before 48 s.
	run(s, c, 45*time.Second)
	if p.count("A") != 1 {
		t.Fatalf("polled A %d times within 45 s", p.count("A"))
	}
	// Over 10 more minutes: one poll per interval (±20 % jitter) → 8..13.
	run(s, c, 10*time.Minute)
	if n := p.count("A"); n < 1+8 || n > 1+13 {
		t.Fatalf("A polled %d times in ~10.75 min at 1/min", n)
	}
	if len(st.polls) != p.count("A")+p.count("B") {
		t.Fatalf("poll_runs %d != polls %d", len(st.polls), p.count("A")+p.count("B"))
	}
	// Every watch on A got the shared result.
	for _, w := range st.watches[:3] {
		if w.LastResult != "none" {
			t.Fatalf("watch %d result %q", w.ID, w.LastResult)
		}
	}
}

func TestRateLimitAcrossTargets(t *testing.T) {
	p := newFakeProvider()
	st := newFakeStore(fakeWatch(1, 1, "A"), fakeWatch(2, 1, "B"), fakeWatch(3, 1, "C"))
	// 0.1 req/s: at most one poll per 10 s regardless of how many targets are due.
	s, c := newTestScheduler(p, st, fakeSettings{"fake.check_interval": time.Hour, "fake.max_rps": 0.1})
	s.Tick(context.Background())
	if got := p.count("A") + p.count("B") + p.count("C"); got != 1 {
		t.Fatalf("first tick polled %d targets, want 1", got)
	}
	run(s, c, 25*time.Second) // tokens at +10 s and +20 s
	if got := p.count("A") + p.count("B") + p.count("C"); got != 3 {
		t.Fatalf("after 25 s polled %d, want 3", got)
	}
}

func TestBreakerOpensAndRecovers(t *testing.T) {
	p := newFakeProvider()
	p.fail = true
	ws := []Watch{}
	for i, tg := range []string{"A", "B", "C", "D", "E", "F"} {
		ws = append(ws, fakeWatch(int64(i+1), 1, tg))
	}
	st := newFakeStore(ws...)
	s, c := newTestScheduler(p, st, fakeSettings{"fake.check_interval": time.Minute, "fake.max_rps": 100.0})

	s.Tick(context.Background()) // A..E fail → open; F is not polled
	total := func() int {
		n := 0
		for _, tg := range []string{"A", "B", "C", "D", "E", "F"} {
			n += p.count(tg)
		}
		return n
	}
	if total() != 5 {
		t.Fatalf("polls before breaker opened = %d, want 5", total())
	}
	if ps, _ := s.State("fake"); ps.Breaker != BreakerOpen {
		t.Fatalf("breaker %q, want open", ps.Breaker)
	}
	if res, _ := s.CheckNow(context.Background(), 6); res[6].Err != ErrProviderPaused {
		t.Fatalf("CheckNow while open: %+v", res[6])
	}
	run(s, c, 4*time.Minute+55*time.Second)
	if total() != 5 {
		t.Fatalf("polled %d times while open", total())
	}

	// After the 5 min cooldown a trial poll goes through; it succeeds → closed.
	p.mu.Lock()
	p.fail = false
	p.mu.Unlock()
	run(s, c, 10*time.Second)
	if ps, _ := s.State("fake"); ps.Breaker != BreakerClosed {
		t.Fatalf("after recovery breaker %q, want closed", ps.Breaker)
	}
	if total() < 6 {
		t.Fatalf("no trial poll after cooldown")
	}
	// F (never polled) and the recovered targets poll normally again.
	run(s, c, 20*time.Minute)
	if p.count("F") == 0 {
		t.Fatal("F never polled after recovery")
	}
}

func TestBreakerReopensOnFailedTrial(t *testing.T) {
	p := newFakeProvider()
	p.fail = true
	ws := []Watch{}
	for i, tg := range []string{"A", "B", "C", "D", "E"} {
		ws = append(ws, fakeWatch(int64(i+1), 1, tg))
	}
	s, c := newTestScheduler(p, newFakeStore(ws...), fakeSettings{"fake.check_interval": time.Minute, "fake.max_rps": 100.0})
	s.Tick(context.Background())
	c.Add(5 * time.Minute)
	s.Tick(context.Background()) // one half-open trial, fails
	if ps, _ := s.State("fake"); ps.Breaker != BreakerOpen || ps.OpenUntil.Sub(c.Now()) != breakerCooldown {
		t.Fatalf("failed trial should re-open for a full cooldown: %+v", ps)
	}
}

func TestBackoffCap(t *testing.T) {
	cases := []struct {
		n    int
		want time.Duration
	}{{0, time.Minute}, {1, 2 * time.Minute}, {3, 8 * time.Minute}, {4, 15 * time.Minute}, {20, 15 * time.Minute}}
	for _, tc := range cases {
		if got := backoff(time.Minute, tc.n); got != tc.want {
			t.Errorf("backoff(1m, %d) = %s, want %s", tc.n, got, tc.want)
		}
	}
}

func TestSnapshotsOnlyOnChange(t *testing.T) {
	p := newFakeProvider()
	p.items = []SeatItem{{TrainNo: "804", Class: "Economy", Free: 3}, {TrainNo: "804", Class: "First", Free: 1}}
	st := newFakeStore(fakeWatch(1, 1, "A"))
	s, c := newTestScheduler(p, st, fakeSettings{"fake.check_interval": time.Minute, "fake.max_rps": 10.0})
	step := func() { c.Add(2 * time.Minute); s.Tick(context.Background()) }

	s.Tick(context.Background())
	if len(st.snaps) != 2 {
		t.Fatalf("first poll: %d snapshot rows, want 2", len(st.snaps))
	}
	step() // unchanged
	if len(st.snaps) != 2 {
		t.Fatalf("unchanged poll wrote rows: %+v", st.snaps)
	}
	p.mu.Lock()
	p.items = []SeatItem{{TrainNo: "804", Class: "Economy", Free: 2}} // Economy changed, First vanished
	p.mu.Unlock()
	step()
	if len(st.snaps) != 4 || st.snaps[2] != (SeatItem{TrainNo: "804", Class: "Economy", Free: 2}) ||
		st.snaps[3] != (SeatItem{TrainNo: "804", Class: "First", Free: 0}) {
		t.Fatalf("after change: %+v", st.snaps)
	}
	step() // First stays gone: no second zero row
	if len(st.snaps) != 4 {
		t.Fatalf("vanished class recorded twice: %+v", st.snaps)
	}
}

func TestAlertRules(t *testing.T) {
	p := newFakeProvider()
	muted := fakeWatch(2, 200, "A")
	muted.Muted = true
	st := newFakeStore(fakeWatch(1, 100, "A"), muted)
	s, c := newTestScheduler(p, st, fakeSettings{"fake.check_interval": time.Minute, "fake.max_rps": 10.0,
		"alert_repeat": 10 * time.Minute})
	step := func(d time.Duration) { c.Add(d); s.Tick(context.Background()) }

	s.Tick(context.Background())
	if st.kinds()[KindAlert] != 0 {
		t.Fatal("alert without seats")
	}
	p.mu.Lock()
	p.avail = true
	p.mu.Unlock()
	step(2 * time.Minute) // becomes available → alert for the unmuted watch only
	if st.kinds()[KindAlert] != 1 || st.notes[0].UserID != 100 || *st.notes[0].WatchID != 1 ||
		st.notes[0].Link != "https://x.example/{lang}/book" || st.notes[0].LinkHint != "N812 17:10" {
		t.Fatalf("notifications %+v", st.notes)
	}
	step(2 * time.Minute) // still available, within alert_repeat → quiet
	if st.kinds()[KindAlert] != 1 {
		t.Fatalf("re-alerted within alert_repeat: %d", st.kinds()[KindAlert])
	}
	step(10 * time.Minute) // repeat window passed
	if st.kinds()[KindAlert] != 2 {
		t.Fatalf("no repeat alert after alert_repeat: %d", st.kinds()[KindAlert])
	}
}

func TestHeartbeat(t *testing.T) {
	p := newFakeProvider()
	off := fakeWatch(3, 300, "A")
	off.HeartbeatOff = true
	st := newFakeStore(fakeWatch(1, 100, "A"), fakeWatch(2, 100, "B"), off)
	s, c := newTestScheduler(p, st, fakeSettings{"fake.check_interval": time.Minute, "fake.max_rps": 10.0,
		"heartbeat_every": time.Hour})
	run(s, c, 59*time.Minute)
	if st.kinds()[KindHeartbeat] != 0 {
		t.Fatal("heartbeat before heartbeat_every")
	}
	run(s, c, 2*time.Minute)
	if st.kinds()[KindHeartbeat] != 1 || st.notes[0].UserID != 100 {
		t.Fatalf("want one heartbeat for user 100 (two watches), got %+v", st.notes)
	}
}

func TestCheckNowSharesTargetAndDoesNotAlert(t *testing.T) {
	p := newFakeProvider()
	p.avail = true
	st := newFakeStore(fakeWatch(1, 100, "A"), fakeWatch(2, 100, "A"))
	s, _ := newTestScheduler(p, st, fakeSettings{"fake.max_rps": 100.0})
	res, err := s.CheckNow(context.Background(), 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if p.count("A") != 1 || !res[1].Match.Available || !res[2].Match.Available {
		t.Fatalf("polls=%d results=%+v", p.count("A"), res)
	}
	if len(st.notes) != 0 {
		t.Fatalf("CheckNow queued %+v", st.notes)
	}
	// The scheduler doesn't immediately re-poll a target CheckNow just fetched.
	s.Tick(context.Background())
	if p.count("A") != 1 {
		t.Fatalf("Tick re-polled right after CheckNow (%d)", p.count("A"))
	}
}

func TestDailyExpiryInTbilisiTime(t *testing.T) {
	p := newFakeProvider()
	st := newFakeStore()
	s, c := newTestScheduler(p, st, fakeSettings{})
	c.t = time.Date(2027, 1, 10, 19, 30, 0, 0, time.UTC) // 23:30 in Tbilisi
	s.Tick(context.Background())
	s.Tick(context.Background())
	c.Add(time.Hour) // 00:30 next day in Tbilisi, still Jan 10 UTC
	s.Tick(context.Background())
	if len(st.expiredAt) != 2 || st.expiredAt[0].Format("2006-01-02") != "2027-01-10" || st.expiredAt[1].Format("2006-01-02") != "2027-01-11" {
		t.Fatalf("expiry runs: %v", st.expiredAt)
	}
}

// An admin changing <provider>.check_interval applies to the next scheduled
// poll without a restart (the scheduler reads the setting every time).
func TestIntervalChangeAppliesWithoutRestart(t *testing.T) {
	p := newFakeProvider()
	st := newFakeStore(fakeWatch(1, 1, "A"))
	set := fakeSettings{"fake.check_interval": time.Minute, "fake.max_rps": 10.0}
	s, c := newTestScheduler(p, st, set)
	run(s, c, 10*time.Minute)
	if n := p.count("A"); n < 8 {
		t.Fatalf("polled %d times in 10 min at 1/min", n)
	}
	before := p.count("A")
	set["fake.check_interval"] = 20 * time.Minute
	run(s, c, 60*time.Minute)
	// One poll already scheduled at the old interval, then ~3 at 20 min (±20 %).
	if n := p.count("A") - before; n < 3 || n > 5 {
		t.Fatalf("polled %d times in 60 min after switching to 20 min", n)
	}
}

func TestLocalizeLink(t *testing.T) {
	if got := LocalizeLink("https://gr.com.ge/{lang}/search?a=1", "ka"); got != "https://gr.com.ge/ka/search?a=1" {
		t.Fatal(got)
	}
	if got := LocalizeLink("https://gr.com.ge/en/search", "ru"); got != "https://gr.com.ge/en/search" { // old rows
		t.Fatal(got)
	}
}
