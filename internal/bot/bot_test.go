package bot

import (
	"context"
	"testing"

	"jarvis-bot/internal/store"
	"jarvis-bot/internal/tg"
)

type fakeUsers struct{ calls []string }

func (f *fakeUsers) UpsertFromTelegram(_ context.Context, tgID int64, username, firstName, lang string) (store.User, error) {
	f.calls = append(f.calls, username+"/"+firstName+"/"+lang)
	return store.User{TelegramID: tgID}, nil
}

func TestRecordUser(t *testing.T) {
	cases := []struct {
		name string
		msg  tg.Message
		want int
	}{
		{"private chat", tg.Message{ChatID: "42", From: tg.User{ID: 42, Username: "ann", FirstName: "Ann", LanguageCode: "ru"}}, 1},
		{"group chat", tg.Message{ChatID: "-100123", From: tg.User{ID: 42}}, 0},
		{"no sender", tg.Message{ChatID: "42"}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeUsers{}
			(&Bot{users: f}).recordUser(tc.msg)
			if len(f.calls) != tc.want {
				t.Fatalf("upserts = %v, want %d", f.calls, tc.want)
			}
			if tc.want == 1 && f.calls[0] != "ann/Ann/ru" {
				t.Fatalf("upsert args = %q", f.calls[0])
			}
		})
	}
}
