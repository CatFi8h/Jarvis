// Package importjson moves the pre-Postgres state into the database once:
// subscribers.json (chat → parser → prefs) becomes users rows with their GR
// preferences, and gr_searches.json becomes gr watches. Run it with
// `jarvis import-json`.
//
// It is idempotent — a Telegram id that already has a users row is left
// alone, and a search that already exists as an active watch with the same
// params is skipped — so running it twice is harmless. Everything happens in
// one transaction; dry-run rolls it back after computing the summary.
package importjson

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"jarvis-bot/internal/gr"
	"jarvis-bot/internal/store"
)

// Legacy file formats (field names as written by internal/subs and gr's old
// JSON store).
type legacyPrefs struct {
	Subscribed   bool `json:"subscribed"`
	Muted        bool `json:"muted"`
	HeartbeatOff bool `json:"heartbeat_off"`
}

type legacySubscriber struct {
	ChatID  string                 `json:"chat_id"`
	Parsers map[string]legacyPrefs `json:"parsers"`
}

type legacySearch struct {
	ID        int       `json:"id"`
	ChatID    string    `json:"chat_id"`
	FromCode  string    `json:"from_code"`
	ToCode    string    `json:"to_code"`
	Date      string    `json:"date"`
	DepTime   string    `json:"dep_time"`
	TrainNum  string    `json:"train_number"`
	CreatedAt time.Time `json:"created_at"`
	LastAlert time.Time `json:"last_alert"`
	Warned    bool      `json:"warned_not_found"`
}

type legacySearchFile struct {
	NextID   int            `json:"next_id"`
	Searches []legacySearch `json:"searches"`
}

// Options select the input files ("" = skip that file).
type Options struct {
	SubscribersFile string
	SearchesFile    string
	DryRun          bool
	Today           string // YYYY-MM-DD; searches dated before it are skipped (expired)
}

// Summary counts what happened.
type Summary struct {
	UsersCreated, UsersExisting        int
	SearchesImported, SearchesExisting int
	SearchesExpired                    int
	NikeSubscriptionsSkipped           int
	DryRun                             bool
	Notes                              []string
}

// Print writes a human-readable summary.
func (s Summary) Print(w io.Writer) {
	mode := "imported"
	if s.DryRun {
		mode = "DRY RUN — nothing written; would import"
	}
	fmt.Fprintf(w, "%s:\n", mode)
	fmt.Fprintf(w, "  users:    %d created, %d already present (left unchanged)\n", s.UsersCreated, s.UsersExisting)
	fmt.Fprintf(w, "  searches: %d imported, %d already present, %d skipped (date passed)\n",
		s.SearchesImported, s.SearchesExisting, s.SearchesExpired)
	if s.NikeSubscriptionsSkipped > 0 {
		fmt.Fprintf(w, "  nike:     %d subscription(s) not imported — those chats send /nike_start again\n", s.NikeSubscriptionsSkipped)
	}
	for _, n := range s.Notes {
		fmt.Fprintf(w, "  note: %s\n", n)
	}
}

// Beginner starts a transaction (a *pgxpool.Pool).
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Run imports the files in one transaction (rolled back for DryRun).
func Run(ctx context.Context, db Beginner, opt Options) (Summary, error) {
	sum := Summary{DryRun: opt.DryRun}
	var subs []legacySubscriber
	if err := readJSON(opt.SubscribersFile, &subs); err != nil {
		return sum, err
	}
	var sf legacySearchFile
	if err := readJSON(opt.SearchesFile, &sf); err != nil {
		return sum, err
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return sum, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op after Commit

	users := store.NewUsers(tx)
	watches := store.NewWatches(tx)

	for _, s := range subs {
		tgID, err := gr.ParseChatID(s.ChatID)
		if err != nil {
			sum.Notes = append(sum.Notes, fmt.Sprintf("subscriber %q skipped: %v", s.ChatID, err))
			continue
		}
		p := s.Parsers["gr"]
		if _, created, err := users.ImportLegacy(ctx, tgID, p.Subscribed, p.Muted, p.HeartbeatOff); err != nil {
			return sum, err
		} else if created {
			sum.UsersCreated++
		} else {
			sum.UsersExisting++
		}
		if s.Parsers["nike"].Subscribed {
			sum.NikeSubscriptionsSkipped++
		}
	}

	for _, ls := range sf.Searches {
		if ls.Date < opt.Today {
			sum.SearchesExpired++
			continue
		}
		tgID, err := gr.ParseChatID(ls.ChatID)
		if err != nil {
			sum.Notes = append(sum.Notes, fmt.Sprintf("search #%d skipped: %v", ls.ID, err))
			continue
		}
		u, err := users.ByTelegramID(ctx, tgID)
		if errors.Is(err, store.ErrNotFound) {
			// A search whose chat isn't in subscribers.json: creating a search
			// subscribed the chat in the old bot, so do the same.
			if u, _, err = users.ImportLegacy(ctx, tgID, true, false, false); err != nil {
				return sum, err
			}
			sum.UsersCreated++
		} else if err != nil {
			return sum, err
		}

		s := gr.Search{FromCode: ls.FromCode, ToCode: ls.ToCode, Date: ls.Date, DepTime: ls.DepTime, TrainNum: ls.TrainNum}
		params := gr.ParamsOf(s)
		if _, err := watches.FindActiveByParams(ctx, u.ID, "gr", params); err == nil {
			sum.SearchesExisting++
			continue
		} else if !errors.Is(err, store.ErrNotFound) {
			return sum, err
		}
		day, err := gr.ParseDay(ls.Date)
		if err != nil {
			sum.Notes = append(sum.Notes, fmt.Sprintf("search #%d skipped: bad date %q", ls.ID, ls.Date))
			continue
		}
		created := ls.CreatedAt
		if created.IsZero() {
			created = time.Now()
		}
		iw := store.ImportedWatch{
			NewWatch: store.NewWatch{
				UserID: u.ID, Provider: "gr", Params: params,
				TargetKey: gr.TargetKey(ls.FromCode, ls.ToCode, ls.Date), ExpiresOn: &day,
			},
			CreatedAt: created, WarnedNotFound: ls.Warned,
		}
		if !ls.LastAlert.IsZero() {
			la := ls.LastAlert
			iw.LastAlertAt = &la
		}
		if _, err := watches.Import(ctx, iw); err != nil {
			return sum, err
		}
		sum.SearchesImported++
	}
	if len(sf.Searches) > 0 || sf.NextID > 0 {
		sum.Notes = append(sum.Notes, "search ids are renumbered by Postgres; /gr_list shows the new ones")
	}

	if opt.DryRun {
		return sum, nil // deferred Rollback
	}
	if err := tx.Commit(ctx); err != nil {
		return sum, fmt.Errorf("commit: %w", err)
	}
	return sum, nil
}

func readJSON(path string, v any) error {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}
