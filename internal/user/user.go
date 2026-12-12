// Package user manages profiles (customer side), account deletion and the
// administrator's user-management screens. It implements auth.ProfileCreator.
package user

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

type Profile struct {
	ID                uuid.UUID  `json:"id"`
	Email             string     `json:"email"`
	Role              string     `json:"role"`
	Status            string     `json:"status"`
	FullName          string     `json:"full_name"`
	Phone             *string    `json:"phone"`
	AvatarURL         *string    `json:"avatar_url"`
	EmailVerified     bool       `json:"email_verified"`
	City              string     `json:"city"`
	Address           string     `json:"address"`
	PreferredLanguage string     `json:"preferred_language"`
	ProviderID        *uuid.UUID `json:"provider_id,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
}

type Service struct {
	pool *pgxpool.Pool
	auth *auth.Service
}

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// SetAuth breaks the construction cycle (auth needs a ProfileCreator, user needs auth to revoke sessions).
func (s *Service) SetAuth(a *auth.Service) { s.auth = a }

// CreateProfile implements auth.ProfileCreator.
func (s *Service) CreateProfile(ctx context.Context, tx pgx.Tx, userID uuid.UUID, role auth.Role, businessName, city string) error {
	switch role {
	case auth.RoleCustomer:
		_, err := tx.Exec(ctx, `INSERT INTO customer_profiles (user_id, city) VALUES ($1, $2)`, userID, city)
		return err
	case auth.RoleProvider:
		_, err := tx.Exec(ctx, `INSERT INTO provider_profiles (user_id, business_name, slug, city) VALUES ($1, $2, $3, $4)`,
			userID, businessName, UniqueSlug(businessName), city)
		return err
	default:
		return nil // admins have no profile row
	}
}

// UniqueSlug appends a short random suffix so slugs never collide.
func UniqueSlug(name string) string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return validate.Slugify(name) + "-" + hex.EncodeToString(b)
}

func (s *Service) Get(ctx context.Context, id uuid.UUID) (*Profile, error) {
	var p Profile
	var verified *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT u.id, u.email, u.role, u.status, u.full_name, u.phone, u.avatar_url, u.email_verified_at,
		       coalesce(c.city, pp.city, ''), coalesce(c.address, ''), coalesce(c.preferred_language, 'en'), pp.id, u.created_at
		FROM users u
		LEFT JOIN customer_profiles c ON c.user_id = u.id
		LEFT JOIN provider_profiles pp ON pp.user_id = u.id
		WHERE u.id = $1`, id,
	).Scan(&p.ID, &p.Email, &p.Role, &p.Status, &p.FullName, &p.Phone, &p.AvatarURL, &verified,
		&p.City, &p.Address, &p.PreferredLanguage, &p.ProviderID, &p.CreatedAt)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("user")
	}
	p.EmailVerified = verified != nil
	return &p, err
}

type UpdateInput struct {
	FullName          *string `json:"full_name"`
	Phone             *string `json:"phone"`
	City              *string `json:"city"`
	Address           *string `json:"address"`
	PreferredLanguage *string `json:"preferred_language"`
}

// Update applies a partial update (PATCH semantics: nil = unchanged).
func (s *Service) Update(ctx context.Context, p auth.Principal, in UpdateInput) (*Profile, error) {
	v := validate.New()
	if in.FullName != nil {
		*in.FullName = strings.TrimSpace(*in.FullName)
		v.Len("full_name", *in.FullName, 1, 120)
	}
	if in.Phone != nil {
		*in.Phone = strings.TrimSpace(*in.Phone)
		v.Phone("phone", *in.Phone)
	}
	if in.City != nil {
		v.MaxLen("city", *in.City, 80)
	}
	if in.Address != nil {
		v.MaxLen("address", *in.Address, 300)
	}
	if in.PreferredLanguage != nil {
		v.OneOf("preferred_language", *in.PreferredLanguage, "en", "bn")
	}
	if err := v.Err(); err != nil {
		return nil, err
	}
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET full_name = coalesce($2, full_name),
			phone = CASE WHEN $3::text IS NULL THEN phone WHEN $3 = '' THEN NULL ELSE $3 END WHERE id = $1`,
			p.UserID, in.FullName, in.Phone); err != nil {
			return err
		}
		if p.Role == auth.RoleCustomer {
			_, err := tx.Exec(ctx, `UPDATE customer_profiles SET city = coalesce($2, city), address = coalesce($3, address),
				preferred_language = coalesce($4, preferred_language) WHERE user_id = $1`,
				p.UserID, in.City, in.Address, in.PreferredLanguage)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, p.UserID)
}

// Delete anonymises the account. Financial records (bookings, payments) are
// retained for accounting but no longer linked to identifying data.
func (s *Service) Delete(ctx context.Context, p auth.Principal, password string) error {
	if p.IsAdmin() {
		return apperr.Forbidden("Administrator accounts cannot be self-deleted.")
	}
	var hash string
	if err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, p.UserID).Scan(&hash); err != nil {
		return err
	}
	if s.auth == nil || s.auth.Hasher().Verify(password, hash) != nil {
		return apperr.Validation(map[string]string{"password": "is incorrect"})
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var active int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM bookings b LEFT JOIN provider_profiles pp ON pp.id = b.provider_id
			WHERE (b.customer_id = $1 OR pp.user_id = $1) AND b.status IN ('pending','accepted','confirmed','in_progress','disputed')`,
			p.UserID).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return apperr.Conflict("active_bookings", "Finish or cancel your active bookings before deleting your account.")
		}
		anon := fmt.Sprintf("deleted+%s@deleted.invalid", p.UserID)
		if _, err := tx.Exec(ctx, `UPDATE users SET status = 'deleted', email = $2, full_name = 'Deleted user', phone = NULL,
			avatar_url = NULL, deleted_at = now(), password_hash = '!' WHERE id = $1`, p.UserID, anon); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE customer_profiles SET address = '', city = '' WHERE user_id = $1`, p.UserID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE services SET status = 'paused' WHERE provider_id IN (SELECT id FROM provider_profiles WHERE user_id = $1)`, p.UserID); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM favorite_providers WHERE user_id = $1`, `DELETE FROM favorite_services WHERE user_id = $1`,
			`DELETE FROM search_history WHERE user_id = $1`, `DELETE FROM conversations WHERE user_id = $1`,
			`DELETE FROM notifications WHERE user_id = $1`, `DELETE FROM recommendation_events WHERE user_id = $1`,
			`DELETE FROM ai_pending_actions WHERE user_id = $1`,
			// Tool-call audit rows stay (counts, status, timing) but lose their
			// arguments and the link to the person.
			`UPDATE ai_tool_calls SET args = '{}', user_id = NULL WHERE user_id = $1`,
		} {
			if _, err := tx.Exec(ctx, q, p.UserID); err != nil {
				return err
			}
		}
		if err := s.auth.RevokeAllSessions(ctx, tx, p.UserID, "account_deleted"); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: p.UserID, ActorRole: string(p.Role), Action: "user.deleted", EntityType: "user", EntityID: p.UserID.String()})
	})
}

// ---------- admin ----------

type AdminUser struct {
	ID            uuid.UUID  `json:"id"`
	Email         string     `json:"email"`
	FullName      string     `json:"full_name"`
	Role          string     `json:"role"`
	Status        string     `json:"status"`
	EmailVerified bool       `json:"email_verified"`
	LastLoginAt   *time.Time `json:"last_login_at"`
	CreatedAt     time.Time  `json:"created_at"`
	BookingCount  int        `json:"booking_count"`
	OpenFlags     int        `json:"open_flags"`
}

type AdminFilter struct {
	Query, Role, Status string
	Page                httpx.Pagination
}

func (s *Service) AdminList(ctx context.Context, f AdminFilter) ([]AdminUser, int64, error) {
	where := `WHERE ($1 = '' OR u.email ILIKE '%' || $1 || '%' OR u.full_name ILIKE '%' || $1 || '%')
		AND ($2 = '' OR u.role = $2) AND ($3 = '' OR u.status = $3)`
	var total int64
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM users u `+where, f.Query, f.Role, f.Status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.email, u.full_name, u.role, u.status, u.email_verified_at IS NOT NULL, u.last_login_at, u.created_at,
		       (SELECT count(*) FROM bookings b WHERE b.customer_id = u.id),
		       (SELECT count(*) FROM fraud_flags f WHERE f.subject_type = 'user' AND f.subject_id = u.id AND f.status = 'open')
		FROM users u `+where+` ORDER BY u.created_at DESC, u.id LIMIT $4 OFFSET $5`,
		f.Query, f.Role, f.Status, f.Page.Limit(), f.Page.Offset())
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AdminUser, error) {
		var u AdminUser
		err := r.Scan(&u.ID, &u.Email, &u.FullName, &u.Role, &u.Status, &u.EmailVerified, &u.LastLoginAt, &u.CreatedAt, &u.BookingCount, &u.OpenFlags)
		return u, err
	})
	return list, total, err
}

// AdminSetStatus suspends or re-activates an account. Suspension signs the user out everywhere.
func (s *Service) AdminSetStatus(ctx context.Context, admin auth.Principal, id uuid.UUID, status, reason string) error {
	v := validate.New()
	v.OneOf("status", status, "active", "suspended")
	v.Len("reason", reason, 3, 500)
	if err := v.Err(); err != nil {
		return err
	}
	if id == admin.UserID {
		return apperr.Forbidden("You cannot change your own account status.")
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE users SET status = $2 WHERE id = $1 AND status <> 'deleted' AND role <> 'admin'`, id, status)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("user")
		}
		if status == "suspended" {
			if err := s.auth.RevokeAllSessions(ctx, tx, id, "suspended"); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: admin.UserID, ActorRole: "admin", Action: "user.status_changed",
			EntityType: "user", EntityID: id.String(), Metadata: map[string]any{"status": status, "reason": reason}})
	})
}

// ---------- HTTP ----------

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

func (h *Handler) MeRoutes(r chi.Router) {
	r.Get("/profile", h.getProfile)
	r.Patch("/profile", h.updateProfile)
	r.Post("/delete-account", h.deleteAccount)
}

func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/users", h.adminList)
	r.Get("/users/{id}", h.adminGet)
	r.Patch("/users/{id}/status", h.adminSetStatus)
}

func (h *Handler) getProfile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	prof, err := h.svc.Get(r.Context(), p.UserID)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, prof)
}

func (h *Handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in UpdateInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	prof, err := h.svc.Update(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, prof)
}

func (h *Handler) deleteAccount(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in struct {
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.Delete(r.Context(), p, in.Password); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *Handler) adminList(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.AdminList(r.Context(), AdminFilter{
		Query: httpx.QueryString(r, "q"), Role: httpx.QueryString(r, "role"), Status: httpx.QueryString(r, "status"), Page: pg})
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) adminGet(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	prof, err := h.svc.Get(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, prof)
}

func (h *Handler) adminSetStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.AdminSetStatus(r.Context(), p, id, in.Status, in.Reason); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
