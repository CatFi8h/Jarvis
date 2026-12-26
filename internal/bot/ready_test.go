package bot

import (
	"context"
	"testing"

	"jarvis-bot/internal/store/storetest"
)

func TestReady(t *testing.T) {
	if st := (&Bot{}).ready(context.Background()); st.OK || st.DB != "error" {
		t.Fatalf("no pool: %+v", st)
	}
	d := storetest.New(t)
	b := &Bot{pool: d.Pool}
	st := b.ready(context.Background())
	if !st.OK || st.DB != "ok" || st.Migrations != "ok" || st.Leader || st.Version == "" {
		t.Fatalf("migrated db: %+v", st)
	}
	b.leader.Store(true)
	if !b.ready(context.Background()).Leader {
		t.Fatal("leader flag not reported")
	}
}
