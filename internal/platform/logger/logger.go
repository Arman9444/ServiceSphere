// Package logger configures the process-wide structured logger (log/slog).
package logger

import (
	"io"
	"log/slog"
	"strings"
)

// New returns a JSON (production) or text (local) logger at the given level.
func New(w io.Writer, level, format string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl, ReplaceAttr: redact}
	var h slog.Handler
	if format == "text" {
		h = slog.NewTextHandler(w, opts)
	} else {
		h = slog.NewJSONHandler(w, opts)
	}
	return slog.New(h)
}

// redact removes values of attributes whose names suggest secrets, as a last
// line of defence against accidentally logging credentials.
func redact(_ []string, a slog.Attr) slog.Attr {
	switch strings.ToLower(a.Key) {
	case "password", "token", "refresh_token", "access_token", "authorization", "api_key", "secret", "cookie":
		return slog.String(a.Key, "[REDACTED]")
	}
	return a
}
