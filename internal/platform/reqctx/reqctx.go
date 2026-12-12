// Package reqctx stores request metadata (client IP, user agent, request id)
// in the context so deeper layers (audit logging, session creation) can use it
// without depending on *http.Request.
package reqctx

import "context"

type Meta struct {
	IP        string
	UserAgent string
	RequestID string
}

type key struct{}

func With(ctx context.Context, m Meta) context.Context { return context.WithValue(ctx, key{}, m) }

func From(ctx context.Context) Meta {
	m, _ := ctx.Value(key{}).(Meta)
	return m
}
