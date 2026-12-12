package server

import (
	"github.com/go-chi/chi/v5"

	"github.com/Arman9444/ServiceSphere/internal/app"
)

// moduleHandlers mounts the routes of the review, support, search, analytics,
// fraud and AI modules into the groups defined in router.go.
type moduleHandlers struct{ a *app.App }

func newModuleHandlers(a *app.App) *moduleHandlers { return &moduleHandlers{a: a} }

func (m *moduleHandlers) public(r chi.Router)        {}
func (m *moduleHandlers) me(r chi.Router)            {}
func (m *moduleHandlers) bookings(r chi.Router)      {}
func (m *moduleHandlers) authenticated(r chi.Router) {}
func (m *moduleHandlers) provider(r chi.Router)      {}
func (m *moduleHandlers) admin(r chi.Router)         {}

func moduleMeta(a *app.App) map[string]any { return map[string]any{} }
