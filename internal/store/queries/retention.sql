-- Retention: delete old rows in batches (one statement never holds locks long).

-- name: DeleteOldPollRuns :execrows
DELETE FROM poll_runs WHERE id IN (
  SELECT p.id FROM poll_runs p WHERE p.started_at < @before LIMIT @batch);

-- name: DeleteOldSnapshots :execrows
DELETE FROM seat_snapshots WHERE id IN (
  SELECT s.id FROM seat_snapshots s WHERE s.observed_at < @before LIMIT @batch);

-- name: DeleteOldNotifications :execrows
-- Pending rows are never deleted: the sender still owns them.
DELETE FROM notifications WHERE id IN (
  SELECT n.id FROM notifications n WHERE n.created_at < @before AND n.status <> 'pending' LIMIT @batch);
