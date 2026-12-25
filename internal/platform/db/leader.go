package db

// Single active instance. Telegram allows one getUpdates consumer per token,
// and the scheduler/sender must not double-poll or double-send, so only the
// process holding a Postgres session-level advisory lock runs them. The lock
// lives on one dedicated pool connection: if that connection dies (DB restart,
// network) the session ends, Postgres releases the lock, and another instance
// can take over; we notice via a periodic ping and stop our leader work.
// Followers retry every interval, so failover takes about one interval.

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	platformlog "jarvis-bot/internal/platform/log"
)

// LeaderLockKey is the advisory lock id for "jarvis background work".
const LeaderLockKey int64 = 0x6a61727669730001 // "jarvis" + 1

// LeaderRetry is how often followers retry and the leader checks its lock.
const LeaderRetry = 10 * time.Second

// RunAsLeader blocks until ctx ends. Whenever this process holds the lock key,
// run(lctx) is executing; lctx is cancelled when ctx ends or the lock's
// connection is lost, and RunAsLeader waits for run to return before
// releasing the lock.
func RunAsLeader(ctx context.Context, pool *pgxpool.Pool, key int64, retry time.Duration, run func(context.Context)) {
	log := platformlog.For("leader")
	waiting := false
	for ctx.Err() == nil {
		conn, err := pool.Acquire(ctx)
		if err != nil {
			if ctx.Err() == nil {
				log.Warn("leader election: no connection", "err", err)
			}
			sleep(ctx, retry)
			continue
		}
		var got bool
		if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&got); err != nil || !got {
			conn.Release()
			if err != nil && ctx.Err() == nil {
				log.Warn("leader election failed", "err", err)
			} else if !got && !waiting {
				log.Info("another instance is leader; standing by", "retry", retry.String())
				waiting = true
			}
			sleep(ctx, retry)
			continue
		}
		waiting = false
		log.Info("became leader")

		lctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); run(lctx) }()

		healthy := true
		tick := time.NewTicker(retry)
	hold:
		for {
			select {
			case <-done:
				break hold
			case <-tick.C:
				pctx, pcancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, err := conn.Exec(pctx, "SELECT 1")
				pcancel()
				if err != nil {
					log.Error("lost leader lock connection; stopping leader work", "err", err)
					healthy = false
					cancel()
				}
			}
		}
		tick.Stop()
		cancel()

		if healthy {
			uctx, ucancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _ = conn.Exec(uctx, "SELECT pg_advisory_unlock($1)", key)
			ucancel()
			conn.Release()
		} else {
			// Make sure the session (and its lock) is gone, not returned to the pool.
			hctx, hcancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = conn.Hijack().Close(hctx)
			hcancel()
		}
		if ctx.Err() != nil {
			log.Info("released leadership (shutdown)")
			return
		}
		log.Warn("lost leadership; will retry")
		sleep(ctx, retry)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
