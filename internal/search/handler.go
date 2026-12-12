package search

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
	"github.com/Arman9444/ServiceSphere/internal/platform/validate"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// PublicRoutes: GET /services, GET /search/suggest
func (h *Handler) PublicRoutes(r chi.Router) {
	r.Get("/services", h.search)
	r.Get("/search/suggest", h.suggest)
}

// MeRoutes: /me/search-history
func (h *Handler) MeRoutes(r chi.Router) {
	r.Get("/search-history", h.history)
	r.Delete("/search-history", h.clearHistory)
}

func (h *Handler) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := Params{
		Q:            q.Get("q"),
		Category:     q.Get("category"),
		City:         q.Get("city"),
		LocationType: q.Get("location_type"),
		Sort:         q.Get("sort"),
		Mode:         q.Get("mode"),
		Infer:        q.Get("infer") != "false",
	}
	v := validate.New()
	parseInt := func(name string, dst *int64) {
		if s := q.Get(name); s != "" {
			n, err := strconv.ParseInt(s, 10, 64)
			v.Check(err == nil && n >= 0, name, "must be a non-negative integer")
			*dst = n
		}
	}
	parseInt("min_price_cents", &p.MinPriceCents)
	parseInt("max_price_cents", &p.MaxPriceCents)
	if s := q.Get("min_rating"); s != "" {
		f, err := strconv.ParseFloat(s, 64)
		v.Check(err == nil && f >= 0 && f <= 5, "min_rating", "must be between 0 and 5")
		p.MinRating = f
	}
	if s := q.Get("provider_id"); s != "" {
		id, err := uuid.Parse(s)
		v.Check(err == nil, "provider_id", "must be a UUID")
		p.ProviderID = &id
	}
	if p.Sort != "" {
		v.OneOf("sort", p.Sort, "relevance", "popular", "rating", "price_asc", "price_desc", "newest")
	}
	if p.Mode != "" {
		v.OneOf("mode", p.Mode, "hybrid", "keyword", "semantic")
	}
	if p.LocationType != "" {
		v.OneOf("location_type", p.LocationType, "on_site", "in_store", "remote")
	}
	if err := v.Err(); err != nil {
		httpx.Error(w, r, err)
		return
	}
	var viewer *auth.Principal
	if pr, ok := auth.FromContext(r.Context()); ok {
		viewer = &pr
	}
	pg := httpx.ParsePagination(r, 20)
	results, meta, err := h.svc.Search(r.Context(), viewer, p, pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if results == nil {
		results = []Result{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": results, "meta": meta})
}

func (h *Handler) suggest(w http.ResponseWriter, r *http.Request) {
	s, err := h.svc.Suggest(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, s)
}

func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	items, err := h.svc.History(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, items)
}

func (h *Handler) clearHistory(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	if err := h.svc.ClearHistory(r.Context(), p); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
