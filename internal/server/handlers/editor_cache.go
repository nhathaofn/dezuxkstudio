package handlers

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"app/internal/apperr"
	"app/internal/engine"
)

// EditorCacheResolver resolves and authorizes one editor cache file using its short-lived ticket.
type EditorCacheResolver interface {
	ResolveCacheFile(ctx context.Context, projectID, kindStr, fileName, ticket string) (absPath string, mimeType string, err error)
}

// EditorCache serves project waveforms, filmstrip sprites, and preview proxies over HTTP GET
// with signed ticket validation (never raw ?token= Bearer auth) and Range support.
func EditorCache(resolver EditorCacheResolver, fileGuard engine.FileGuard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if resolver == nil {
			http.Error(w, "editor cache unavailable", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		// Never accept raw bearer tokens in URL query parameters.
		if strings.TrimSpace(q.Get("token")) != "" {
			http.Error(w, "token query parameter is not permitted; use signed ticket", http.StatusUnauthorized)
			return
		}
		projectID := strings.TrimSpace(q.Get("project_id"))
		kind := strings.TrimSpace(q.Get("kind"))
		file := strings.TrimSpace(q.Get("file"))
		ticket := strings.TrimSpace(q.Get("ticket"))
		if projectID == "" || kind == "" || file == "" || ticket == "" {
			http.Error(w, "missing required query parameters", http.StatusBadRequest)
			return
		}

		ctx := engine.WithFileGuard(r.Context(), fileGuard)
		absPath, mimeType, err := resolver.ResolveCacheFile(ctx, projectID, kind, file, ticket)
		if err != nil {
			status := http.StatusBadRequest
			switch {
			case apperr.IsCode(err, apperr.CodeUnauthorized):
				status = http.StatusUnauthorized
			case apperr.IsCode(err, apperr.CodeNotFound):
				status = http.StatusNotFound
			case apperr.IsCode(err, apperr.CodeUnavailable):
				status = http.StatusServiceUnavailable
			}
			http.Error(w, apperr.From(err).Message, status)
			return
		}

		f, err := os.Open(absPath)
		if err != nil {
			if os.IsNotExist(err) {
				http.Error(w, "cache file not found", http.StatusNotFound)
				return
			}
			http.Error(w, "failed to read cache file", http.StatusInternalServerError)
			return
		}
		defer func() { _ = f.Close() }()

		stat, err := f.Stat()
		if err != nil || stat.IsDir() {
			http.Error(w, "invalid cache target", http.StatusNotFound)
			return
		}

		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
		http.ServeContent(w, r, stat.Name(), stat.ModTime(), f)
	}
}
