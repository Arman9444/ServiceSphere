// Package httpx contains small HTTP helpers shared by every handler:
// JSON encoding/decoding, the response envelope, error mapping and pagination.
//
// Response envelope:
//
//	success: {"data": <payload>, "meta": {...optional}}
//	error:   {"error": {"code": "...", "message": "...", "fields": {...}, "request_id": "..."}}
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
)

type envelope struct {
	Data any   `json:"data"`
	Meta *Meta `json:"meta,omitempty"`
}

type Meta struct {
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
	Total    int64 `json:"total"`
}

type errorBody struct {
	Error errorPayload `json:"error"`
}

type errorPayload struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Fields    map[string]string `json:"fields,omitempty"`
	RequestID string            `json:"request_id,omitempty"`
}

// JSON writes v as a JSON response with the given status.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

// OK writes {"data": v} with 200.
func OK(w http.ResponseWriter, v any) { JSON(w, http.StatusOK, envelope{Data: v}) }

// Created writes {"data": v} with 201.
func Created(w http.ResponseWriter, v any) { JSON(w, http.StatusCreated, envelope{Data: v}) }

// Page writes a paginated list.
func Page(w http.ResponseWriter, v any, p Pagination, total int64) {
	JSON(w, http.StatusOK, envelope{Data: v, Meta: &Meta{Page: p.Page, PageSize: p.PageSize, Total: total}})
}

// NoContent writes 204.
func NoContent(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }

// Error maps err to an HTTP response. Internal details are logged, never returned.
func Error(w http.ResponseWriter, r *http.Request, err error) {
	reqID := middleware.GetReqID(r.Context())
	e, ok := apperr.As(err)
	if !ok {
		e = apperr.Internal(err)
	}
	status := StatusFor(e.Kind)
	if status >= 500 {
		slog.ErrorContext(r.Context(), "request failed", "err", err, "request_id", reqID, "path", r.URL.Path)
	}
	if e.Kind == apperr.KindRateLimited {
		w.Header().Set("Retry-After", "60")
	}
	JSON(w, status, errorBody{Error: errorPayload{Code: e.Code, Message: e.Message, Fields: e.Fields, RequestID: reqID}})
}

// StatusFor maps an error kind to an HTTP status code.
func StatusFor(k apperr.Kind) int {
	switch k {
	case apperr.KindValidation:
		return http.StatusUnprocessableEntity
	case apperr.KindNotFound:
		return http.StatusNotFound
	case apperr.KindConflict:
		return http.StatusConflict
	case apperr.KindUnauthorized:
		return http.StatusUnauthorized
	case apperr.KindForbidden:
		return http.StatusForbidden
	case apperr.KindRateLimited:
		return http.StatusTooManyRequests
	case apperr.KindUnavailable:
		return http.StatusServiceUnavailable
	case apperr.KindPreconditionFailed:
		return http.StatusPreconditionFailed
	default:
		return http.StatusInternalServerError
	}
}

// MaxJSONBody is the default limit for JSON request bodies.
const MaxJSONBody = 1 << 20 // 1 MiB

// Decode parses a JSON body into dst, rejecting unknown fields, trailing data
// and bodies larger than MaxJSONBody.
func Decode(w http.ResponseWriter, r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		return apperr.New(apperr.KindValidation, "unsupported_media_type", "Content-Type must be application/json.")
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxJSONBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var syntaxErr *json.SyntaxError
		var typeErr *json.UnmarshalTypeError
		var maxErr *http.MaxBytesError
		switch {
		case errors.Is(err, io.EOF):
			return apperr.Invalid("empty_body", "Request body must not be empty.")
		case errors.As(err, &syntaxErr):
			return apperr.Invalid("malformed_json", fmt.Sprintf("Malformed JSON at position %d.", syntaxErr.Offset))
		case errors.As(err, &typeErr):
			return apperr.Validation(map[string]string{typeErr.Field: "has the wrong type"})
		case errors.As(err, &maxErr):
			return apperr.New(apperr.KindValidation, "body_too_large", "Request body is too large.")
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			field := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
			return apperr.Validation(map[string]string{field: "is not a recognised field"})
		default:
			return apperr.Invalid("malformed_json", "Request body could not be parsed.")
		}
	}
	if dec.More() {
		return apperr.Invalid("malformed_json", "Request body must contain a single JSON object.")
	}
	return nil
}

// Pagination holds page/page_size query parameters.
type Pagination struct {
	Page     int
	PageSize int
}

func (p Pagination) Offset() int { return (p.Page - 1) * p.PageSize }
func (p Pagination) Limit() int  { return p.PageSize }

// ParsePagination reads ?page=&page_size= with defaults and a hard cap of 100.
func ParsePagination(r *http.Request, defSize int) Pagination {
	p := Pagination{Page: QueryInt(r, "page", 1), PageSize: QueryInt(r, "page_size", defSize)}
	if p.Page < 1 {
		p.Page = 1
	}
	if p.Page > 10_000 {
		p.Page = 10_000
	}
	if p.PageSize < 1 {
		p.PageSize = defSize
	}
	if p.PageSize > 100 {
		p.PageSize = 100
	}
	return p
}

// QueryInt reads an integer query parameter, returning def when absent or invalid.
func QueryInt(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// QueryString returns a trimmed query parameter.
func QueryString(r *http.Request, key string) string {
	return strings.TrimSpace(r.URL.Query().Get(key))
}

// URLParamUUID parses a chi URL parameter as a UUID.
func URLParamUUID(r *http.Request, name string) (uuid.UUID, error) {
	raw := chi.URLParam(r, name)
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, apperr.Invalid("invalid_id", fmt.Sprintf("%s must be a valid UUID.", name))
	}
	return id, nil
}

// ClientIP returns the client IP set by the RealIP middleware (r.RemoteAddr without port).
func ClientIP(r *http.Request) string {
	addr := r.RemoteAddr
	if i := strings.LastIndex(addr, ":"); i > 0 && !strings.HasSuffix(addr, "]") {
		addr = addr[:i]
	}
	return strings.Trim(addr, "[]")
}
