package importjson_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jarvis-bot/internal/gr"
	"jarvis-bot/internal/importjson"
	"jarvis-bot/internal/platform/config"
	grprov "jarvis-bot/internal/providers/gr"
	"jarvis-bot/internal/store"
	"jarvis-bot/internal/store/storetest"
)

func TestImport(t *testing.T) {
	d := storetest.New(t)
	ctx := context.Background()
	opt := importjson.Options{
		SubscribersFile: "testdata/legacy_subscribers.json",
		SearchesFile:    "testdata/legacy_gr_searches.json",
		Today:           "2026-12-25",
	}

	// Dry run computes the summary and writes nothing.
	dry := opt
	dry.DryRun = true
	sum, err := importjson.Run(ctx, d.Pool, dry)
	if err != nil {
		t.Fatal(err)
	}
	if sum.UsersCreated != 4 || sum.SearchesImported != 3 || sum.SearchesExpired != 1 || sum.NikeSubscriptionsSkipped != 1 {
		t.Fatalf("dry-run summary: %+v", sum)
	}
	var n int
	_ = d.Pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&n)
	if n != 0 {
		t.Fatalf("dry run wrote %d users", n)
	}

	// Real run.
	sum, err = importjson.Run(ctx, d.Pool, opt)
	if err != nil {
		t.Fatal(err)
	}
	if sum.UsersCreated != 4 || sum.UsersExisting != 0 || sum.SearchesImported != 3 {
		t.Fatalf("summary: %+v", sum)
	}

	// The bot's view through gr.DBStore matches the JSON.
	st := gr.NewDBStore(store.NewUsers(d.Pool), store.NewWatches(d.Pool), nil)
	list, err := st.ChatSearches(ctx, "111")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("chat 111 has %d searches, want 2 (expired one skipped)", len(list))
	}
	s := list[0]
	if s.FromCode != "56014" || s.ToCode != "57151" || s.Date != "2030-01-15" || s.DepTime != "07:45" ||
		s.TrainNum != "803" || !s.Warned || s.LastAlert.IsZero() || s.CreatedAt.Format("2006-01-02") != "2026-12-01" {
		t.Fatalf("imported search: %+v", s)
	}
	if other, _ := st.ChatSearches(ctx, "444"); len(other) != 1 || other[0].TrainNum != "802" {
		t.Fatalf("chat 444 (only in searches file): %+v", other)
	}

	// /gr_list renders the imported searches (no network needed for list).
	w := gr.New(grprov.New(config.GR{}), st, nil)
	out := w.Handle("en", "111", "list", "")
	for _, want := range []string{"Your active searches (2)", "Tbilisi→Batumi 2030-01-15 N803 @ 07:45", "Batumi→Tbilisi 2030-01-16 @ 14:00"} {
		if !strings.Contains(out, want) {
			t.Errorf("/gr_list missing %q:\n%s", want, out)
		}
	}

	// Prefs: 222 muted + heartbeat off; 333 not subscribed; 444 subscribed via its search.
	users := store.NewUsers(d.Pool)
	alert, _ := users.GRTargets(ctx, true)
	beat, _ := users.GRTargets(ctx, false)
	if fmt.Sprint(alert) != "[111 444]" || fmt.Sprint(beat) != "[111 444]" {
		t.Fatalf("targets alert=%v heartbeat=%v", alert, beat)
	}
	if p, _ := st.Prefs(ctx, "222"); !p.Subscribed || !p.Muted || !p.HeartbeatOff {
		t.Fatalf("chat 222 prefs: %+v", p)
	}

	// Second run is a no-op.
	sum, err = importjson.Run(ctx, d.Pool, opt)
	if err != nil {
		t.Fatal(err)
	}
	if sum.UsersCreated != 0 || sum.UsersExisting != 3 || sum.SearchesImported != 0 || sum.SearchesExisting != 3 {
		t.Fatalf("second run summary: %+v", sum)
	}
	_ = d.Pool.QueryRow(ctx, "SELECT count(*) FROM watches").Scan(&n)
	if n != 3 {
		t.Fatalf("watches after re-run = %d, want 3", n)
	}
}
