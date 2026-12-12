package auth

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct {
	svc          *Service
	cookieSecure bool
	cookieDomain string
}

func NewHandler(svc *Service, cookieSecure bool, cookieDomain string) *Handler {
	return &Handler{svc: svc, cookieSecure: cookieSecure, cookieDomain: cookieDomain}
}

// PublicRoutes are reachable without a session (rate-limited by the router).
func (h *Handler) PublicRoutes(r chi.Router) {
	r.Post("/register", h.register)
	r.Post("/login", h.login)
	r.Post("/refresh", h.refresh)
	r.Post("/verify-email", h.verifyEmail)
	r.Post("/forgot-password", h.forgotPassword)
	r.Post("/reset-password", h.resetPassword)
	r.Get("/csrf", h.csrf)
}

// PrivateRoutes require authentication.
func (h *Handler) PrivateRoutes(r chi.Router) {
	r.Get("/me", h.me)
	r.Post("/logout", h.logout)
	r.Post("/logout-all", h.logoutAll)
	r.Post("/resend-verification", h.resendVerification)
	r.Post("/change-password", h.changePassword)
	r.Get("/sessions", h.sessions)
	r.Delete("/sessions/{id}", h.revokeSession)
}

type authResponse struct {
	User   *User      `json:"user"`
	Tokens *TokenPair `json:"tokens"`
	// RefreshToken is included only when the client asks for it with
	// "X-Client: api" (mobile/CLI). Browsers receive it as an HttpOnly cookie.
	RefreshToken string `json:"refresh_token,omitempty"`
}

func (h *Handler) respondWithSession(w http.ResponseWriter, r *http.Request, status int, u *User, pair *TokenPair) {
	h.setSessionCookies(w, pair)
	resp := authResponse{User: u, Tokens: pair}
	if r.Header.Get("X-Client") == "api" {
		resp.RefreshToken = pair.RefreshToken
	}
	httpx.JSON(w, status, map[string]any{"data": resp})
}

func (h *Handler) setSessionCookies(w http.ResponseWriter, pair *TokenPair) {
	http.SetCookie(w, &http.Cookie{
		Name: AccessCookie, Value: pair.AccessToken, Path: "/", Domain: h.cookieDomain,
		Expires: pair.AccessExpiresAt, HttpOnly: true, Secure: h.cookieSecure, SameSite: http.SameSiteLaxMode,
	})
	// The refresh cookie is only sent to the auth endpoints and never cross-site.
	http.SetCookie(w, &http.Cookie{
		Name: RefreshCookie, Value: pair.RefreshToken, Path: "/api/v1/auth", Domain: h.cookieDomain,
		Expires: pair.RefreshExpiresAt, HttpOnly: true, Secure: h.cookieSecure, SameSite: http.SameSiteStrictMode,
	})
	h.setCSRFCookie(w)
}

func (h *Handler) setCSRFCookie(w http.ResponseWriter) string {
	token, _, _ := NewOpaqueToken()
	// Readable by JavaScript on our origin (HttpOnly=false) — that is the point of double-submit.
	http.SetCookie(w, &http.Cookie{
		Name: CSRFCookie, Value: token, Path: "/", Domain: h.cookieDomain,
		Expires: time.Now().Add(30 * 24 * time.Hour), HttpOnly: false, Secure: h.cookieSecure, SameSite: http.SameSiteLaxMode,
	})
	return token
}

func (h *Handler) clearSessionCookies(w http.ResponseWriter) {
	for _, c := range []struct{ name, path string }{{AccessCookie, "/"}, {RefreshCookie, "/api/v1/auth"}} {
		http.SetCookie(w, &http.Cookie{Name: c.name, Value: "", Path: c.path, Domain: h.cookieDomain, MaxAge: -1,
			HttpOnly: true, Secure: h.cookieSecure, SameSite: http.SameSiteLaxMode})
	}
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var in RegisterInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	u, pair, err := h.svc.Register(r.Context(), in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	h.respondWithSession(w, r, http.StatusCreated, u, pair)
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	u, pair, err := h.svc.Login(r.Context(), in.Email, in.Password)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	h.respondWithSession(w, r, http.StatusOK, u, pair)
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	token := ""
	if c, err := r.Cookie(RefreshCookie); err == nil {
		token = c.Value
	}
	if token == "" && r.ContentLength > 0 {
		var in struct {
			RefreshToken string `json:"refresh_token"`
		}
		if err := httpx.Decode(w, r, &in); err != nil {
			httpx.Error(w, r, err)
			return
		}
		token = in.RefreshToken
	}
	pair, err := h.svc.Refresh(r.Context(), token)
	if err != nil {
		h.clearSessionCookies(w)
		httpx.Error(w, r, err)
		return
	}
	h.setSessionCookies(w, pair)
	resp := map[string]any{"tokens": pair}
	if r.Header.Get("X-Client") == "api" {
		resp["refresh_token"] = pair.RefreshToken
	}
	httpx.OK(w, resp)
}

func (h *Handler) csrf(w http.ResponseWriter, r *http.Request) {
	token := h.setCSRFCookie(w)
	httpx.OK(w, map[string]string{"csrf_token": token})
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	p, err := MustFromContext(r.Context())
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	u, err := h.svc.Me(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]any{"user": u, "session_id": p.SessionID})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	p, _ := MustFromContext(r.Context())
	if err := h.svc.Logout(r.Context(), p); err != nil {
		httpx.Error(w, r, err)
		return
	}
	h.clearSessionCookies(w)
	httpx.NoContent(w)
}

func (h *Handler) logoutAll(w http.ResponseWriter, r *http.Request) {
	p, _ := MustFromContext(r.Context())
	if err := h.svc.RevokeAllSessions(r.Context(), h.svc.pool, p.UserID, "logout_all"); err != nil {
		httpx.Error(w, r, err)
		return
	}
	h.clearSessionCookies(w)
	httpx.NoContent(w)
}

func (h *Handler) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.VerifyEmail(r.Context(), in.Token); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]bool{"verified": true})
}

func (h *Handler) resendVerification(w http.ResponseWriter, r *http.Request) {
	p, _ := MustFromContext(r.Context())
	if err := h.svc.ResendVerification(r.Context(), p); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"data": map[string]bool{"sent": true}})
}

func (h *Handler) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.ForgotPassword(r.Context(), in.Email); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"data": map[string]string{
		"message": "If an account exists for that email, a reset link has been sent."}})
}

func (h *Handler) resetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.ResetPassword(r.Context(), in.Token, in.Password); err != nil {
		httpx.Error(w, r, err)
		return
	}
	h.clearSessionCookies(w)
	httpx.OK(w, map[string]bool{"reset": true})
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := MustFromContext(r.Context())
	var in struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.ChangePassword(r.Context(), p, in.CurrentPassword, in.NewPassword); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]bool{"changed": true})
}

func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	p, _ := MustFromContext(r.Context())
	list, err := h.svc.ListSessions(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, list)
}

func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	p, _ := MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if id == p.SessionID {
		httpx.Error(w, r, apperr.Invalid("use_logout", "Use logout to end the current session."))
		return
	}
	if err := h.svc.RevokeSession(r.Context(), p, id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
