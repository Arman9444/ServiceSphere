// Package storage saves uploaded files. Files are validated by their CONTENT
// (magic bytes), not by the client-supplied filename or Content-Type, and are
// stored under random names so users cannot choose paths. Image metadata
// (EXIF/XMP, including GPS position) is removed before storing (strip.go).
//
// Two areas: "public" (service images, served at UPLOAD_BASE_URL) and
// "private" (verification documents, only served through an authorized handler).
package storage

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Arman9444/ServiceSphere/internal/platform/apperr"
)

type Area string

const (
	Public  Area = "public"
	Private Area = "private"
)

type Local struct {
	root    string
	baseURL string
}

func NewLocal(root, baseURL string) (*Local, error) {
	for _, a := range []Area{Public, Private} {
		if err := os.MkdirAll(filepath.Join(root, string(a)), 0o750); err != nil {
			return nil, err
		}
	}
	return &Local{root: root, baseURL: strings.TrimRight(baseURL, "/")}, nil
}

type Saved struct {
	Key         string `json:"key"`
	URL         string `json:"url,omitempty"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

var extensions = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/webp":      ".webp",
	"application/pdf": ".pdf",
}

// Save validates and stores r. allowed lists permitted detected content types.
func (l *Local) Save(area Area, r io.Reader, maxBytes int64, allowed ...string) (*Saved, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, apperr.Invalid("upload_failed", "Could not read the uploaded file.")
	}
	if int64(len(data)) > maxBytes {
		return nil, apperr.Invalid("file_too_large", fmt.Sprintf("File must be at most %d MB.", maxBytes>>20))
	}
	if len(data) == 0 {
		return nil, apperr.Invalid("empty_file", "The uploaded file is empty.")
	}
	ct := DetectType(data)
	ok := false
	for _, a := range allowed {
		if a == ct {
			ok = true
		}
	}
	if !ok {
		return nil, apperr.Invalid("unsupported_file_type", "Unsupported file type. Allowed: "+strings.Join(allowed, ", "))
	}
	// Remove EXIF/XMP metadata (GPS position, device details) from images.
	if data, err = StripMetadata(ct, data); err != nil {
		return nil, apperr.Invalid("invalid_image", "The image file is damaged or is not a valid image.")
	}
	name := make([]byte, 16)
	_, _ = rand.Read(name)
	key := hex.EncodeToString(name) + extensions[ct]
	path := filepath.Join(l.root, string(area), key)
	if err := os.WriteFile(path, data, 0o640); err != nil {
		return nil, apperr.Internal(err)
	}
	s := &Saved{Key: key, ContentType: ct, Size: int64(len(data))}
	if area == Public {
		s.URL = l.baseURL + "/" + key
	}
	return s, nil
}

// DetectType sniffs the content type, with an explicit WebP check
// (http.DetectContentType handles JPEG, PNG and PDF).
func DetectType(data []byte) string {
	if len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp"
	}
	ct := http.DetectContentType(data)
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = ct[:i]
	}
	return ct
}

// Open returns a stored file. The key is validated to prevent path traversal.
func (l *Local) Open(area Area, key string) (*os.File, error) {
	if !validKey(key) {
		return nil, apperr.NotFound("file")
	}
	f, err := os.Open(filepath.Join(l.root, string(area), key))
	if errors.Is(err, os.ErrNotExist) {
		return nil, apperr.NotFound("file")
	}
	return f, err
}

func (l *Local) Delete(area Area, key string) error {
	if !validKey(key) {
		return nil
	}
	err := os.Remove(filepath.Join(l.root, string(area), key))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// validKey accepts only names this package generates: 32 hex chars + known extension.
// That rules out "../", absolute paths, NUL bytes and every other traversal trick.
func validKey(key string) bool {
	if strings.Count(key, ".") != 1 {
		return false
	}
	base := strings.TrimSuffix(key, filepath.Ext(key))
	if len(base) != 32 {
		return false
	}
	for _, c := range base {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	_, ok := map[string]bool{".jpg": true, ".png": true, ".webp": true, ".pdf": true}[filepath.Ext(key)]
	return ok
}

// PublicHandler serves public uploads with safe headers (no directory listing).
func (l *Local) PublicHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := filepath.Base(r.URL.Path)
		f, err := l.Open(Public, key)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, key, st.ModTime(), f)
	})
}
