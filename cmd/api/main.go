// Command api serves the TrendRadar REST API and static-adjacent health probe.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tping/trendradar/internal/api"
	"github.com/tping/trendradar/internal/config"
	"github.com/tping/trendradar/internal/database"
	"github.com/tping/trendradar/internal/logging"
	"github.com/tping/trendradar/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}
	log := logging.New(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("database connect failed", "error", err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool, log); err != nil {
		log.Error("database migration failed", "error", err)
		os.Exit(1)
	}
	st := store.New(pool)
	defer st.Close()

	if cfg.AdminKey == "" {
		log.Warn("TRENDRADAR_ADMIN_KEY is unset: admin endpoints are open to local callers (single-user mode)")
	}
	if cfg.APIKey == "" {
		log.Warn("TRENDRADAR_API_KEY is unset: read endpoints are unauthenticated")
	}

	handler := api.NewRouter(st, cfg, log)
	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      75 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	go func() {
		log.Info("api listening", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("api server failed", "error", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("api shutdown failed", "error", err)
	}
	log.Info("api stopped")
}
