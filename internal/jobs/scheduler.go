package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Periodic describes a recurring task such as "expire stale bookings every 5 minutes".
type Periodic struct {
	Kind     string
	Every    time.Duration
	Payload  any
	Attempts int
}

// Scheduler enqueues periodic jobs. The dedupe key contains the time bucket,
// so when several instances run the scheduler only one job per bucket exists.
type Scheduler struct {
	pool  *pgxpool.Pool
	log   *slog.Logger
	tasks []Periodic
}

func NewScheduler(pool *pgxpool.Pool, log *slog.Logger, tasks ...Periodic) *Scheduler {
	return &Scheduler{pool: pool, log: log, tasks: tasks}
}

func (s *Scheduler) Run(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	s.enqueueDue(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.enqueueDue(ctx)
		}
	}
}

func (s *Scheduler) enqueueDue(ctx context.Context) {
	now := time.Now()
	for _, t := range s.tasks {
		bucket := now.Truncate(t.Every).Unix()
		key := fmt.Sprintf("periodic:%s:%d", t.Kind, bucket)
		payload := t.Payload
		if payload == nil {
			payload = map[string]any{}
		}
		if err := Enqueue(ctx, s.pool, t.Kind, payload, Options{DedupeKey: key, MaxAttempts: max(t.Attempts, 1)}); err != nil && ctx.Err() == nil {
			s.log.Error("schedule periodic job", "kind", t.Kind, "err", err)
		}
	}
}
