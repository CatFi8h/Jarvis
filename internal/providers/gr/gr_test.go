package gr

import (
	"os"
	"testing"
)

// testdata/response.json is a real gr.com.ge ticket-search response for
// Tbilisi→Batumi: N202 (international, Yerevan→Batumi, departs Tbilisi 00:45)
// and N804 (departs Tbilisi 17:10).
func loadFixture(t *testing.T) []ride {
	t.Helper()
	body, err := os.ReadFile("testdata/response.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	rides, err := parseRides(body)
	if err != nil {
		t.Fatalf("parseRides: %v", err)
	}
	return rides
}

func TestSegmentTimesPreferred(t *testing.T) {
	rides := loadFixture(t)
	if len(rides) != 2 {
		t.Fatalf("want 2 rides, got %d", len(rides))
	}
	// N202's ride origin is Yerevan (dep 14:00) but the searched segment departs
	// Tbilisi at 00:45 — hhmm must report the segment time.
	if got := rides[0].hhmm(); got != "00:45" {
		t.Errorf("N202 hhmm = %q, want 00:45 (Tbilisi departure, not Yerevan)", got)
	}
	if got := rides[1].hhmm(); got != "17:10" {
		t.Errorf("N804 hhmm = %q, want 17:10", got)
	}
	if got := rides[0].arrHHMM(); got != "07:07" {
		t.Errorf("N202 arrHHMM = %q, want 07:07", got)
	}
}

func TestFindRide(t *testing.T) {
	rides := loadFixture(t)
	cases := []struct {
		name    string
		search  Params
		wantNum int
		wantOK  bool
	}{
		{"by number", Params{TrainNo: "804"}, 804, true},
		{"by segment time", Params{DepTime: "17:10"}, 804, true},
		{"by loose time", Params{DepTime: "0:45"}, 202, true},
		{"number+time match", Params{TrainNo: "202", DepTime: "00:45"}, 202, true},
		{"number+wrong time", Params{TrainNo: "202", DepTime: "14:00"}, 0, false}, // Yerevan time must NOT match
		{"missing train", Params{TrainNo: "803"}, 0, false},
	}
	for _, tc := range cases {
		r, ok := findRide(rides, &tc.search)
		if ok != tc.wantOK {
			t.Errorf("%s: ok=%v want %v", tc.name, ok, tc.wantOK)
			continue
		}
		if ok && r.RideNumber != tc.wantNum {
			t.Errorf("%s: got N%d want N%d", tc.name, r.RideNumber, tc.wantNum)
		}
	}
}

func TestParseDirection(t *testing.T) {
	if from, to, ok := ParseDirection("tb"); !ok || from != TbilisiCode || to != BatumiCode {
		t.Errorf("tb → %s,%s,%v", from, to, ok)
	}
	if from, to, ok := ParseDirection("Batumi-Tbilisi"); !ok || from != BatumiCode || to != TbilisiCode {
		t.Errorf("Batumi-Tbilisi → %s,%s,%v", from, to, ok)
	}
	if _, _, ok := ParseDirection("x"); ok {
		t.Error("x should not parse")
	}
}

func TestApplyOverridesRewritesBody(t *testing.T) {
	c := &Config{Passengers: "1", Child: "0", Disabled: "0"}
	r := &request{
		method: "POST",
		url:    "https://gr.com.ge/api/ticket-search",
		body:   `{"startStationCode":"57151","endStationCode":"56014","departureDateFrom":"2026-08-01","routeType":0}`,
	}
	out := applyOverrides(c, r, TbilisiCode, BatumiCode, "2026-09-15")
	want := `{"startStationCode":"56014","endStationCode":"57151","departureDateFrom":"2026-09-15","routeType":0}`
	if out.body != want {
		t.Errorf("body = %s\nwant %s", out.body, want)
	}
}
