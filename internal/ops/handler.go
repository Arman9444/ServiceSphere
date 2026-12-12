package ops

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/auth"
	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
	"github.com/Arman9444/ServiceSphere/internal/platform/httpx"
)

type Handler struct{ svc *Service }

func NewHandler(s *Service) *Handler { return &Handler{svc: s} }

// PublicRoutes: GET /announcements (login optional; filtered by role).
func (h *Handler) PublicRoutes(r chi.Router) {
	r.Get("/announcements", h.activeAnnouncements)
}

// AdminRoutes: /admin/ai/*, /admin/audit-logs, /admin/jobs, /admin/system, /admin/announcements
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Get("/ai/overview", h.overview)
	r.Get("/ai/settings", h.settings)
	r.Put("/ai/settings", h.saveSettings)
	r.Get("/ai/eval", h.latestEval)
	r.Post("/ai/eval", h.runEval)
	r.Get("/audit-logs", h.auditLogs)
	r.Get("/jobs", h.jobs)
	r.Post("/jobs/{id}/retry", h.retryJob)
	r.Get("/system", h.system)
	r.Get("/announcements", h.announcements)
	r.Post("/announcements", h.createAnnouncement)
	r.Patch("/announcements/{id}", h.updateAnnouncement)
	r.Delete("/announcements/{id}", h.deleteAnnouncement)
}

func (h *Handler) overview(w http.ResponseWriter, r *http.Request) {
	o, err := h.svc.Overview(r.Context())
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, o)
}

func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	httpx.OK(w, h.svc.Settings(r.Context()))
}

func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in SettingsInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	v, err := h.svc.SaveSettings(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, v)
}

func (h *Handler) latestEval(w http.ResponseWriter, r *http.Request) {
	rep, err := h.svc.LatestEval(r.Context())
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, rep)
}

func (h *Handler) runEval(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	rep, err := h.svc.RunEval(r.Context(), p)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, rep)
}

func (h *Handler) auditLogs(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 50)
	q := r.URL.Query()
	var actor *uuid.UUID
	if s := q.Get("actor_id"); s != "" {
		id, err := uuid.Parse(s)
		if err != nil {
			httpx.Error(w, r, apperr.Validation(map[string]string{"actor_id": "must be a UUID"}))
			return
		}
		actor = &id
	}
	logs, total, err := h.svc.AuditLogs(r.Context(), q.Get("action"), q.Get("entity_type"), q.Get("entity_id"), actor, pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, logs, pg, total)
}

func (h *Handler) jobs(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 50)
	list, total, err := h.svc.Jobs(r.Context(), r.URL.Query().Get("status"), r.URL.Query().Get("kind"), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) retryJob(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		httpx.Error(w, r, apperr.NotFound("job"))
		return
	}
	if err := h.svc.RetryJob(r.Context(), p, id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, map[string]any{"id": id, "status": "queued"})
}

func (h *Handler) system(w http.ResponseWriter, r *http.Request) {
	httpx.OK(w, h.svc.System(r.Context()))
}

func (h *Handler) activeAnnouncements(w http.ResponseWriter, r *http.Request) {
	var role auth.Role
	if p, ok := auth.FromContext(r.Context()); ok {
		role = p.Role
	}
	list, err := h.svc.ActiveAnnouncements(r.Context(), role)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, list)
}

func (h *Handler) announcements(w http.ResponseWriter, r *http.Request) {
	pg := httpx.ParsePagination(r, 20)
	list, total, err := h.svc.Announcements(r.Context(), pg)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Page(w, list, pg, total)
}

func (h *Handler) createAnnouncement(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	var in AnnouncementInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	a, err := h.svc.CreateAnnouncement(r.Context(), p, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Created(w, a)
}

func (h *Handler) updateAnnouncement(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in AnnouncementInput
	if err := httpx.Decode(w, r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	a, err := h.svc.UpdateAnnouncement(r.Context(), p, id, in)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, a)
}

func (h *Handler) deleteAnnouncement(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.MustFromContext(r.Context())
	id, err := httpx.URLParamUUID(r, "id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteAnnouncement(r.Context(), p, id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
