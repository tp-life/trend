package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// securityHeaders applies browser hardening to both the API and the optional
// natively served frontend.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

// notFound serves the built SPA for unmatched non-API paths. Unknown API
// routes still return a JSON 404 instead of an HTML document.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/healthz") {
		writeError(w, r, http.StatusNotFound, "not_found", "route not found")
		return
	}
	if s.cfg.WebDir == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "frontend is not served by this process (set TRENDRADAR_WEB_DIR)")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	dir := filepath.Clean(s.cfg.WebDir)
	cleanURL := filepath.FromSlash(strings.TrimPrefix(path, "/"))
	target := filepath.Join(dir, cleanURL)
	rel, err := filepath.Rel(dir, target)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		http.NotFound(w, r)
		return
	}
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		if strings.HasPrefix(path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeFile(w, r, target)
		return
	}
	// Missing assets should 404 rather than returning HTML with a JS MIME type.
	if filepath.Ext(path) != "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, filepath.Join(dir, "index.html"))
}
