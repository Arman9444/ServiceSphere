package server

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/ai/assistant"
	"github.com/Arman9444/ServiceSphere/internal/ai/bizai"
	"github.com/Arman9444/ServiceSphere/internal/ai/descgen"
	"github.com/Arman9444/ServiceSphere/internal/ai/rag"
	"github.com/Arman9444/ServiceSphere/internal/analytics"
	"github.com/Arman9444/ServiceSphere/internal/app"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/fraud"
	"github.com/Arman9444/ServiceSphere/internal/ops"
	"github.com/Arman9444/ServiceSphere/internal/platform/middleware"
	"github.com/Arman9444/ServiceSphere/internal/platform/reqctx"
	"github.com/Arman9444/ServiceSphere/internal/recommendation"
	"github.com/Arman9444/ServiceSphere/internal/review"
	"github.com/Arman9444/ServiceSphere/internal/search"
	"github.com/Arman9444/ServiceSphere/internal/support"
)

// moduleHandlers mounts the routes of the review, support, search, analytics,
// fraud and AI modules into the groups defined in router.go.
type moduleHandlers struct {
	a         *app.App
	search    *search.Handler
	recs      *recommendation.Handler
	review    *review.Handler
	support   *support.Handler
	analytics *analytics.Handler
	knowledge *rag.Handler
	assistant *assistant.Handler
	bizai     *bizai.Handler
	descgen   *descgen.Handler
	fraud     *fraud.Handler
	ops       *ops.Handler
}

func newModuleHandlers(a *app.App) *moduleHandlers {
	return &moduleHandlers{
		a:         a,
		search:    search.NewHandler(a.Search),
		recs:      recommendation.NewHandler(a.Recommendations),
		review:    review.NewHandler(a.Reviews),
		support:   support.NewHandler(a.Support),
		analytics: analytics.NewHandler(a.Analytics),
		knowledge: rag.NewHandler(a.Knowledge),
		assistant: assistant.NewHandler(a.Assistant),
		bizai:     bizai.NewHandler(a.BizAI),
		descgen:   descgen.NewHandler(a.DescGen),
		fraud:     fraud.NewHandler(a.Fraud),
		ops:       ops.NewHandler(a.Ops),
	}
}

// byUserOrIP keys AI rate limits on the account when logged in, so users
// behind one shared IP (an office, a mobile carrier NAT) do not block each other.
func byUserOrIP(r *http.Request) string {
	if p, ok := auth.FromContext(r.Context()); ok {
		return "user:" + p.UserID.String()
	}
	return "ip:" + reqctx.From(r.Context()).IP
}

// aiLimit protects model-backed endpoints (cost and abuse). Per-user daily
// quotas and the global budget are enforced separately by the LLM router.
func (m *moduleHandlers) aiLimit(name string, n int) func(http.Handler) http.Handler {
	return middleware.RateLimit(m.a.Limiter, name, n, time.Minute, byUserOrIP)
}

// writesOnly applies mw to non-GET/HEAD requests and lets reads through.
func writesOnly(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		limited := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			limited.ServeHTTP(w, r)
		})
	}
}

// public: no login required (auth optional — handlers personalise when present).
func (m *moduleHandlers) public(r chi.Router) {
	m.search.PublicRoutes(r)
	m.recs.PublicRoutes(r)
	m.review.PublicRoutes(r)
	r.With(m.aiLimit("review_insights", 30)).Group(m.review.InsightsRoute)
	m.ops.PublicRoutes(r)
	r.With(m.aiLimit("knowledge_ask", 20)).Group(m.knowledge.PublicRoutes)
}

// me: /me/* for any logged-in user.
func (m *moduleHandlers) me(r chi.Router) {
	m.search.MeRoutes(r)
	r.With(auth.RequireRole(auth.RoleCustomer)).Group(func(r chi.Router) {
		m.review.MeRoutes(r)
		m.analytics.MeRoutes(r)
	})
}

// bookings: /bookings/* (authenticated; handlers check ownership).
func (m *moduleHandlers) bookings(r chi.Router) {
	m.review.BookingRoutes(r)
	m.support.BookingRoutes(r)
}

// authenticated: other routes for any logged-in user.
func (m *moduleHandlers) authenticated(r chi.Router) {
	m.recs.Routes(r)
	m.review.Routes(r)
	// Creating a ticket runs AI triage (and messages may later), so writes are
	// limited per user; reading tickets is not.
	r.With(writesOnly(m.aiLimit("support_write", 10))).Group(m.support.Routes)
	r.With(auth.RequireRole(auth.RoleCustomer)).Route("/assistant", func(r chi.Router) {
		m.assistant.Routes(r)
		r.With(m.aiLimit("assistant_message", 20)).Post("/conversations/{id}/messages", m.assistant.Send)
	})
}

// provider: /provider/* (provider role).
func (m *moduleHandlers) provider(r chi.Router) {
	m.review.ProviderRoutes(r)
	m.analytics.ProviderRoutes(r)
	m.bizai.ProviderRoutes(r)
	r.With(m.aiLimit("insights_ask", 15)).Post("/insights/ask", m.bizai.Ask)
	r.With(m.aiLimit("service_description", 10)).Post("/ai/service-description", m.descgen.Generate)
}

// admin: /admin/* (admin role).
func (m *moduleHandlers) admin(r chi.Router) {
	m.review.AdminRoutes(r)
	m.support.AdminRoutes(r)
	m.analytics.AdminRoutes(r)
	m.knowledge.AdminRoutes(r)
	m.fraud.AdminRoutes(r)
	m.ops.AdminRoutes(r)
}

func moduleMeta(a *app.App) map[string]any {
	return map[string]any{
		"ai": map[string]any{
			"provider":   a.LLM.Provider(),
			"model":      a.LLM.Model(),
			"embeddings": a.Embeddings.Embedder().Name(),
			"pgvector":   a.Embeddings.UsesPgvector(),
		},
	}
}
