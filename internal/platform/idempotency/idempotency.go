// Package idempotency makes unsafe POST requests safe to retry.
//
// A client that times out while creating a booking cannot know whether the
// booking was created. If it sends the same Idempotency-Key header again, we
// replay the stored response instead of creating a second booking.
//
// Flow for a request with key K from user U:
//  1. INSERT (U, K, hash(request)) — if it is new, run the handler and store the response.
//  2. If (U, K) exists with a different request hash → 422 (key reuse is a client bug).
//  3. If it exists and is complete → replay the stored status + body.
//  4. If it exists but is still running → 409 (concurrent duplicate).
//
// 5xx responses are not stored, so the client may retry after server errors.
package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

const Header = "Idempotency-Key"

type recorder struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
}

func (r *recorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	r.buf.Write(b)
	return r.ResponseWriter.Write(b)
}

// Middleware must run after authentication. Requests without the header pass through.
func Middleware(pool *pgxpool.Pool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get(Header)
			p, ok := auth.FromContext(r.Context())
			if key == "" || !ok {
				next.ServeHTTP(w, r)
				return
			}
			if len(key) < 8 || len(key) > 128 {
				httpx.Error(w, r, apperr.Invalid("invalid_idempotency_key", "Idempotency-Key must be 8-128 characters."))
				return
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				httpx.Error(w, r, apperr.Invalid("body_unreadable", "Could not read request body."))
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			h := sha256.New()
			h.Write([]byte(r.Method + " " + r.URL.Path + "\n"))
			h.Write(body)
			hash := h.Sum(nil)

			ctx := r.Context()
			tag, err := pool.Exec(ctx, `INSERT INTO idempotency_keys (user_id, key, request_hash) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, p.UserID, key, hash)
			if err != nil {
				httpx.Error(w, r, err)
				return
			}
			if tag.RowsAffected() == 0 {
				var storedHash, respBody []byte
				var status *int
				var completed *time.Time
				err := pool.QueryRow(ctx, `SELECT request_hash, status_code, response_body, completed_at FROM idempotency_keys WHERE user_id = $1 AND key = $2`,
					p.UserID, key).Scan(&storedHash, &status, &respBody, &completed)
				if database.IsNoRows(err) {
					httpx.Error(w, r, apperr.Conflict("idempotency_retry", "Please retry the request."))
					return
				}
				if err != nil {
					httpx.Error(w, r, err)
					return
				}
				if !bytes.Equal(storedHash, hash) {
					httpx.Error(w, r, apperr.Invalid("idempotency_key_reused", "This Idempotency-Key was already used for a different request."))
					return
				}
				if completed == nil || status == nil {
					httpx.Error(w, r, apperr.Conflict("request_in_progress", "An identical request is still being processed."))
					return
				}
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Idempotent-Replayed", "true")
				w.WriteHeader(*status)
				_, _ = w.Write(respBody)
				return
			}

			rec := &recorder{ResponseWriter: w}
			next.ServeHTTP(rec, r)
			bg := context.WithoutCancel(r.Context()) // finish bookkeeping even if the client disconnected
			if rec.status >= 500 || rec.status == 0 {
				_, _ = pool.Exec(bg, `DELETE FROM idempotency_keys WHERE user_id = $1 AND key = $2`, p.UserID, key)
				return
			}
			_, _ = pool.Exec(bg, `UPDATE idempotency_keys SET status_code = $3, response_body = $4, completed_at = now() WHERE user_id = $1 AND key = $2`,
				p.UserID, key, rec.status, rec.buf.Bytes())
		})
	}
}
