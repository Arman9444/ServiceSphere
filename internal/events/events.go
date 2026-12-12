// Package events implements the transactional outbox pattern.
//
// Problem: after committing "booking accepted" we must notify the customer,
// re-index search, run fraud rules… If we did that directly after COMMIT and
// the process crashed, the side effects would be lost; if we did it before
// COMMIT and the transaction rolled back, we would notify about something that
// never happened.
//
// Solution: Publish writes an outbox row INSIDE the business transaction. A
// dispatcher later reads committed rows and creates one job per subscriber.
// Each job is unique per (event, handler), so dispatching twice is harmless.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
)

// Event types (the public contract between modules).
const (
	UserRegistered         = "user.registered"
	BookingCreated         = "booking.created"
	BookingStatusChanged   = "booking.status_changed"
	BookingRescheduled     = "booking.rescheduled"
	PaymentSucceeded       = "payment.succeeded"
	PaymentFailed          = "payment.failed"
	RefundUpdated          = "refund.updated"
	ReviewCreated          = "review.created"
	ServiceChanged         = "service.changed"
	TicketCreated          = "ticket.created"
	ProviderVerification   = "provider.verification_decided"
	KnowledgeDocumentSaved = "knowledge.document_saved"
)

type Event struct {
	Type          string
	AggregateType string
	AggregateID   string
	Payload       any
}

// Envelope is the payload of every job created from an event.
type Envelope struct {
	EventID       int64           `json:"event_id"`
	Type          string          `json:"type"`
	AggregateType string          `json:"aggregate_type"`
	AggregateID   string          `json:"aggregate_id"`
	Payload       json.RawMessage `json:"payload"`
	CreatedAt     time.Time       `json:"created_at"`
}

// Publish records an event; db should be the business transaction.
func Publish(ctx context.Context, db database.DBTX, e Event) error {
	raw, err := json.Marshal(e.Payload)
	if err != nil {
		return fmt.Errorf("marshal event payload: %w", err)
	}
	_, err = db.Exec(ctx,
		`INSERT INTO outbox_events (event_type, aggregate_type, aggregate_id, payload) VALUES ($1, $2, $3, $4)`,
		e.Type, e.AggregateType, e.AggregateID, raw)
	return err
}

type Dispatcher struct {
	pool *pgxpool.Pool
	log  *slog.Logger
	mu   sync.RWMutex
	subs map[string][]string // event type -> job kinds
}

func NewDispatcher(pool *pgxpool.Pool, log *slog.Logger) *Dispatcher {
	return &Dispatcher{pool: pool, log: log, subs: map[string][]string{}}
}

// Subscribe routes events of eventType to jobs of kind jobKind.
func (d *Dispatcher) Subscribe(eventType, jobKind string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.subs[eventType] = append(d.subs[eventType], jobKind)
}

func (d *Dispatcher) Run(ctx context.Context) {
	wait := 300 * time.Millisecond
	for {
		n, err := d.DispatchBatch(ctx, 100)
		if err != nil && ctx.Err() == nil {
			d.log.Error("outbox dispatch failed", "err", err)
		}
		if n > 0 {
			wait = 300 * time.Millisecond
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, 3*time.Second)
	}
}

// DispatchBatch moves up to limit committed events into the job queue.
func (d *Dispatcher) DispatchBatch(ctx context.Context, limit int) (int, error) {
	count := 0
	err := database.WithTx(ctx, d.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, event_type, aggregate_type, aggregate_id, payload, created_at
			FROM outbox_events WHERE dispatched_at IS NULL
			ORDER BY id FOR UPDATE SKIP LOCKED LIMIT $1`, limit)
		if err != nil {
			return err
		}
		var batch []Envelope
		for rows.Next() {
			var e Envelope
			if err := rows.Scan(&e.EventID, &e.Type, &e.AggregateType, &e.AggregateID, &e.Payload, &e.CreatedAt); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, e)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		d.mu.RLock()
		defer d.mu.RUnlock()
		ids := make([]int64, 0, len(batch))
		for _, e := range batch {
			for _, kind := range d.subs[e.Type] {
				if err := jobs.Enqueue(ctx, tx, kind, e, jobs.Options{DedupeKey: fmt.Sprintf("evt:%d:%s", e.EventID, kind)}); err != nil {
					return err
				}
			}
			ids = append(ids, e.EventID)
		}
		if len(ids) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE outbox_events SET dispatched_at = now() WHERE id = ANY($1)`, ids); err != nil {
				return err
			}
		}
		count = len(ids)
		return nil
	})
	return count, err
}
