// Package jobs is a durable background job queue stored in PostgreSQL.
//
// Why PostgreSQL and not Redis? Jobs are usually created by business
// transactions ("booking accepted" → "send email"). Inserting the job in the
// SAME transaction guarantees it exists if and only if the business change
// committed. Workers claim jobs with FOR UPDATE SKIP LOCKED, so many workers
// can poll concurrently without ever picking the same row.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/platform/database"
)

type Job struct {
	ID          int64
	Kind        string
	Payload     json.RawMessage
	Attempts    int
	MaxAttempts int
}

// Decode unmarshals the job payload.
func (j Job) Decode(v any) error { return json.Unmarshal(j.Payload, v) }

type Handler func(ctx context.Context, job Job) error

type Options struct {
	RunAt       time.Time
	MaxAttempts int
	DedupeKey   string // jobs with the same key are only enqueued once
}

// Enqueue inserts a job using db, which may be a transaction.
func Enqueue(ctx context.Context, db database.DBTX, kind string, payload any, opts Options) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal job payload: %w", err)
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 5
	}
	runAt := opts.RunAt
	if runAt.IsZero() {
		runAt = time.Now()
	}
	var dedupe *string
	if opts.DedupeKey != "" {
		dedupe = &opts.DedupeKey
	}
	_, err = db.Exec(ctx, `
		INSERT INTO jobs (kind, payload, max_attempts, run_at, dedupe_key)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (dedupe_key) DO NOTHING`,
		kind, raw, opts.MaxAttempts, runAt, dedupe)
	return err
}

// permanentError marks a failure that retrying cannot fix (bad payload, deleted entity).
type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// Permanent wraps err so the job goes straight to the dead-letter state.
func Permanent(err error) error { return permanentError{err} }

// IsPermanent reports whether err (or an error it wraps) was marked Permanent.
func IsPermanent(err error) bool {
	var p permanentError
	return errors.As(err, &p)
}

type registration struct {
	handler Handler
	timeout time.Duration
}

type Queue struct {
	pool         *pgxpool.Pool
	log          *slog.Logger
	workerID     string
	handlers     map[string]registration
	mu           sync.RWMutex
	pollInterval time.Duration
	stuckAfter   time.Duration
}

func NewQueue(pool *pgxpool.Pool, log *slog.Logger) *Queue {
	host, _ := os.Hostname()
	return &Queue{
		pool:         pool,
		log:          log,
		workerID:     fmt.Sprintf("%s-%d", host, os.Getpid()),
		handlers:     map[string]registration{},
		pollInterval: 500 * time.Millisecond,
		stuckAfter:   10 * time.Minute,
	}
}

// Register binds a handler to a job kind. timeout bounds one attempt.
func (q *Queue) Register(kind string, timeout time.Duration, h Handler) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.handlers[kind] = registration{handler: h, timeout: timeout}
}

func (q *Queue) kinds() []string {
	q.mu.RLock()
	defer q.mu.RUnlock()
	out := make([]string, 0, len(q.handlers))
	for k := range q.handlers {
		out = append(out, k)
	}
	return out
}

// Run starts n workers and a reaper, blocking until ctx is cancelled and all
// in-flight jobs have finished (graceful shutdown).
func (q *Queue) Run(ctx context.Context, n int) {
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			q.worker(ctx, fmt.Sprintf("%s#%d", q.workerID, i))
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		q.reaper(ctx)
	}()
	wg.Wait()
}

func (q *Queue) worker(ctx context.Context, id string) {
	idle := q.pollInterval
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := q.RunOne(ctx, id)
		if err != nil && ctx.Err() == nil {
			q.log.Error("job worker error", "err", err)
		}
		if worked {
			idle = q.pollInterval
			continue
		}
		// Back off up to 5s while the queue is empty to reduce idle DB load.
		select {
		case <-ctx.Done():
			return
		case <-time.After(idle):
		}
		idle = min(idle*2, 5*time.Second)
	}
}

// RunOne claims and executes at most one job. Exposed for tests and the CLI.
func (q *Queue) RunOne(ctx context.Context, workerID string) (bool, error) {
	kinds := q.kinds()
	if len(kinds) == 0 {
		return false, nil
	}
	var job Job
	err := q.pool.QueryRow(ctx, `
		UPDATE jobs SET status = 'running', locked_at = now(), locked_by = $1, attempts = attempts + 1
		WHERE id = (
			SELECT id FROM jobs
			WHERE status = 'queued' AND run_at <= now() AND kind = ANY($2)
			ORDER BY run_at, id
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		RETURNING id, kind, payload, attempts, max_attempts`, workerID, kinds,
	).Scan(&job.ID, &job.Kind, &job.Payload, &job.Attempts, &job.MaxAttempts)
	if database.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	q.mu.RLock()
	reg := q.handlers[job.Kind]
	q.mu.RUnlock()

	// The job keeps running even if shutdown starts; it gets its own timeout.
	jobCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reg.timeout)
	start := time.Now()
	runErr := safeRun(jobCtx, reg.handler, job)
	cancel()

	log := q.log.With("job_id", job.ID, "kind", job.Kind, "attempt", job.Attempts, "duration_ms", time.Since(start).Milliseconds())
	finCtx := context.WithoutCancel(ctx)
	if runErr == nil {
		_, err = q.pool.Exec(finCtx, `UPDATE jobs SET status = 'done', completed_at = now(), locked_at = NULL, last_error = NULL WHERE id = $1`, job.ID)
		log.Debug("job done")
		return true, err
	}

	var perm permanentError
	if errors.As(runErr, &perm) || job.Attempts >= job.MaxAttempts {
		_, err = q.pool.Exec(finCtx, `UPDATE jobs SET status = 'dead', locked_at = NULL, last_error = $2 WHERE id = $1`, job.ID, truncate(runErr.Error(), 2000))
		log.Error("job moved to dead-letter", "err", runErr)
		return true, err
	}
	next := time.Now().Add(Backoff(job.Attempts))
	_, err = q.pool.Exec(finCtx, `UPDATE jobs SET status = 'queued', locked_at = NULL, run_at = $2, last_error = $3 WHERE id = $1`, job.ID, next, truncate(runErr.Error(), 2000))
	log.Warn("job failed, will retry", "err", runErr, "retry_at", next)
	return true, err
}

func safeRun(ctx context.Context, h Handler, job Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return h(ctx, job)
}

// Backoff is exponential with jitter: ~2s, 4s, 8s … capped at 10 minutes.
func Backoff(attempt int) time.Duration {
	base := math.Min(float64(time.Second)*math.Pow(2, float64(attempt)), float64(10*time.Minute))
	jitter := 0.8 + rand.Float64()*0.4
	return time.Duration(base * jitter)
}

// reaper re-queues jobs whose worker died mid-execution.
func (q *Queue) reaper(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tag, err := q.pool.Exec(ctx, `UPDATE jobs SET status = 'queued', locked_at = NULL, last_error = 'requeued: worker lost'
				WHERE status = 'running' AND locked_at < now() - $1::interval`, fmt.Sprintf("%d seconds", int(q.stuckAfter.Seconds())))
			if err == nil && tag.RowsAffected() > 0 {
				q.log.Warn("requeued stuck jobs", "count", tag.RowsAffected())
			}
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
