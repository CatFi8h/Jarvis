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
