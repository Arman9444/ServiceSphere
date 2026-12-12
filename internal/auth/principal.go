package auth

import (
	"context"

	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
)

type Role string

const (
	RoleCustomer Role = "customer"
	RoleProvider Role = "provider"
	RoleAdmin    Role = "admin"
)

func (r Role) Valid() bool { return r == RoleCustomer || r == RoleProvider || r == RoleAdmin }

// Principal is "who is making this request". It is created by the
// authentication middleware from a verified token and passed explicitly to
// service methods. Services never read identity from request bodies.
type Principal struct {
	UserID    uuid.UUID
	Role      Role
	SessionID uuid.UUID
}

func (p Principal) IsAdmin() bool    { return p.Role == RoleAdmin }
func (p Principal) IsProvider() bool { return p.Role == RoleProvider }
func (p Principal) IsCustomer() bool { return p.Role == RoleCustomer }

// SystemPrincipal is used by background jobs acting on behalf of the platform.
var SystemPrincipal = Principal{Role: "system"}

func (p Principal) IsSystem() bool { return p.Role == "system" }

type ctxKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the authenticated principal, if any.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok && p.UserID != uuid.Nil
}

// MustFromContext returns the principal or an Unauthorized error. Handlers on
// authenticated routes use it; the middleware guarantees presence, but the
// check keeps handlers safe if a route is mis-wired.
func MustFromContext(ctx context.Context) (Principal, error) {
	p, ok := FromContext(ctx)
	if !ok {
		return Principal{}, apperr.Unauthorized("")
	}
	return p, nil
}
