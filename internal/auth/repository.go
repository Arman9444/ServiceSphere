package auth

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
)

// User is the identity record. Profile details live in the user/provider modules.
type User struct {
	ID               uuid.UUID  `json:"id"`
	Email            string     `json:"email"`
	PasswordHash     string     `json:"-"`
	Role             Role       `json:"role"`
	Status           string     `json:"status"`
	FullName         string     `json:"full_name"`
	Phone            *string    `json:"phone"`
	AvatarURL        *string    `json:"avatar_url"`
	EmailVerifiedAt  *time.Time `json:"email_verified_at"`
	LastLoginAt      *time.Time `json:"last_login_at"`
	FailedLoginCount int        `json:"-"`
	LockedUntil      *time.Time `json:"-"`
	CreatedAt        time.Time  `json:"created_at"`
}

type Session struct {
	ID         uuid.UUID  `json:"id"`
	UserID     uuid.UUID  `json:"-"`
	UserAgent  string     `json:"user_agent"`
	IP         string     `json:"ip"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt time.Time  `json:"last_seen_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	Current    bool       `json:"current"`
}

const userColumns = `id, email, password_hash, role, status, full_name, phone, avatar_url,
	email_verified_at, last_login_at, failed_login_count, locked_until, created_at`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Status, &u.FullName, &u.Phone, &u.AvatarURL,
		&u.EmailVerifiedAt, &u.LastLoginAt, &u.FailedLoginCount, &u.LockedUntil, &u.CreatedAt)
	if database.IsNoRows(err) {
		return nil, apperr.NotFound("user")
	}
	return &u, err
}

type Repository struct{}

func (Repository) UserByEmail(ctx context.Context, db database.DBTX, email string) (*User, error) {
	return scanUser(db.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE email = $1`, email))
}

func (Repository) UserByID(ctx context.Context, db database.DBTX, id uuid.UUID) (*User, error) {
	return scanUser(db.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1`, id))
}

func (Repository) InsertUser(ctx context.Context, db database.DBTX, u *User) error {
	err := db.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, role, full_name, phone)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, status, created_at`,
		u.Email, u.PasswordHash, u.Role, u.FullName, u.Phone,
	).Scan(&u.ID, &u.Status, &u.CreatedAt)
	if database.IsUniqueViolation(err) {
		return apperr.Conflict("email_taken", "An account with this email already exists.")
	}
	return err
}

func (Repository) RecordLoginFailure(ctx context.Context, db database.DBTX, id uuid.UUID, lockAfter int, lockFor time.Duration) error {
	_, err := db.Exec(ctx, `
		UPDATE users SET failed_login_count = failed_login_count + 1,
			locked_until = CASE WHEN failed_login_count + 1 >= $2 THEN now() + $3::interval ELSE locked_until END
		WHERE id = $1`, id, lockAfter, lockFor.String())
	return err
}

func (Repository) RecordLoginSuccess(ctx context.Context, db database.DBTX, id uuid.UUID, newHash string) error {
	_, err := db.Exec(ctx, `
		UPDATE users SET failed_login_count = 0, locked_until = NULL, last_login_at = now(),
			password_hash = CASE WHEN $2 = '' THEN password_hash ELSE $2 END
		WHERE id = $1`, id, newHash)
	return err
}

func (Repository) UpdatePassword(ctx context.Context, db database.DBTX, id uuid.UUID, hash string) error {
	_, err := db.Exec(ctx, `UPDATE users SET password_hash = $2, failed_login_count = 0, locked_until = NULL WHERE id = $1`, id, hash)
	return err
}

func (Repository) MarkEmailVerified(ctx context.Context, db database.DBTX, id uuid.UUID) error {
	_, err := db.Exec(ctx, `UPDATE users SET email_verified_at = coalesce(email_verified_at, now()) WHERE id = $1`, id)
	return err
}

// ---- sessions & refresh tokens ----

func (Repository) InsertSession(ctx context.Context, db database.DBTX, userID uuid.UUID, ua, ip string, expires time.Time) (uuid.UUID, error) {
	var id uuid.UUID
	err := db.QueryRow(ctx, `INSERT INTO auth_sessions (user_id, user_agent, ip, expires_at) VALUES ($1, $2, $3, $4) RETURNING id`,
		userID, ua, ip, expires).Scan(&id)
	return id, err
}

func (Repository) InsertRefreshToken(ctx context.Context, db database.DBTX, sessionID uuid.UUID, hash []byte, expires time.Time) error {
	_, err := db.Exec(ctx, `INSERT INTO refresh_tokens (session_id, token_hash, expires_at) VALUES ($1, $2, $3)`, sessionID, hash, expires)
	return err
}

type refreshRecord struct {
	TokenID   uuid.UUID
	SessionID uuid.UUID
	UserID    uuid.UUID
	Role      Role
	Status    string
	ExpiresAt time.Time
	UsedAt    *time.Time
	Revoked   bool
}

// RefreshTokenForUpdate locks the token row so two concurrent refreshes with
// the same token are serialized (the second one will see used_at set).
func (Repository) RefreshTokenForUpdate(ctx context.Context, db database.DBTX, hash []byte) (*refreshRecord, error) {
	var r refreshRecord
	err := db.QueryRow(ctx, `
		SELECT t.id, t.session_id, s.user_id, u.role, u.status, t.expires_at, t.used_at,
		       (s.revoked_at IS NOT NULL OR s.expires_at < now())
		FROM refresh_tokens t
		JOIN auth_sessions s ON s.id = t.session_id
		JOIN users u ON u.id = s.user_id
		WHERE t.token_hash = $1
		FOR UPDATE OF t`, hash,
	).Scan(&r.TokenID, &r.SessionID, &r.UserID, &r.Role, &r.Status, &r.ExpiresAt, &r.UsedAt, &r.Revoked)
	if database.IsNoRows(err) {
		return nil, apperr.Unauthorized("Session expired. Please sign in again.")
	}
	return &r, err
}

func (Repository) MarkRefreshTokenUsed(ctx context.Context, db database.DBTX, id uuid.UUID) error {
	_, err := db.Exec(ctx, `UPDATE refresh_tokens SET used_at = now() WHERE id = $1`, id)
	return err
}

func (Repository) TouchSession(ctx context.Context, db database.DBTX, id uuid.UUID) error {
	_, err := db.Exec(ctx, `UPDATE auth_sessions SET last_seen_at = now() WHERE id = $1`, id)
	return err
}

func (Repository) RevokeSession(ctx context.Context, db database.DBTX, id uuid.UUID, reason string) error {
	_, err := db.Exec(ctx, `UPDATE auth_sessions SET revoked_at = now(), revoked_reason = $2 WHERE id = $1 AND revoked_at IS NULL`, id, reason)
	return err
}

// RevokeUserSessions revokes all sessions of a user except `keep` (uuid.Nil keeps none)
// and returns their ids so callers can purge the session cache.
func (Repository) RevokeUserSessions(ctx context.Context, db database.DBTX, userID uuid.UUID, reason string, keep uuid.UUID) ([]uuid.UUID, error) {
	rows, err := db.Query(ctx, `UPDATE auth_sessions SET revoked_at = now(), revoked_reason = $2
		WHERE user_id = $1 AND revoked_at IS NULL AND id <> $3 RETURNING id`, userID, reason, keep)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

func (Repository) SessionValid(ctx context.Context, db database.DBTX, id uuid.UUID) (bool, error) {
	var ok bool
	err := db.QueryRow(ctx, `
		SELECT s.revoked_at IS NULL AND s.expires_at > now() AND u.status = 'active'
		FROM auth_sessions s JOIN users u ON u.id = s.user_id WHERE s.id = $1`, id).Scan(&ok)
	if database.IsNoRows(err) {
		return false, nil
	}
	return ok, err
}

func (Repository) ListSessions(ctx context.Context, db database.DBTX, userID uuid.UUID) ([]Session, error) {
	rows, err := db.Query(ctx, `
		SELECT id, user_id, user_agent, ip, created_at, last_seen_at, expires_at, revoked_at
		FROM auth_sessions WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now()
		ORDER BY last_seen_at DESC LIMIT 50`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Session, error) {
		var s Session
		err := r.Scan(&s.ID, &s.UserID, &s.UserAgent, &s.IP, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt, &s.RevokedAt)
		return s, err
	})
}

func (Repository) SessionOwner(ctx context.Context, db database.DBTX, id uuid.UUID) (uuid.UUID, error) {
	var uid uuid.UUID
	err := db.QueryRow(ctx, `SELECT user_id FROM auth_sessions WHERE id = $1`, id).Scan(&uid)
	if database.IsNoRows(err) {
		return uuid.Nil, apperr.NotFound("session")
	}
	return uid, err
}

// ---- single-use user tokens ----

func (Repository) InsertUserToken(ctx context.Context, db database.DBTX, userID uuid.UUID, purpose string, hash []byte, expires time.Time) error {
	// Invalidate older unused tokens for the same purpose: only the newest link works.
	if _, err := db.Exec(ctx, `UPDATE user_tokens SET used_at = now() WHERE user_id = $1 AND purpose = $2 AND used_at IS NULL`, userID, purpose); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `INSERT INTO user_tokens (user_id, purpose, token_hash, expires_at) VALUES ($1, $2, $3, $4)`, userID, purpose, hash, expires)
	return err
}

// ConsumeUserToken atomically marks a valid token as used and returns its user.
func (Repository) ConsumeUserToken(ctx context.Context, db database.DBTX, purpose string, hash []byte) (uuid.UUID, error) {
	var uid uuid.UUID
	err := db.QueryRow(ctx, `
		UPDATE user_tokens SET used_at = now()
		WHERE token_hash = $1 AND purpose = $2 AND used_at IS NULL AND expires_at > now()
		RETURNING user_id`, hash, purpose).Scan(&uid)
	if database.IsNoRows(err) {
		return uuid.Nil, apperr.Invalid("invalid_token", "This link is invalid or has expired.")
	}
	return uid, err
}
