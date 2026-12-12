// Package server maps URLs to handlers and applies the middleware chain.
// Reading this file top to bottom shows every endpoint and who may call it.
package server

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/Arman9444/ServiceSphere/internal/app"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/booking"
	"github.com/Arman9444/ServiceSphere/internal/catalog"
	"github.com/Arman9444/ServiceSphere/internal/notification"
	"github.com/Arman9444/ServiceSphere/internal/ops"
	"github.com/Arman9444/ServiceSphere/internal/payment"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/idempotency"
	"github.com/Arman9444/ServiceSphere/internal/platform/middleware"
	"github.com/Arman9444/ServiceSphere/internal/provider"
	"github.com/Arman9444/ServiceSphere/internal/user"
)

func New(a *app.App) http.Handler {
	cfg := a.Cfg
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(middleware.ClientMeta(cfg.TrustProxy))
	r.Use(middleware.Logger(a.Log))
	r.Use(middleware.Recover(a.Log))
	r.Use(middleware.SecurityHeaders(cfg.IsProduction()))
	r.Use(middleware.CORS(cfg.CORSOrigins))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { httpx.OK(w, map[string]string{"status": "ok"}) })
	r.Get("/readyz", readiness(a))
	r.Get("/uploads/*", a.Storage.PublicHandler().ServeHTTP)
	r.Head("/uploads/*", a.Storage.PublicHandler().ServeHTTP)
	mountDocs(r)

	authH := auth.NewHandler(a.Auth, cfg.CookieSecure, cfg.CookieDomain)
	userH := user.NewHandler(a.Users)
	provH := provider.NewHandler(a.Providers)
	catH := catalog.NewHandler(a.Catalog, a.Providers)
	bookH := booking.NewHandler(a.Bookings)
	payH := payment.NewHandler(a.Payments)
	notifH := notification.NewHandler(a.Notifications)
	mods := newModuleHandlers(a)

	// requireAuth reuses the principal attached by the Optional middleware and
	// only re-runs verification (to produce the precise 401 code) when absent.
	requireAuth := func(next http.Handler) http.Handler {
		strict := a.AuthMW.Required(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := auth.FromContext(r.Context()); ok {
				next.ServeHTTP(w, r)
				return
			}
			strict.ServeHTTP(w, r)
		})
	}
	customerOnly := auth.RequireRole(auth.RoleCustomer)
	providerOnly := auth.RequireRole(auth.RoleProvider)
	adminOnly := auth.RequireRole(auth.RoleAdmin)
	limit := func(name string, n int, per time.Duration) func(http.Handler) http.Handler {
		return middleware.RateLimit(a.Limiter, name, n, per, middleware.ByIP)
	}

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(middleware.DrainBody)
		r.Use(middleware.BodyLimit(6 << 20)) // JSON is further limited to 1 MiB by httpx.Decode
		r.Use(limit("global", 600, time.Minute))
		r.Use(a.AuthMW.Optional)
		r.Use(auth.CSRF)

		r.Get("/meta", meta(a))

		// ---------- public ----------
		r.Route("/auth", func(r chi.Router) {
			r.With(limit("auth", 30, time.Minute)).Group(authH.PublicRoutes)
			r.With(requireAuth).Group(authH.PrivateRoutes)
		})
		catH.PublicRoutes(r)
		bookH.PublicRoutes(r)
		r.Route("/providers", provH.PublicRoutes)
		r.Post("/webhooks/payments/{gateway}", payH.Webhook)
		mods.public(r)

		// ---------- authenticated ----------
		r.Group(func(r chi.Router) {
			r.Use(requireAuth)

			r.Route("/me", func(r chi.Router) {
				userH.MeRoutes(r)
				r.Route("/notifications", notifH.Routes)
				r.With(customerOnly).Route("/favorites", catH.FavoriteRoutes)
				mods.me(r)
			})

			r.Route("/bookings", func(r chi.Router) {
				r.With(customerOnly, idempotency.Middleware(a.Pool), limit("booking_create", 30, time.Minute)).Post("/", bookH.Create)
				bookH.Routes(r)
				r.With(customerOnly, idempotency.Middleware(a.Pool)).Post("/{id}/payments", payH.Initiate)
				r.Get("/{id}/invoice", payH.Invoice)
				mods.bookings(r)
			})
			r.Route("/payments", payH.Routes)
			mods.authenticated(r)

			// Provider workspace.
			r.With(providerOnly).Route("/provider", func(r chi.Router) {
				provH.WorkspaceRoutes(r)
				r.Route("/services", catH.WorkspaceRoutes)
				r.Get("/earnings", payH.Earnings)
				mods.provider(r)
			})

			// Administration.
			r.With(adminOnly).Route("/admin", func(r chi.Router) {
				userH.AdminRoutes(r)
				provH.AdminRoutes(r)
				catH.AdminRoutes(r)
				payH.AdminRoutes(r)
				r.Get("/bookings", bookH.AdminList)
				mods.admin(r)
			})
		})
	})
	return r
}

func readiness(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		checks := map[string]string{"database": "ok", "redis": "disabled"}
		status := http.StatusOK
		if err := a.Pool.Ping(ctx); err != nil {
			checks["database"], status = "unavailable", http.StatusServiceUnavailable
		}
		if a.Redis != nil {
			checks["redis"] = "ok"
			if err := a.Redis.Ping(ctx).Err(); err != nil {
				checks["redis"], status = "unavailable", http.StatusServiceUnavailable
			}
		}
		httpx.JSON(w, status, map[string]any{"data": checks})
	}
}

func meta(a *app.App) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		m := map[string]any{
			"name":            "ServiceSphere API",
			"version":         ops.Version,
			"environment":     a.Cfg.Env,
			"payment_gateway": a.Payments.GatewayName(),
			"currency":        "BDT",
			"redis":           a.Redis != nil,
		}
		for k, v := range moduleMeta(a) {
			m[k] = v
		}
		httpx.OK(w, m)
	}
}
