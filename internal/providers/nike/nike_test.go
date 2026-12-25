package nike

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// testdata/availability.json is shaped like the discover availability API
// (two colorways in one group).
func TestPollAndMatch(t *testing.T) {
	body, err := os.ReadFile("testdata/availability.json")
	if err != nil {
		t.Fatal(err)
	}
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	p := New()
	p.base = srv.URL

	cases := []struct {
		name  string
		sizes string
		avail bool
	}{
		{"wanted size in stock", `["10"]`, true},
		{"wanted size sold out", `["9.5","10.5"]`, false},
		{"all sizes", `[]`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wp, err := p.ValidateParams(json.RawMessage(`{"group_key":"GbnAW5Hb","style_color":"if2857-600","sizes":` + tc.sizes + `}`))
			if err != nil {
				t.Fatal(err)
			}
			key := p.TargetKey(wp)
			if key != "GbnAW5Hb/IF2857-600/US/en" {
				t.Fatalf("target %q", key)
			}
			obs, err := p.Poll(context.Background(), key)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(gotPath, "/marketplace/US/language/en/consumerChannelId/"+webChannelID+"/groupKey/GbnAW5Hb") {
				t.Fatalf("path %s", gotPath)
			}
			if len(obs.Items) != 3 { // only the requested colorway
				t.Fatalf("items %+v", obs.Items)
			}
			if m := p.Match(wp, obs); m.Available != tc.avail {
				t.Fatalf("match %+v", m)
			}
		})
	}
}

func TestValidateParams(t *testing.T) {
	p := New()
	if _, err := p.ValidateParams(json.RawMessage(`{"group_key":"G"}`)); err == nil {
		t.Error("missing style_color should fail")
	}
	if _, err := p.ValidateParams(json.RawMessage(`{"group_key":"G/x","style_color":"S"}`)); err == nil {
		t.Error("slash in group key should fail")
	}
}
