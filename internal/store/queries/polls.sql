-- name: InsertPollRun :exec
INSERT INTO poll_runs (provider, target_key, started_at, duration_ms, http_status, ok, error)
VALUES (@provider, @target_key, @started_at, @duration_ms, sqlc.narg(http_status), @ok, sqlc.narg(error));

-- name: LatestSeatSnapshots :many
-- The most recent free-seat count per (train, class) of a target.
SELECT DISTINCT ON (train_no, seat_class) train_no, seat_class, free_seats
FROM seat_snapshots
WHERE provider = @provider AND target_key = @target_key
ORDER BY train_no, seat_class, observed_at DESC, id DESC;

-- name: InsertSeatSnapshot :exec
INSERT INTO seat_snapshots (provider, target_key, train_no, dep_time, seat_class, free_seats, price, observed_at)
VALUES (@provider, @target_key, @train_no, @dep_time, @seat_class, @free_seats, sqlc.narg(price), @observed_at);

-- name: CountPollRuns :one
SELECT count(*) FROM poll_runs WHERE provider = @provider AND target_key = @target_key;

-- name: SeatHistory :many
-- One target's snapshot series for one train (by number, else departure time).
SELECT seat_class, free_seats, price, observed_at, train_no, dep_time
FROM seat_snapshots
WHERE provider = @provider AND target_key = @target_key
  AND (sqlc.narg(train_no)::text IS NULL OR train_no = sqlc.narg(train_no))
  AND (sqlc.narg(dep_time)::text IS NULL OR dep_time = sqlc.narg(dep_time))
  AND observed_at >= @from_ts AND observed_at < @to_ts
ORDER BY seat_class, observed_at, id;

-- name: LatestSeatsForTargets :many
-- Latest free seats per (target, train, class) for many targets (heatmap).
SELECT DISTINCT ON (target_key, train_no, seat_class) target_key, train_no, dep_time, seat_class, free_seats, observed_at
FROM seat_snapshots
WHERE provider = @provider AND target_key = ANY(@target_keys::text[])
ORDER BY target_key, train_no, seat_class, observed_at DESC, id DESC;

-- name: AdminListPollRuns :many
SELECT * FROM poll_runs
WHERE (sqlc.narg(provider)::text IS NULL OR provider = sqlc.narg(provider))
  AND (sqlc.narg(ok)::boolean IS NULL OR ok = sqlc.narg(ok))
  AND (sqlc.narg(target_key)::text IS NULL OR target_key = sqlc.narg(target_key))
  AND (sqlc.narg(before_id)::bigint IS NULL OR id < sqlc.narg(before_id))
ORDER BY id DESC
LIMIT @lim;

-- name: PollStatsPerHour :many
-- Poll count, successes and latency percentiles per hour and provider.
SELECT date_trunc('hour', started_at)::timestamptz AS hour, provider,
       count(*)::int AS total,
       (count(*) FILTER (WHERE ok))::int AS ok,
       (percentile_cont(0.5) WITHIN GROUP (ORDER BY duration_ms))::float8 AS p50_ms,
       (percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_ms))::float8 AS p95_ms
FROM poll_runs
WHERE started_at >= @since
GROUP BY 1, 2 ORDER BY 1, 2;

-- name: LastPolls :many
-- Latest successful poll per target (watch list "last checked").
SELECT target_key, max(started_at)::timestamptz AS last_polled_at
FROM poll_runs
WHERE provider = @provider AND target_key = ANY(@target_keys::text[]) AND ok
GROUP BY target_key;

-- name: PollErrorGroups :many
-- Most frequent failure messages in the window (first 200 chars group them).
SELECT provider, left(coalesce(error, ''), 200)::text AS error, count(*)::int AS n,
       max(started_at)::timestamptz AS last_at
FROM poll_runs
WHERE NOT ok AND started_at >= @since
GROUP BY 1, 2
ORDER BY n DESC, last_at DESC
LIMIT 10;

-- name: ProviderPollHealth :many
-- Per provider: last successful poll (within the lookback) and the recent error rate.
SELECT provider,
       max(started_at) FILTER (WHERE ok)::timestamptz AS last_ok,
       (count(*) FILTER (WHERE started_at >= @since))::int AS total,
       (count(*) FILTER (WHERE NOT ok AND started_at >= @since))::int AS failed
FROM poll_runs
WHERE started_at >= @lookback
GROUP BY provider
ORDER BY provider;
