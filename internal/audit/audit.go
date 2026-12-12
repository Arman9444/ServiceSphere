// Package audit records security- and money-relevant actions: who did what,
// to which entity, from where. Entries are only ever inserted by the app.
package audit

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/reqctx"
)

type Entry struct {
	ActorID    uuid.UUID // uuid.Nil for system actions
	ActorRole  string    // customer | provider | admin | system
	Action     string    // e.g. "auth.login", "refund.approved"
	EntityType string
	EntityID   string
	Metadata   map[string]any
}

// Write inserts an audit entry, taking IP and request id from the context.
func Write(ctx context.Context, db database.DBTX, e Entry) error {
	meta := reqctx.From(ctx)
	md, _ := json.Marshal(orEmpty(e.Metadata))
	var actor *uuid.UUID
	if e.ActorID != uuid.Nil {
		id := e.ActorID
		actor = &id
	}
	role := e.ActorRole
	if role == "" {
		role = "system"
	}
	_, err := db.Exec(ctx, `
		INSERT INTO audit_logs (actor_id, actor_role, action, entity_type, entity_id, metadata, ip, request_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		actor, role, e.Action, e.EntityType, e.EntityID, md, meta.IP, meta.RequestID)
	return err
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

type Log struct {
	ID         int64          `json:"id"`
	ActorID    *uuid.UUID     `json:"actor_id"`
	ActorName  *string        `json:"actor_name"`
	ActorRole  string         `json:"actor_role"`
	Action     string         `json:"action"`
	EntityType string         `json:"entity_type"`
	EntityID   string         `json:"entity_id"`
	Metadata   map[string]any `json:"metadata"`
	IP         string         `json:"ip"`
	RequestID  string         `json:"request_id"`
	CreatedAt  time.Time      `json:"created_at"`
}

type Filter struct {
	Action     string
	EntityType string
	EntityID   string
	ActorID    *uuid.UUID
	Limit      int
	Offset     int
}

// List returns audit entries (admin only — enforced by the route).
func List(ctx context.Context, pool *pgxpool.Pool, f Filter) ([]Log, int64, error) {
	where := `WHERE ($1 = '' OR a.action LIKE $1 || '%')
		AND ($2 = '' OR a.entity_type = $2)
		AND ($3 = '' OR a.entity_id = $3)
		AND ($4::uuid IS NULL OR a.actor_id = $4)`
	var total int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs a `+where, f.Action, f.EntityType, f.EntityID, f.ActorID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := pool.Query(ctx, `
		SELECT a.id, a.actor_id, u.full_name, a.actor_role, a.action, a.entity_type, a.entity_id, a.metadata, a.ip, a.request_id, a.created_at
		FROM audit_logs a LEFT JOIN users u ON u.id = a.actor_id `+where+`
		ORDER BY a.id DESC LIMIT $5 OFFSET $6`, f.Action, f.EntityType, f.EntityID, f.ActorID, f.Limit, f.Offset)
	if err != nil {
		return nil, 0, err
	}
	logs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Log, error) {
		var l Log
		err := r.Scan(&l.ID, &l.ActorID, &l.ActorName, &l.ActorRole, &l.Action, &l.EntityType, &l.EntityID, &l.Metadata, &l.IP, &l.RequestID, &l.CreatedAt)
		return l, err
	})
	return logs, total, err
}
