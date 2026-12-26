// Package devseed fills a development database with fake users, watches,
// poll runs, notifications and audit entries, so the admin panel can be tried
// (and its queries timed) at realistic size — `make seed-dev`.
//
// Safety: it only talks to a Postgres server on this machine (localhost,
// 127.0.0.1, ::1) and only writes to its own database (default jarvis_dev,
// created next to the one in DATABASE_URL), which it wipes first. The real
// database is never touched. Seeded users are muted with heartbeats off, so a
// bot accidentally pointed at the dev database stays quiet.
package devseed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jarvis-bot/internal/platform/db"
	"jarvis-bot/internal/store"
)

// Budget is the per-query latency target for admin reads on seeded data.
const Budget = 100 * time.Millisecond

// Options for Run.
type Options struct {
	Users    int    // fake users to create (default 10 000)
	Database string // dev database name (default jarvis_dev)
	Out      io.Writer
}

var localHosts = []string{"localhost", "127.0.0.1", "::1"}

// Open returns a pool on the dev database next to baseURL, creating it if
// needed. It refuses non-local servers and the base database itself.
func Open(ctx context.Context, baseURL, name string) (*pgxpool.Pool, error) {
	pc, err := pgxpool.ParseConfig(baseURL)
	if err != nil {
		return nil, errors.New("DATABASE_URL: cannot parse connection string")
	}
	if !slices.Contains(localHosts, pc.ConnConfig.Host) {
		return nil, fmt.Errorf("seed-dev only runs against a local Postgres (host is %q)", pc.ConnConfig.Host)
	}
	if name == "" || name == pc.ConnConfig.Database || !strings.HasSuffix(name, "_dev") {
		return nil, fmt.Errorf("dev database name must end in _dev and differ from DATABASE_URL's (%q)", name)
	}
	base, err := db.OpenConfig(ctx, pc)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	var exists bool
	if err := base.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check database: %w", err)
	}
	if !exists {
		if _, err := base.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
			return nil, fmt.Errorf("create database %s: %w", name, err)
		}
	}
	dev := pc.Copy()
	dev.ConnConfig.Database = name
	return db.OpenConfig(ctx, dev)
}

// Seed wipes the dev database's data and inserts n fake users with watches,
// 48 h of poll runs, 30 days of alerts and activity, and audit entries.
func Seed(ctx context.Context, pool *pgxpool.Pool, n int) error {
	steps := []struct{ name, sql string }{
		{"wipe", `TRUNCATE users, sessions, watches, poll_runs, seat_snapshots, notifications, audit_log,
			user_activity_days RESTART IDENTITY CASCADE`},
		{"users", `
INSERT INTO users (telegram_id, username, first_name, lang, plan, banned_at, blocked_bot_at,
                   created_at, last_seen_at, gr_subscribed, gr_muted, gr_heartbeat_off)
SELECT 7000000000 + i, 'seed_' || i, 'Seed ' || i, (ARRAY['en','ru','ka'])[1 + i % 3], 'free',
       CASE WHEN i % 200 = 0 THEN now() - random() * interval '30 days' END,
       CASE WHEN i % 50 = 0 THEN now() - random() * interval '30 days' END,
       now() - random() * interval '120 days', now() - random() * interval '30 days', true, true, true
FROM generate_series(1, $1::int) i`},
		{"activity", `
INSERT INTO user_activity_days (day, user_id)
SELECT d::date, u.id FROM users u, generate_series(current_date - 30, current_date, interval '1 day') d
WHERE random() < 0.15`},
		{"watches", `
INSERT INTO watches (user_id, provider, params, target_key, status, muted, last_result, available, expires_on, created_at)
SELECT u.id, 'gr', jsonb_build_object('from', x.f, 'to', x.t, 'date', x.d::text, 'dep_time', x.dep, 'train_no', x.no),
       x.f || '-' || x.t || '-' || x.d::text, x.st, true,
       CASE WHEN x.av THEN 'AVAILABLE — 3 seats' ELSE 'Sold out' END, x.av, x.d, now() - random() * interval '20 days'
FROM users u, generate_series(1, 3) k,
LATERAL (SELECT
  CASE WHEN (u.id + k) % 2 = 0 THEN '56014' ELSE '57151' END AS f,
  CASE WHEN (u.id + k) % 2 = 0 THEN '57151' ELSE '56014' END AS t,
  CASE WHEN s.r < 0.15 THEN current_date - 1 - (u.id % 20)::int ELSE current_date + ((u.id * k) % 30)::int END AS d,
  (ARRAY['08:00','12:35','17:10','23:55'])[1 + (u.id + k) % 4] AS dep,
  (ARRAY['804','806','812','818'])[1 + (u.id + k) % 4] AS no,
  CASE WHEN s.r < 0.15 THEN 'expired' WHEN s.r < 0.20 THEN 'cancelled' WHEN s.r < 0.30 THEN 'paused' ELSE 'active' END AS st,
  s.r > 0.9 AS av
  FROM (SELECT random() AS r) s) x`},
		{"poll runs", `
INSERT INTO poll_runs (provider, target_key, started_at, duration_ms, http_status, ok, error)
SELECT 'gr', t.target_key, m, (150 + random() * 1800)::int,
       CASE WHEN e.fail THEN (ARRAY[502, 503, 429, 500])[1 + (extract(minute FROM m)::int % 4)] ELSE 200 END,
       NOT e.fail,
       CASE WHEN e.fail THEN (ARRAY['upstream 502 Bad Gateway', 'timeout after 45s', 'upstream 429 Too Many Requests',
                                    'decode response: unexpected EOF'])[1 + (extract(minute FROM m)::int % 4)] END
FROM (SELECT DISTINCT target_key FROM watches WHERE status = 'active') t,
     generate_series(now() - interval '48 hours', now(), interval '1 minute') m,
     LATERAL (SELECT random() < 0.03 AS fail) e`},
		{"alerts", `
INSERT INTO notifications (user_id, watch_id, kind, payload, status, attempts, sent_at, created_at)
SELECT w.user_id, w.id, 'alert', '{"msg":{"key":"broadcast","args":{"text":"Seeded seat alert"}}}', 'sent', 1, c, c
FROM watches w, LATERAL (SELECT now() - random() * interval '30 days' AS c) t
WHERE w.id % 2 = 0`},
		{"audit", `
INSERT INTO audit_log (actor_user_id, action, entity, data, at)
SELECT 1 + (i % 5), (ARRAY['user.ban','user.unban','settings.update','user.plan'])[1 + i % 4],
       'user:' || (10 + i), '{}', now() - i * interval '1 hour'
FROM generate_series(1, 500) i`},
		{"analyze", `ANALYZE`},
	}
	for _, s := range steps {
		var err error
		if strings.Contains(s.sql, "$1") {
			_, err = pool.Exec(ctx, s.sql, n)
		} else {
			_, err = pool.Exec(ctx, s.sql)
		}
		if err != nil {
			return fmt.Errorf("seed %s: %w", s.name, err)
		}
	}
	return nil
}

// Timing is one measured admin query.
type Timing struct {
	Name   string
	Median time.Duration
}

// Measure runs each admin read 5 times and returns the medians.
func Measure(ctx context.Context, pool *pgxpool.Pool) ([]Timing, error) {
	r := store.NewReads(pool)
	var midUser, midWatch, someUser int64
	_ = pool.QueryRow(ctx, `SELECT (max(id) / 2)::bigint FROM users`).Scan(&midUser)
	_ = pool.QueryRow(ctx, `SELECT (max(id) / 2)::bigint FROM watches`).Scan(&midWatch)
	_ = pool.QueryRow(ctx, `SELECT id FROM users ORDER BY id LIMIT 1 OFFSET 4000`).Scan(&someUser)
	active, date := "active", time.Now().AddDate(0, 0, 3).Format("2006-01-02")
	fail := false
	queries := []struct {
		name string
		run  func() error
	}{
		{"users: first page", func() error { _, err := r.AdminUsers(ctx, "", nil, 51); return err }},
		{"users: page in the middle", func() error { _, err := r.AdminUsers(ctx, "", &midUser, 51); return err }},
		{"users: search", func() error { _, err := r.AdminUsers(ctx, "seed_77", nil, 51); return err }},
		{"watches: first page", func() error { _, err := r.AdminWatches(ctx, nil, nil, nil, nil, nil, 51); return err }},
		{"watches: active on a date", func() error { _, err := r.AdminWatches(ctx, &active, nil, &date, nil, nil, 51); return err }},
		{"watches: one user", func() error { _, err := r.AdminWatches(ctx, nil, nil, nil, &someUser, nil, 51); return err }},
		{"watches: page in the middle", func() error { _, err := r.AdminWatches(ctx, nil, nil, nil, nil, &midWatch, 51); return err }},
		{"poll runs: first page", func() error { _, err := r.AdminPollRuns(ctx, nil, nil, nil, nil, 51); return err }},
		{"poll runs: failures", func() error { _, err := r.AdminPollRuns(ctx, nil, nil, &fail, nil, 51); return err }},
		{"poll errors: 24 h groups", func() error { _, err := r.PollErrors(ctx, time.Now().Add(-24*time.Hour)); return err }},
		{"dashboard stats", func() error { _, err := r.AdminStats(ctx, time.Now()); return err }},
		{"user notifications", func() error { _, err := r.UserNotifications(ctx, someUser, nil, 51); return err }},
		{"audit: first page", func() error { _, err := r.AdminAudit(ctx, nil, "", nil, 51); return err }},
		{"audit: by actor + action", func() error { a := int64(2); _, err := r.AdminAudit(ctx, &a, "user.", nil, 51); return err }},
		{"broadcast recipients", func() error { _, err := r.BroadcastRecipients(ctx, ""); return err }},
	}
	out := make([]Timing, 0, len(queries))
	for _, q := range queries {
		ds := make([]time.Duration, 0, 5)
		for range 5 {
			start := time.Now()
			if err := q.run(); err != nil {
				return nil, fmt.Errorf("%s: %w", q.name, err)
			}
			ds = append(ds, time.Since(start))
		}
		slices.Sort(ds)
		out = append(out, Timing{Name: q.name, Median: ds[len(ds)/2]})
	}
	return out, nil
}

// Run opens (or creates) the dev database, migrates, seeds, measures and
// prints a report. It fails if any query is over Budget.
func Run(ctx context.Context, baseURL string, o Options) error {
	if o.Users <= 0 {
		o.Users = 10_000
	}
	if o.Database == "" {
		o.Database = "jarvis_dev"
	}
	pool, err := Open(ctx, baseURL, o.Database)
	if err != nil {
		return err
	}
	defer pool.Close()
	if _, err := store.MigrateUp(ctx, db.SQL(pool)); err != nil {
		return fmt.Errorf("migrate %s: %w", o.Database, err)
	}
	start := time.Now()
	if err := Seed(ctx, pool, o.Users); err != nil {
		return err
	}
	counts := map[string]int{}
	for _, t := range []string{"users", "watches", "poll_runs", "notifications", "audit_log", "user_activity_days"} {
		var c int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+t).Scan(&c); err != nil {
			return err
		}
		counts[t] = c
	}
	fmt.Fprintf(o.Out, "seeded %s in %s: %d users, %d watches, %d poll runs, %d notifications, %d audit entries, %d activity days\n\n",
		o.Database, time.Since(start).Round(time.Millisecond), counts["users"], counts["watches"], counts["poll_runs"],
		counts["notifications"], counts["audit_log"], counts["user_activity_days"])

	ts, err := Measure(ctx, pool)
	if err != nil {
		return err
	}
	over := 0
	for _, t := range ts {
		mark := "ok"
		if t.Median > Budget {
			mark, over = "OVER BUDGET", over+1
		}
		fmt.Fprintf(o.Out, "  %-28s %8s  %s\n", t.Name, t.Median.Round(10*time.Microsecond), mark)
	}
	if over > 0 {
		return fmt.Errorf("%d admin queries over %s", over, Budget)
	}
	fmt.Fprintf(o.Out, "\nall admin queries under %s. Point DATABASE_URL at the %s database to browse it.\n", Budget, o.Database)
	return nil
}
