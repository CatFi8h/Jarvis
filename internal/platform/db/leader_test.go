package db_test

import (
	"context"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jarvis-bot/internal/platform/db"
	"jarvis-bot/internal/store/storetest"
)

// Two "instances" compete for the lock: exactly one runs at a time, and when
// the leader stops the other takes over within about one retry interval.
func TestLeaderFailover(t *testing.T) {
	d := storetest.NewEmpty(t)
	key := rand.Int63()
	const retry = 100 * time.Millisecond

	var running atomic.Int32
	var maxConcurrent atomic.Int32
	leaders := make(chan string, 4)
	instance := func(name string, ctx context.Context, wg *sync.WaitGroup) {
		defer wg.Done()
		db.RunAsLeader(ctx, d.Pool, key, retry, func(lctx context.Context) {
			if n := running.Add(1); n > maxConcurrent.Load() {
				maxConcurrent.Store(n)
			}
			leaders <- name
			<-lctx.Done()
			running.Add(-1)
		})
	}

	ctxA, stopA := context.WithCancel(context.Background())
	ctxB, stopB := context.WithCancel(context.Background())
	defer stopB()
	var wg sync.WaitGroup
	wg.Add(2)
	go instance("A", ctxA, &wg)
	first := <-leaders
	go instance("B", ctxB, &wg) // B starts while A leads: stands by
	time.Sleep(3 * retry)
	if running.Load() != 1 || first != "A" {
		t.Fatalf("first leader %s, running %d", first, running.Load())
	}

	start := time.Now()
	stopA() // "kill" A
	select {
	case got := <-leaders:
		if got != "B" {
			t.Fatalf("new leader %s", got)
		}
		if took := time.Since(start); took > 5*retry {
			t.Fatalf("takeover took %s", took)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("B never took over")
	}
	stopB()
	wg.Wait()
	if maxConcurrent.Load() != 1 {
		t.Fatalf("%d leaders at once", maxConcurrent.Load())
	}
}
