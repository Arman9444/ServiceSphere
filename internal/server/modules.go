package server

import (
	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/app"
	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/recommendation"
	"github.com/Arman9444/ServiceSphere/internal/review"
	"github.com/Arman9444/ServiceSphere/internal/search"
)

// moduleHandlers mounts the routes of the review, support, search, analytics,
// fraud and AI modules into the groups defined in router.go.
type moduleHandlers struct {
	a      *app.App
	search *search.Handler
	recs   *recommendation.Handler
	review *review.Handler
}

func newModuleHandlers(a *app.App) *moduleHandlers {
	return &moduleHandlers{
		a:      a,
		search: search.NewHandler(a.Search),
		recs:   recommendation.NewHandler(a.Recommendations),
		review: review.NewHandler(a.Reviews),
	}
}

// public: no login required (auth optional — handlers personalise when present).
func (m *moduleHandlers) public(r chi.Router) {
	m.search.PublicRoutes(r)
	m.recs.PublicRoutes(r)
	m.review.PublicRoutes(r)
}

// me: /me/* for any logged-in user.
func (m *moduleHandlers) me(r chi.Router) {
	m.search.MeRoutes(r)
	r.With(auth.RequireRole(auth.RoleCustomer)).Group(m.review.MeRoutes)
}

// bookings: /bookings/* (authenticated; handlers check ownership).
func (m *moduleHandlers) bookings(r chi.Router) {
	m.review.BookingRoutes(r)
}

// authenticated: other routes for any logged-in user.
func (m *moduleHandlers) authenticated(r chi.Router) {
	m.recs.Routes(r)
	m.review.Routes(r)
}

// provider: /provider/* (provider role).
func (m *moduleHandlers) provider(r chi.Router) {
	m.review.ProviderRoutes(r)
}

// admin: /admin/* (admin role).
func (m *moduleHandlers) admin(r chi.Router) {
	m.review.AdminRoutes(r)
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
