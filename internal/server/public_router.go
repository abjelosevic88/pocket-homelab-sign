package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// PublicRouter serves ONLY what people without an account need: the signing
// pages (/s/…), a template's public link (/t/…), Check a PDF (/check), their
// API (/api/v1/public/…) and the web app's files. Run it on PUBLIC_PORT and
// put only that port on the internet; the app itself stays private.
func (s *Server) PublicRouter() http.Handler {
	r := chi.NewRouter()
	if s.cfg.TrustProxy {
		r.Use(middleware.RealIP)
	}
	r.Use(middleware.RequestID)
	r.Use(s.logging)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			next.ServeHTTP(w, r)
		})
	})
	r.Get("/healthz", s.handleHealth)
	r.Route("/api/v1/public", func(r chi.Router) {
		r.Use(middleware.Timeout(120 * time.Second))
		s.publicRoutes(r)
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasPrefix(p, "/s/"), strings.HasPrefix(p, "/t/"), p == "/check",
			strings.HasPrefix(p, "/assets/"), p == "/favicon.svg", p == "/manifest.webmanifest", p == "/apple-touch-icon.png",
			strings.HasPrefix(p, "/icon-") && strings.HasSuffix(p, ".png"):
			s.handleSPA(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	return r
}
