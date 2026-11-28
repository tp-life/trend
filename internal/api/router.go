package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/tping/trendradar/internal/config"
	"github.com/tping/trendradar/internal/store"
)

// Server holds API dependencies.
type Server struct {
	store *store.Store
	cfg   config.Config
	log   *slog.Logger
}

// NewRouter builds the HTTP handler.
func NewRouter(st *store.Store, cfg config.Config, log *slog.Logger) http.Handler {
	s := &Server{store: st, cfg: cfg, log: log}
	r := chi.NewRouter()
	r.Use(requestID)
	r.Use(securityHeaders)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(accessLog(log))
	r.Use(cors(cfg.AllowedOrigin))
	r.Use(middleware.Timeout(60 * time.Second))

	r.Get("/healthz", s.healthz)
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(noStore)
		r.Use(newRateLimiter(cfg.RateLimitPerMin).middleware)
		r.Use(apiKeyAuth(cfg.APIKey, cfg.AdminKey))
		r.Get("/healthz", s.healthz)
		r.Get("/dashboard", s.dashboard)
		r.Get("/events", s.listEvents)
		r.Get("/events/{eventID}", s.getEvent)
		r.Get("/events/{eventID}/timeline", s.eventTimeline)
		r.Get("/events/{eventID}/items", s.eventItems)
		r.Get("/events/{eventID}/evidence", s.eventEvidence)
		r.Get("/events/{eventID}/sentiment", s.eventSentiment)
		r.Get("/events/{eventID}/opportunities", s.eventOpportunities)
		r.Get("/trends", s.listTrends)
		r.Get("/opportunities", s.listOpportunities)
		r.Get("/opportunities/{opportunityID}", s.getOpportunity)
		r.Get("/reports", s.listReports)
		r.Get("/reports/{reportID}", s.getReport)
		r.Get("/sources", s.listSources)
		r.Get("/sources/{code}/runs", s.sourceRuns)
		r.Get("/system/runtime", s.systemRuntime)

		r.Group(func(r chi.Router) {
			r.Use(adminAuth(cfg.AdminKey))
			r.Get("/admin/check", s.adminCheck)
			r.Post("/sources", s.createSource)
			r.Post("/sources/schedule/batch", s.batchScheduleSources)
			r.Patch("/sources/{code}", s.patchSource)
			r.Delete("/sources/{code}", s.deleteSource)
			r.Post("/sources/{code}/run", s.triggerSourceRun)
			r.Get("/cluster-reviews", s.listReviews)
			r.Post("/cluster-reviews/{reviewID}/approve", s.approveReview)
			r.Post("/cluster-reviews/{reviewID}/reject", s.rejectReview)
			r.Post("/events/{eventID}/merge-review", s.mergeEvent)
			r.Post("/events/{eventID}/split-review", s.splitEvent)
			r.Post("/events/{eventID}/archive", s.archiveEvent)
			r.Get("/audit-logs", s.listAudit)
			r.Post("/reports/generate", s.generateReport)
		})
	})
	r.NotFound(s.notFound)
	return r
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "database_unavailable", "database ping failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok", "time": time.Now().UTC(), "service": "trendradar-api",
	})
}
