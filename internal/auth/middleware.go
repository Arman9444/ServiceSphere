package auth

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

const (
	AccessCookie  = "ss_access"
	RefreshCookie = "ss_refresh"
	CSRFCookie    = "ss_csrf"
	CSRFHeader    = "X-CSRF-Token"
)

type Middleware struct {
	tokens *TokenIssuer
	svc    *Service
}

// NewMiddleware builds authentication middleware backed by the auth service.
func NewMiddleware(tokens *TokenIssuer, svc *Service) *Middleware {
	return &Middleware{tokens: tokens, svc: svc}
}

// tokenFromRequest prefers the Authorization header (API clients), then the cookie (browser).
func tokenFromRequest(r *http.Request) (token string, fromCookie bool) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")), false
	}
	if c, err := r.Cookie(AccessCookie); err == nil && c.Value != "" {
		return c.Value, true
	}
	return "", false
}

// authenticate resolves the principal; it returns (principal, true) on success.
func (m *Middleware) authenticate(r *http.Request) (Principal, bool, error) {
	raw, _ := tokenFromRequest(r)
	if raw == "" {
		return Principal{}, false, nil
	}
	p, err := m.tokens.Verify(raw)
	if errors.Is(err, jwt.ErrTokenExpired) {
		// Clients refresh once on this code and retry (see docs/api/API_CONTRACT.md).
		return Principal{}, false, apperr.New(apperr.KindUnauthorized, "token_expired", "Your session has expired. Please sign in again.")
	}
	if err != nil {
		return Principal{}, false, apperr.New(apperr.KindUnauthorized, "token_invalid", "Your session is not valid. Please sign in again.")
	}
	active, err := m.svc.SessionActive(r.Context(), p.SessionID)
	if err != nil {
		return Principal{}, false, apperr.Internal(err)
	}
	if !active {
		return Principal{}, false, apperr.New(apperr.KindUnauthorized, "session_revoked", "Your session has ended. Please sign in again.")
	}
	return p, true, nil
}

// Required rejects requests without a valid, non-revoked access token.
func (m *Middleware) Required(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok, err := m.authenticate(r)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		if !ok {
			httpx.Error(w, r, apperr.Unauthorized(""))
			return
		}
		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

// Optional attaches the principal when a valid token is present (e.g. to
// personalise public search) but never rejects the request.
func (m *Middleware) Optional(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok, err := m.authenticate(r); err == nil && ok {
			r = r.WithContext(WithPrincipal(r.Context(), p))
		}
		next.ServeHTTP(w, r)
	})
}

// RequireRole allows only the listed roles. It must run after Required.
func RequireRole(roles ...Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := FromContext(r.Context())
			if !ok {
				httpx.Error(w, r, apperr.Unauthorized(""))
				return
			}
			if !slices.Contains(roles, p.Role) {
				httpx.Error(w, r, apperr.Forbidden(""))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CSRF implements the double-submit cookie pattern for cookie-authenticated
// requests. A malicious site can make the browser SEND our cookies, but it
// cannot READ the ss_csrf cookie to copy it into the X-CSRF-Token header.
// Requests authenticated with an Authorization header are not vulnerable
// (browsers never add that header automatically) and skip the check.
func CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			next.ServeHTTP(w, r)
			return
		}
		_, errAccess := r.Cookie(AccessCookie)
		_, errRefresh := r.Cookie(RefreshCookie)
		if errAccess != nil && errRefresh != nil {
			// No auth cookies: nothing for a cross-site request to abuse.
			next.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(CSRFCookie)
		header := r.Header.Get(CSRFHeader)
		if err != nil || c.Value == "" || header == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(header)) != 1 {
			httpx.Error(w, r, apperr.New(apperr.KindForbidden, "csrf_failed", "Security check failed. Refresh the page and try again."))
			return
		}
		next.ServeHTTP(w, r)
	})
}
