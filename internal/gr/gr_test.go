package gr

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/platform/config"
	grprov "jarvis-bot/internal/providers/gr"
	"jarvis-bot/internal/watch"
)

const fixtures = "../providers/gr/testdata/"

// fakeChecker returns scripted results and records which ids were checked.
type fakeChecker struct {
	result  func(id int64) watch.CheckResult
	checked [][]int64
	err     error
}

func (f *fakeChecker) CheckNow(_ context.Context, ids ...int64) (map[int64]watch.CheckResult, error) {
	f.checked = append(f.checked, ids)
	if f.err != nil {
		return nil, f.err
	}
	out := map[int64]watch.CheckResult{}
	for _, id := range ids {
		out[id] = f.result(id)
	}
	return out, nil
}
func (f *fakeChecker) Interval(context.Context, string) time.Duration { return time.Minute }
func (f *fakeChecker) State(string) (watch.ProviderState, bool) {
	return watch.ProviderState{Name: "gr", Breaker: watch.BreakerClosed, Polls: 7}, true
}

func soldOut(int64) watch.CheckResult {
	return watch.CheckResult{Match: watch.MatchResult{Summary: "no seats (sold out)",
		Details: grprov.MatchDetails{Found: true, TrainNo: 804}}}
}

// newTestApp serves the real schedule + ticket-search fixtures for /gr_trains.
func newTestApp(t *testing.T, chk *fakeChecker) (*App, *memStore) {
	t.Helper()
	sched, _ := os.ReadFile(fixtures + "schedules.json")
	rides, _ := os.ReadFile(fixtures + "response.json")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/schedules" {
			_, _ = w.Write(sched)
			return
		}
		_, _ = w.Write(rides)
	}))
	t.Cleanup(srv.Close)
	prov := grprov.New(config.GR{APIEndpoint: srv.URL + "/search", ScheduleEndpoint: srv.URL + "/schedules",
		CurlFile: filepath.Join(t.TempDir(), "none"), Passengers: "1", Child: "0", Disabled: "0"})
	st := newMemStore()
	if chk == nil {
		chk = &fakeChecker{result: soldOut}
	}
	return New(prov, st, chk), st
}

func TestParseTarget(t *testing.T) {
	if tm, num, err := parseTarget([]string{"6:00"}); err != nil || tm != "06:00" || num != "" {
		t.Errorf("6:00 → %q %q %v", tm, num, err)
	}
	if tm, num, err := parseTarget([]string{"N803", "08:15"}); err != nil || tm != "08:15" || num != "803" {
		t.Errorf("N803 08:15 → %q %q %v", tm, num, err)
	}
	if _, _, err := parseTarget([]string{}); err == nil {
		t.Error("empty target should error")
	}
	if _, _, err := parseTarget([]string{"morning"}); err == nil {
		t.Error("junk target should error")
	}
}

func TestCommandsAreChatScoped(t *testing.T) {
	a, st := newTestApp(t, nil)
	ctx := context.Background()
	s1, _ := st.AddSearch(ctx, Search{ChatID: "1", FromCode: grprov.TbilisiCode, ToCode: grprov.BatumiCode, Date: "2030-01-02", DepTime: "06:00"})
	s2, _ := st.AddSearch(ctx, Search{ChatID: "2", FromCode: grprov.BatumiCode, ToCode: grprov.TbilisiCode, Date: "2030-01-03", TrainNum: "802"})
	id := func(s Search) string { return strconv.FormatInt(s.ID, 10) }

	if got := a.Handle("en", "1", "cancel", id(s2)); !strings.Contains(got, "not found") {
		t.Errorf("chat 1 cancelling chat 2's search: %q", got)
	}
	if got := a.Handle("en", "1", "check", id(s2)); !strings.Contains(got, "not found") {
		t.Errorf("chat 1 checking chat 2's search: %q", got)
	}
	if got := a.Handle("en", "1", "list", ""); !strings.Contains(got, "#"+id(s1)) || strings.Contains(got, "#"+id(s2)) {
		t.Errorf("chat 1 list: %q", got)
	}
	if got := a.Handle("en", "1", "cancel", id(s1)); !strings.Contains(got, "cancelled") {
		t.Errorf("own cancel: %q", got)
	}
	if got := a.Handle("en", "2", "cancel", "all"); !strings.Contains(got, "Cancelled 1") {
		t.Errorf("cancel all: %q", got)
	}
	_ = a.Handle("en", "1", "start", "")
	_ = a.Handle("en", "1", "stop", "")
	_ = a.Handle("en", "1", "heartbeat_off", "")
	if p, _ := st.Prefs(ctx, "1"); !p.Subscribed || !p.Muted || !p.HeartbeatOff {
		t.Errorf("prefs after stop/heartbeat_off: %+v", p)
	}
}

func TestSearchChecksOnceAndRenders(t *testing.T) {
	chk := &fakeChecker{result: func(id int64) watch.CheckResult {
		return watch.CheckResult{WatchID: id, Match: watch.MatchResult{Available: true, Summary: "AVAILABLE — 3 seats (Economy: 3 @ 35 GEL)",
			Details: grprov.MatchDetails{Found: true, TrainNo: 804, Total: 3, Breakdown: "Economy: 3 @ 35 GEL", BookURL: "https://gr.com.ge/x"}}}
	}}
	a, st := newTestApp(t, chk)
	date := time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	got := a.Handle("en", "5", "search", "tb "+date+" 804")
	if !strings.Contains(got, "started") || !strings.Contains(got, "✅ 3 seats") || !strings.Contains(got, "every 1m0s") {
		t.Fatalf("search reply %q", got)
	}
	if len(chk.checked) != 1 || len(chk.checked[0]) != 1 {
		t.Fatalf("checks %v", chk.checked)
	}
	if got := a.Handle("en", "5", "search", "tb "+date+" 804"); !strings.Contains(got, "already watch") {
		t.Fatalf("duplicate: %q", got)
	}
	if p, _ := st.Prefs(context.Background(), "5"); !p.Subscribed {
		t.Fatal("creating a search should subscribe the chat")
	}

	// /gr_check of all searches is one CheckNow call (the scheduler groups by target).
	_ = a.Handle("en", "5", "search", "tb "+date+" 17:10")
	chk.checked = nil
	if got := a.Handle("en", "5", "check", ""); strings.Count(got, "✅") != 2 {
		t.Fatalf("check all: %q", got)
	}
	if len(chk.checked) != 1 || len(chk.checked[0]) != 2 {
		t.Fatalf("check all calls %v", chk.checked)
	}

	chk.err = errors.New("boom")
	if got := a.Handle("en", "5", "check", ""); !strings.Contains(got, "Check failed") {
		t.Fatalf("check error: %q", got)
	}
}

func TestTrainsWatchedMark(t *testing.T) {
	a, st := newTestApp(t, nil)
	_, _ = st.AddSearch(context.Background(), Search{ChatID: "chat1", FromCode: grprov.TbilisiCode, ToCode: grprov.BatumiCode,
		Date: "2026-09-08", TrainNum: "804", DepTime: "17:10"})
	trains, err := a.trains("chat1", grprov.TbilisiCode, grprov.BatumiCode, "2026-09-08")
	if err != nil {
		t.Fatal(err)
	}
	if len(trains) == 0 {
		t.Fatal("no trains")
	}
	for _, tr := range trains {
		if want := tr.Number == 804; tr.Watched != want {
			t.Errorf("N%d watched = %v, want %v", tr.Number, tr.Watched, want)
		}
	}
}

func TestStatusLine(t *testing.T) {
	a, _ := newTestApp(t, nil)
	_ = a.Handle("en", "9", "start", "")
	got := a.StatusLine("en", "9")
	if !strings.Contains(got, "Polls: 7") || !strings.Contains(got, "alerts: on | heartbeat: on") {
		t.Fatalf("status %q", got)
	}
}

func TestRepliesInUserLanguage(t *testing.T) {
	a, st := newTestApp(t, nil)
	_, _ = st.AddSearch(context.Background(), Search{ChatID: "4", FromCode: grprov.TbilisiCode, ToCode: grprov.BatumiCode,
		Date: "2030-01-02", TrainNum: "804", LastResultMsg: i18n.M("gr.result.sold_out")})
	cases := map[string][]string{
		"en": {"Your active searches (1):", "no seats (sold out)"},
		"ru": {"Ваши активные поиски (1):", "мест нет (всё продано)"},
		"ka": {"თქვენი აქტიური ძიებები (1):", "ადგილები არ არის (გაყიდულია)"},
	}
	for lang, want := range cases {
		got := a.Handle(lang, "4", "list", "")
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s list missing %q:\n%s", lang, w, got)
			}
		}
	}
	if got := a.Handle("ru", "4", "search", "tb 1999-01-01 804"); !strings.Contains(got, "уже прошла") {
		t.Errorf("ru past date: %q", got)
	}
}

func TestParseDateSalesWindow(t *testing.T) {
	now := time.Now()
	last := grprov.LastSaleDate(now)
	if d, err := parseDate(last); err != nil || d != last {
		t.Fatalf("last sale day %s: %q %v", last, d, err)
	}
	day, _ := time.Parse("2006-01-02", last)
	tooFar := day.AddDate(0, 0, 1).Format("2006-01-02")
	_, err := parseDate(tooFar)
	if !IsInvalid(err) || !strings.Contains(Message("en", err), "up to "+last) {
		t.Fatalf("%s: %v", tooFar, err)
	}
	if d, err := parseDate("today"); err != nil || d != grprov.Today(now) {
		t.Fatalf("today %q %v", d, err)
	}
}
