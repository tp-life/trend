// Command worker runs the collector scheduler, connector runners and analysis
// jobs. It is a separate process from the API but shares the same database.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/tping/trendradar/internal/ai"
	"github.com/tping/trendradar/internal/browser"
	"github.com/tping/trendradar/internal/collector"
	"github.com/tping/trendradar/internal/config"
	"github.com/tping/trendradar/internal/connectors"
	"github.com/tping/trendradar/internal/database"
	"github.com/tping/trendradar/internal/logging"
	"github.com/tping/trendradar/internal/opportunity"
	"github.com/tping/trendradar/internal/sentiment"
	"github.com/tping/trendradar/internal/source"
	"github.com/tping/trendradar/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "error", err)
		os.Exit(1)
	}
	log := logging.New(cfg.LogLevel)
	if err := source.ConfigureProxy(cfg.ProxyURL, cfg.NoProxy); err != nil {
		log.Error("configure outbound proxy failed", "error", err)
		os.Exit(1)
	}
	if source.ProxyEnabled() {
		log.Info("outbound proxy configured", "source", "TRENDRADAR_PROXY_URL")
	} else {
		log.Info("outbound proxy not configured; standard HTTP_PROXY/HTTPS_PROXY/NO_PROXY are honored")
	}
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

	// RSS feeds are operator-configured. Without explicit auto-approval the
	// source stays in review_required and will not be collected.
	if len(cfg.RSSFeeds) > 0 {
		if err := st.EnsureRSSConfig(ctx, cfg.RSSFeeds, cfg.RSSAutoApprove, "operator-env"); err != nil {
			log.Error("configure RSS feeds failed", "error", err)
			os.Exit(1)
		}
		if cfg.RSSAutoApprove {
			log.Info("RSS feeds approved by explicit TRENDRADAR_RSS_AUTO_APPROVE", "feeds", len(cfg.RSSFeeds))
		} else {
			log.Info("RSS feeds registered; approval state is unchanged (review in Sources if required)", "feeds", len(cfg.RSSFeeds))
		}
	}

	var aiClient *ai.Client
	if cfg.OllamaURL != "" {
		aiClient = ai.New(cfg.OllamaURL, cfg.OllamaModel)
		log.Info("local AI enabled", "model", cfg.OllamaModel)
	} else {
		log.Info("local AI disabled; deterministic analysis will be used")
	}
	processor := collector.NewProcessor(st, sentiment.New(aiClient), opportunity.New(), log)
	snapshotter := collector.NewSnapshotter(st, log)
	runner := collector.NewRunner(st, connectors.Default(), cfg, log, processor, snapshotter)
	worker := collector.NewWorker(st, cfg, log, runner, snapshotter)

	browserStatus := browser.Inspect(browser.Config{
		ExecPath:          cfg.BrowserPath,
		WSURL:             cfg.BrowserWSURL,
		Headless:          cfg.BrowserHeadless,
		Timeout:           cfg.BrowserTimeout,
		MaxConcurrency:    cfg.BrowserMaxConcurrency,
		UserAgent:         cfg.BrowserUserAgent,
		ProxyURL:          cfg.ProxyURL,
		DefaultProfileDir: cfg.BrowserProfileDir,
	})
	if browserStatus.Available {
		log.Info("headless browser ready", "mode", browserStatus.Mode, "target", browserStatus.Target,
			"max_concurrency", browserStatus.MaxConcurrency, "timeout_s", browserStatus.TimeoutSeconds)
	} else {
		log.Warn("headless browser unavailable; headless_browser sources will fail until Chrome/Chromium or TRENDRADAR_BROWSER_WS_URL is configured",
			"detail", browserStatus.Message)
	}

	log.Info("worker starting", "workers", cfg.WorkerCount, "scheduler_tick", cfg.SchedulerTick,
		"snapshot_interval", cfg.SnapshotEvery, "report_hour_utc", cfg.ReportHourUTC)
	if err := worker.Run(ctx); err != nil {
		log.Error("worker stopped with error", "error", err)
		os.Exit(1)
	}
	log.Info("worker stopped")
}
