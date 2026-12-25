package gr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"jarvis-bot/internal/i18n"
	"jarvis-bot/internal/watch"
)

// seatsFixture returns the real ticket-search fixture with free seats added to
// N804 (the captured response is sold out); n=0 leaves it sold out.
func seatsFixture(t *testing.T, n int) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/response.json")
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		return raw
	}
	var doc [][]map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, r := range doc[0] {
		if r["rideNumber"] == float64(804) {
			r["availableSeatsClasses"] = []any{map[string]any{
				"availableNumberOfSeats": n,
				"seatClass":              map[string]any{"code": "E", "name": "Economy"},
				"priceOfSeats":           map[string]any{"amount": 35, "currencyCode": "GEL"},
			}}
		}
	}
	body, _ := json.Marshal(doc)
	return body
}

func TestPollAndMatch(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(b)
		gotBody = string(b)
		_, _ = w.Write(seatsFixture(t, 3))
	}))
	defer srv.Close()
	p := New(Config{APIEndpoint: srv.URL, CurlFile: t.TempDir() + "/none", Passengers: "1", Child: "0", Disabled: "0"})

	wp, err := p.ValidateParams(json.RawMessage(`{"from":"56014","to":"57151","date":"2026-08-19","train_no":"804"}`))
	if err != nil {
		t.Fatal(err)
	}
	key := p.TargetKey(wp)
	if key != "56014-57151-2026-08-19" {
		t.Fatalf("target key %q", key)
	}
	obs, err := p.Poll(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotBody, `"departureDateFrom":"2026-08-19"`) || !strings.Contains(gotBody, `"startStationCode":"56014"`) {
		t.Fatalf("request body %s", gotBody)
	}
	// One item per ride × class: N202 has 1 seat in the captured response, N804 got 3.
	if len(obs.Items) != 2 {
		t.Fatalf("items %+v", obs.Items)
	}
	it := obs.Items[1]
	if it.TrainNo != "804" || it.DepTime != "17:10" || it.Class != "Economy" || it.Free != 3 || *it.Price != 35 {
		t.Fatalf("N804 item %+v", it)
	}

	m := p.Match(wp, obs)
	d := m.Details.(MatchDetails)
	if !m.Available || d.Total != 3 || d.TrainNo != 804 || m.EnglishSummary() != "AVAILABLE — 3 seats (Economy: 3 @ 35 GEL)" || m.Warning.Key != "" {
		t.Fatalf("match %+v", m)
	}
	if !strings.Contains(m.Link, "gr.com.ge/en/search") {
		t.Fatalf("link %q", m.Link)
	}
	for lang, want := range map[string]string{"en": "Search #7 — seats available!", "ru": "Поиск #7 — появились места!"} {
		if txt := i18n.RenderHTML(lang, p.AlertMsg(7, wp, m)); !strings.Contains(txt, want) || !strings.Contains(txt, "N804") || !strings.Contains(txt, "Economy: 3 @ 35 GEL") {
			t.Fatalf("%s alert %q", lang, txt)
		}
	}

	missing, _ := p.ValidateParams(json.RawMessage(`{"from":"56014","to":"57151","date":"2026-08-19","train_no":"803"}`))
	m = p.Match(missing, obs)
	if m.Available || m.Warning.Key != "gr.diag.missing" || !strings.Contains(m.EnglishSummary(), "N803 is not in the results") {
		t.Fatalf("missing train match %+v", m)
	}
}

func TestValidateParams(t *testing.T) {
	p := New(Config{})
	for _, raw := range []string{
		`{"from":"56014","to":"56014","date":"2026-08-19","train_no":"1"}`,
		`{"from":"56014","to":"57151","date":"19.08.2026","train_no":"1"}`,
		`{"from":"56014","to":"57151","date":"2026-08-19"}`,
		`nope`,
	} {
		if _, err := p.ValidateParams(json.RawMessage(raw)); err == nil {
			t.Errorf("%s should be invalid", raw)
		}
	}
}

func TestPollHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	p := New(Config{APIEndpoint: srv.URL, CurlFile: t.TempDir() + "/none", Passengers: "1"})
	_, err := p.Poll(context.Background(), "56014-57151-2026-08-19")
	var hs watch.HTTPStatuser
	if err == nil || !errors.As(err, &hs) || hs.HTTPStatus() != 429 {
		t.Fatalf("want HTTP 429 error, got %v", err)
	}
}
