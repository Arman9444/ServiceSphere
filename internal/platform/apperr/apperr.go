// Package apperr defines the application's error vocabulary.
//
// Services return *Error values with a Kind. The HTTP layer maps Kind to a
// status code; it never inspects error strings. Unknown errors become 500s
// whose details are logged but not shown to clients.
package apperr

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

type Kind int

const (
	KindInternal Kind = iota
	KindValidation
	KindNotFound
	KindConflict
	KindUnauthorized
	KindForbidden
	KindRateLimited
	KindUnavailable
	KindPreconditionFailed
)

type Error struct {
	Kind    Kind
	Code    string            // stable machine-readable code, e.g. "slot_unavailable"
	Message string            // safe to show to end users
	Fields  map[string]string // per-field validation messages
	Err     error             // wrapped cause (never shown to clients)
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

func New(kind Kind, code, msg string) *Error { return &Error{Kind: kind, Code: code, Message: msg} }

func NotFound(what string) *Error {
	return &Error{Kind: KindNotFound, Code: "not_found", Message: what + " not found"}
}

func Validation(fields map[string]string) *Error {
	return &Error{Kind: KindValidation, Code: "validation_failed", Message: "Some fields are invalid.", Fields: fields}
}

func Invalid(code, msg string) *Error { return &Error{Kind: KindValidation, Code: code, Message: msg} }

func Conflict(code, msg string) *Error { return &Error{Kind: KindConflict, Code: code, Message: msg} }

func Forbidden(msg string) *Error {
	if msg == "" {
		msg = "You do not have permission to perform this action."
	}
	return &Error{Kind: KindForbidden, Code: "forbidden", Message: msg}
}

func Unauthorized(msg string) *Error {
	if msg == "" {
		msg = "Authentication required."
	}
	return &Error{Kind: KindUnauthorized, Code: "unauthorized", Message: msg}
}

func RateLimited(msg string) *Error {
	return &Error{Kind: KindRateLimited, Code: "rate_limited", Message: msg}
}

func Unavailable(code, msg string) *Error {
	return &Error{Kind: KindUnavailable, Code: code, Message: msg}
}

func Internal(err error) *Error {
	return &Error{Kind: KindInternal, Code: "internal_error", Message: "Something went wrong.", Err: err}
}

// As extracts an *Error from any error chain.
func As(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// IsKind reports whether err (or something it wraps) is an *Error of the given kind.
func IsKind(err error, k Kind) bool {
	e, ok := As(err)
	return ok && e.Kind == k
}

// PublicMessage is the user-safe message. Internal errors never reveal details.
// The AI agent uses it to tell the model why a tool call failed.
func (e *Error) PublicMessage() string {
	if e.Kind == KindInternal {
		return "Something went wrong."
	}
	if len(e.Fields) > 0 {
		var parts []string
		for k, v := range e.Fields {
			parts = append(parts, k+" "+v)
		}
		sort.Strings(parts)
		return e.Message + " " + strings.Join(parts, "; ")
	}
	return e.Message
}

// Forbidden reports whether the error is an authorisation failure (audited as "forbidden").
func (e *Error) Forbidden() bool { return e.Kind == KindForbidden }
