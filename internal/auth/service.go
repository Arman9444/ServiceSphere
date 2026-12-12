package auth

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Arman9444/ServiceSphere/internal/audit"
	"github.com/Arman9444/ServiceSphere/internal/events"
	"github.com/Arman9444/ServiceSphere/internal/jobs"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/cache"
	"github.com/Arman9444/ServiceSphere/internal/platform/database"
	"github.com/Arman9444/ServiceSphere/internal/platform/mailer"
	"github.com/Arman9444/ServiceSphere/internal/platform/reqctx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

// ProfileCreator is implemented by the user module. Registration calls it
// inside the registration transaction so a user never exists without a profile.
type ProfileCreator interface {
	CreateProfile(ctx context.Context, tx pgx.Tx, userID uuid.UUID, role Role, businessName, city string) error
}

type Service struct {
	pool       *pgxpool.Pool
	repo       Repository
	hasher     *PasswordHasher
	tokens     *TokenIssuer
	cache      cache.Cache
	profiles   ProfileCreator
	log        *slog.Logger
	refreshTTL time.Duration
	publicURL  string
	now        func() time.Time

	MaxFailedLogins int
	LockDuration    time.Duration
}

func NewService(pool *pgxpool.Pool, hasher *PasswordHasher, tokens *TokenIssuer, c cache.Cache, profiles ProfileCreator,
	log *slog.Logger, refreshTTL time.Duration, publicURL string) *Service {
	return &Service{
		pool: pool, hasher: hasher, tokens: tokens, cache: c, profiles: profiles, log: log,
		refreshTTL: refreshTTL, publicURL: publicURL, now: time.Now,
		MaxFailedLogins: 10, LockDuration: 15 * time.Minute,
	}
}

// TokenPair is returned after login/registration/refresh.
type TokenPair struct {
	AccessToken      string    `json:"access_token"`
	AccessExpiresAt  time.Time `json:"access_expires_at"`
	RefreshToken     string    `json:"-"` // sent only as an HttpOnly cookie, or in the body for non-browser clients
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
	SessionID        uuid.UUID `json:"session_id"`
}

type RegisterInput struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	FullName     string `json:"full_name"`
	Phone        string `json:"phone"`
	Role         string `json:"role"`          // customer | provider
	BusinessName string `json:"business_name"` // providers only
	City         string `json:"city"`
}

func normalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func (in *RegisterInput) validate() error {
	in.Email = normalizeEmail(in.Email)
	in.FullName = strings.TrimSpace(in.FullName)
	in.BusinessName = strings.TrimSpace(in.BusinessName)
	in.Phone = strings.TrimSpace(in.Phone)
	v := validate.New()
	v.Email("email", in.Email)
	v.Password("password", in.Password)
	v.Len("full_name", in.FullName, 1, 120)
	v.Phone("phone", in.Phone)
	v.OneOf("role", in.Role, string(RoleCustomer), string(RoleProvider)) // admins are never self-registered
	if in.Role == string(RoleProvider) {
		v.Len("business_name", in.BusinessName, 2, 120)
	}
	v.MaxLen("city", in.City, 80)
	return v.Err()
}

// Register creates the account, its profile, a session and a verification email job — atomically.
func (s *Service) Register(ctx context.Context, in RegisterInput) (*User, *TokenPair, error) {
	if err := in.validate(); err != nil {
		return nil, nil, err
	}
	hash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return nil, nil, apperr.Internal(err)
	}
	u := &User{Email: in.Email, PasswordHash: hash, Role: Role(in.Role), FullName: in.FullName}
	if in.Phone != "" {
		u.Phone = &in.Phone
	}
	var pair *TokenPair
	err = database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.repo.InsertUser(ctx, tx, u); err != nil {
			return err
		}
		if err := s.profiles.CreateProfile(ctx, tx, u.ID, u.Role, in.BusinessName, strings.TrimSpace(in.City)); err != nil {
			return err
		}
		if err := s.queueVerificationEmail(ctx, tx, u); err != nil {
			return err
		}
		if err := events.Publish(ctx, tx, events.Event{Type: events.UserRegistered, AggregateType: "user", AggregateID: u.ID.String(),
			Payload: map[string]any{"user_id": u.ID, "role": u.Role}}); err != nil {
			return err
		}
		var err error
		pair, err = s.startSession(ctx, tx, u)
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: u.ID, ActorRole: string(u.Role), Action: "auth.register", EntityType: "user", EntityID: u.ID.String()})
	})
	if err != nil {
		return nil, nil, err
	}
	return u, pair, nil
}

func (s *Service) queueVerificationEmail(ctx context.Context, db database.DBTX, u *User) error {
	token, hash, err := NewOpaqueToken()
	if err != nil {
		return err
	}
	if err := s.repo.InsertUserToken(ctx, db, u.ID, "email_verification", hash, s.now().Add(48*time.Hour)); err != nil {
		return err
	}
	return jobs.Enqueue(ctx, db, mailer.JobKind, mailer.EmailJob{
		To: u.Email, Template: "verify_email",
		Data: map[string]string{"name": u.FullName, "link": s.publicURL + "/verify-email?token=" + token},
	}, jobs.Options{})
}

// startSession creates a session + first refresh token and issues an access token.
func (s *Service) startSession(ctx context.Context, db database.DBTX, u *User) (*TokenPair, error) {
	meta := reqctx.From(ctx)
	expires := s.now().Add(s.refreshTTL)
	sid, err := s.repo.InsertSession(ctx, db, u.ID, meta.UserAgent, meta.IP, expires)
	if err != nil {
		return nil, err
	}
	return s.issuePair(ctx, db, Principal{UserID: u.ID, Role: u.Role, SessionID: sid}, expires)
}

func (s *Service) issuePair(ctx context.Context, db database.DBTX, p Principal, sessionExpires time.Time) (*TokenPair, error) {
	refresh, hash, err := NewOpaqueToken()
	if err != nil {
		return nil, err
	}
	if err := s.repo.InsertRefreshToken(ctx, db, p.SessionID, hash, sessionExpires); err != nil {
		return nil, err
	}
	access, accessExp, err := s.tokens.Issue(p)
	if err != nil {
		return nil, err
	}
	return &TokenPair{AccessToken: access, AccessExpiresAt: accessExp, RefreshToken: refresh, RefreshExpiresAt: sessionExpires, SessionID: p.SessionID}, nil
}

var errBadCredentials = apperr.New(apperr.KindUnauthorized, "invalid_credentials", "Email or password is incorrect.")

// Login verifies credentials with brute-force protection.
func (s *Service) Login(ctx context.Context, email, password string) (*User, *TokenPair, error) {
	email = normalizeEmail(email)
	if email == "" || password == "" || len(password) > 128 {
		return nil, nil, errBadCredentials
	}
	u, err := s.repo.UserByEmail(ctx, s.pool, email)
	if apperr.IsKind(err, apperr.KindNotFound) {
		s.hasher.dummyVerify(password) // equalise timing for unknown emails
		return nil, nil, errBadCredentials
	}
	if err != nil {
		return nil, nil, err
	}
	if u.LockedUntil != nil && u.LockedUntil.After(s.now()) {
		return nil, nil, apperr.New(apperr.KindRateLimited, "account_locked",
			"Too many failed attempts. Try again in a few minutes or reset your password.")
	}
	if err := s.hasher.Verify(password, u.PasswordHash); err != nil {
		if !errors.Is(err, ErrMismatchedHash) {
			s.log.Error("password verify error", "err", err, "user_id", u.ID)
		}
		_ = s.repo.RecordLoginFailure(ctx, s.pool, u.ID, s.MaxFailedLogins, s.LockDuration)
		_ = audit.Write(ctx, s.pool, audit.Entry{ActorID: u.ID, ActorRole: string(u.Role), Action: "auth.login_failed", EntityType: "user", EntityID: u.ID.String()})
		return nil, nil, errBadCredentials
	}
	if u.Status != "active" {
		return nil, nil, apperr.Forbidden("This account is " + u.Status + ". Contact support if you think this is a mistake.")
	}

	newHash := ""
	if s.hasher.NeedsRehash(u.PasswordHash) {
		newHash, _ = s.hasher.Hash(password)
	}
	var pair *TokenPair
	err = database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.repo.RecordLoginSuccess(ctx, tx, u.ID, newHash); err != nil {
			return err
		}
		var err error
		if pair, err = s.startSession(ctx, tx, u); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: u.ID, ActorRole: string(u.Role), Action: "auth.login", EntityType: "session", EntityID: pair.SessionID.String()})
	})
	if err != nil {
		return nil, nil, err
	}
	now := s.now()
	u.LastLoginAt = &now
	return u, pair, nil
}

// Refresh rotates a refresh token. Reusing an already-rotated token revokes the
// whole session: either the legitimate user or an attacker holds a copy, and we
// cannot tell which, so both must sign in again.
func (s *Service) Refresh(ctx context.Context, refreshToken string) (*TokenPair, error) {
	if refreshToken == "" {
		return nil, apperr.Unauthorized("Session expired. Please sign in again.")
	}
	var pair *TokenPair
	var reuse bool
	var reusedSession uuid.UUID
	err := database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		rec, err := s.repo.RefreshTokenForUpdate(ctx, tx, HashToken(refreshToken))
		if err != nil {
			return err
		}
		if rec.UsedAt != nil {
			reuse, reusedSession = true, rec.SessionID
			if err := s.repo.RevokeSession(ctx, tx, rec.SessionID, "refresh_token_reuse"); err != nil {
				return err
			}
			return audit.Write(ctx, tx, audit.Entry{ActorID: rec.UserID, ActorRole: string(rec.Role), Action: "auth.refresh_reuse_detected",
				EntityType: "session", EntityID: rec.SessionID.String()})
		}
		if rec.Revoked || rec.ExpiresAt.Before(s.now()) || rec.Status != "active" {
			return apperr.Unauthorized("Session expired. Please sign in again.")
		}
		if err := s.repo.MarkRefreshTokenUsed(ctx, tx, rec.TokenID); err != nil {
			return err
		}
		_ = s.repo.TouchSession(ctx, tx, rec.SessionID)
		pair, err = s.issuePair(ctx, tx, Principal{UserID: rec.UserID, Role: rec.Role, SessionID: rec.SessionID}, rec.ExpiresAt)
		return err
	})
	if err != nil {
		return nil, err
	}
	if reuse {
		s.forgetSessions(ctx, reusedSession)
		s.log.Warn("refresh token reuse detected; session revoked", "session_id", reusedSession)
		return nil, apperr.Unauthorized("Session expired. Please sign in again.")
	}
	return pair, nil
}

func (s *Service) Logout(ctx context.Context, p Principal) error {
	if err := s.repo.RevokeSession(ctx, s.pool, p.SessionID, "logout"); err != nil {
		return err
	}
	s.forgetSessions(ctx, p.SessionID)
	return audit.Write(ctx, s.pool, audit.Entry{ActorID: p.UserID, ActorRole: string(p.Role), Action: "auth.logout", EntityType: "session", EntityID: p.SessionID.String()})
}

// RevokeAllSessions signs the user out everywhere (logout-all, password change, suspension).
func (s *Service) RevokeAllSessions(ctx context.Context, db database.DBTX, userID uuid.UUID, reason string) error {
	ids, err := s.repo.RevokeUserSessions(ctx, db, userID, reason, uuid.Nil)
	if err != nil {
		return err
	}
	s.forgetSessions(ctx, ids...)
	return nil
}

func (s *Service) ListSessions(ctx context.Context, p Principal) ([]Session, error) {
	sessions, err := s.repo.ListSessions(ctx, s.pool, p.UserID)
	for i := range sessions {
		sessions[i].Current = sessions[i].ID == p.SessionID
	}
	return sessions, err
}

func (s *Service) RevokeSession(ctx context.Context, p Principal, sessionID uuid.UUID) error {
	owner, err := s.repo.SessionOwner(ctx, s.pool, sessionID)
	if err != nil {
		return err
	}
	if owner != p.UserID {
		return apperr.NotFound("session") // do not reveal that the session exists
	}
	if err := s.repo.RevokeSession(ctx, s.pool, sessionID, "revoked_by_user"); err != nil {
		return err
	}
	s.forgetSessions(ctx, sessionID)
	return nil
}

// SessionActive is called by the auth middleware on every request. The result
// is cached for 60 seconds; revocation deletes the cache entry immediately.
func (s *Service) SessionActive(ctx context.Context, sid uuid.UUID) (bool, error) {
	key := "sess:" + sid.String()
	if raw, ok, err := s.cache.Get(ctx, key); err == nil && ok {
		return string(raw) == "1", nil
	}
	ok, err := s.repo.SessionValid(ctx, s.pool, sid)
	if err != nil {
		return false, err
	}
	val := "0"
	if ok {
		val = "1"
	}
	_ = s.cache.Set(ctx, key, []byte(val), 60*time.Second)
	return ok, nil
}

func (s *Service) forgetSessions(ctx context.Context, ids ...uuid.UUID) {
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = "sess:" + id.String()
	}
	_ = s.cache.Delete(ctx, keys...)
}

func (s *Service) Me(ctx context.Context, p Principal) (*User, error) {
	return s.repo.UserByID(ctx, s.pool, p.UserID)
}

func (s *Service) VerifyEmail(ctx context.Context, token string) error {
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		uid, err := s.repo.ConsumeUserToken(ctx, tx, "email_verification", HashToken(token))
		if err != nil {
			return err
		}
		if err := s.repo.MarkEmailVerified(ctx, tx, uid); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: uid, ActorRole: "user", Action: "auth.email_verified", EntityType: "user", EntityID: uid.String()})
	})
}

func (s *Service) ResendVerification(ctx context.Context, p Principal) error {
	u, err := s.repo.UserByID(ctx, s.pool, p.UserID)
	if err != nil {
		return err
	}
	if u.EmailVerifiedAt != nil {
		return apperr.Conflict("already_verified", "Your email is already verified.")
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error { return s.queueVerificationEmail(ctx, tx, u) })
}

// ForgotPassword always succeeds from the caller's point of view, so it cannot
// be used to discover which emails have accounts.
func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	u, err := s.repo.UserByEmail(ctx, s.pool, normalizeEmail(email))
	if err != nil || u.Status != "active" {
		return nil
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		token, hash, err := NewOpaqueToken()
		if err != nil {
			return err
		}
		if err := s.repo.InsertUserToken(ctx, tx, u.ID, "password_reset", hash, s.now().Add(time.Hour)); err != nil {
			return err
		}
		return jobs.Enqueue(ctx, tx, mailer.JobKind, mailer.EmailJob{To: u.Email, Template: "password_reset",
			Data: map[string]string{"name": u.FullName, "link": s.publicURL + "/reset-password?token=" + token}}, jobs.Options{})
	})
}

func (s *Service) ResetPassword(ctx context.Context, token, newPassword string) error {
	v := validate.New()
	v.Password("password", newPassword)
	if err := v.Err(); err != nil {
		return err
	}
	hash, err := s.hasher.Hash(newPassword)
	if err != nil {
		return apperr.Internal(err)
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		uid, err := s.repo.ConsumeUserToken(ctx, tx, "password_reset", HashToken(token))
		if err != nil {
			return err
		}
		if err := s.repo.UpdatePassword(ctx, tx, uid, hash); err != nil {
			return err
		}
		// Possession of the email inbox proves ownership, so verify it too.
		if err := s.repo.MarkEmailVerified(ctx, tx, uid); err != nil {
			return err
		}
		if err := s.RevokeAllSessions(ctx, tx, uid, "password_reset"); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: uid, ActorRole: "user", Action: "auth.password_reset", EntityType: "user", EntityID: uid.String()})
	})
}

func (s *Service) ChangePassword(ctx context.Context, p Principal, current, next string) error {
	u, err := s.repo.UserByID(ctx, s.pool, p.UserID)
	if err != nil {
		return err
	}
	if err := s.hasher.Verify(current, u.PasswordHash); err != nil {
		return apperr.Validation(map[string]string{"current_password": "is incorrect"})
	}
	v := validate.New()
	v.Password("new_password", next)
	v.Check(current != next, "new_password", "must differ from the current password")
	if err := v.Err(); err != nil {
		return err
	}
	hash, err := s.hasher.Hash(next)
	if err != nil {
		return apperr.Internal(err)
	}
	return database.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.repo.UpdatePassword(ctx, tx, u.ID, hash); err != nil {
			return err
		}
		// Keep the current session, sign out every other one.
		ids, err := s.repo.RevokeUserSessions(ctx, tx, u.ID, "password_changed", p.SessionID)
		if err != nil {
			return err
		}
		s.forgetSessions(ctx, ids...)
		if err := jobs.Enqueue(ctx, tx, mailer.JobKind, mailer.EmailJob{To: u.Email, Template: "password_changed",
			Data: map[string]string{"name": u.FullName}}, jobs.Options{}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{ActorID: u.ID, ActorRole: string(u.Role), Action: "auth.password_changed", EntityType: "user", EntityID: u.ID.String()})
	})
}

// Hasher exposes the configured hasher (used by the seed command).
func (s *Service) Hasher() *PasswordHasher { return s.hasher }
