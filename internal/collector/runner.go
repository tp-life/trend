package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/browser"
	"github.com/tping/trendradar/internal/config"
	"github.com/tping/trendradar/internal/connectors"
	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/normalize"
	"github.com/tping/trendradar/internal/source"
	"github.com/tping/trendradar/internal/store"
)

// ErrNotAuthorized prevents collection from sources whose terms review is
// incomplete. Authorization is enforced here and again in the query that
// selects due sources.
var ErrNotAuthorized = errors.New("source is not authorized for automated collection and storage")

// Runner executes one source collection run.
type Runner struct {
	store         *store.Store
	registry      connectors.Registry
	cfg           config.Config
	log           *slog.Logger
	processor     *Processor
	snapshotter   *Snapshotter
	browserClient browser.Fetcher
}

// NewRunner wires a collection runner with a shared bounded headless browser client.
func NewRunner(st *store.Store, registry connectors.Registry, cfg config.Config, log *slog.Logger, processor *Processor, snapshotter *Snapshotter) *Runner {
	bc := browser.NewClient(browser.Config{
		ExecPath:          cfg.BrowserPath,
		WSURL:             cfg.BrowserWSURL,
		Headless:          cfg.BrowserHeadless,
		Timeout:           cfg.BrowserTimeout,
		MaxConcurrency:    cfg.BrowserMaxConcurrency,
		UserAgent:         cfg.BrowserUserAgent,
		ProxyURL:          cfg.ProxyURL,
		DefaultProfileDir: cfg.BrowserProfileDir,
	})
	return &Runner{
		store: st, registry: registry, cfg: cfg, log: log,
		processor: processor, snapshotter: snapshotter, browserClient: bc,
	}
}

// RunSource performs fetch -> normalize -> upsert -> cluster -> enrich ->
// snapshot. It records an observable source run even on failure and never
// advances the cursor or emits heat snapshots for failed collections.
func (r *Runner) RunSource(ctx context.Context, src domain.Source) error {
	if !src.Enabled || src.AuthorizationStatus != "approved" ||
		src.AutomatedAccessAllowed == nil || !*src.AutomatedAccessAllowed ||
		src.StorageAllowed == nil || !*src.StorageAllowed {
		return fmt.Errorf("%w: %s", ErrNotAuthorized, src.Code)
	}

	start := time.Now().UTC()
	runID, err := r.store.RecordRunStart(ctx, src.ID, src.Cursor)
	if err != nil {
		return fmt.Errorf("record run start: %w", err)
	}
	interval := time.Duration(src.ScheduleSeconds) * time.Second
	if interval < time.Minute {
		interval = time.Minute
	}

	connector, err := r.registry.Build(src.Code, source.Config{
		SourceCode:        src.Code,
		AccessMethod:      src.AccessMethod,
		ConfigJSON:        src.Config,
		UserAgent:         r.cfg.UserAgent,
		GitHubToken:       r.cfg.GitHubToken,
		GDELTQuery:        r.cfg.GDELTQuery,
		HackerNewsLimit:   r.cfg.HackerNewsLimit,
		YouTubeAPIKey:     r.cfg.YouTubeAPIKey,
		MastodonInstance:  r.cfg.MastodonHost,
		WeiboAccessToken:  r.cfg.WeiboAccessToken,
		ZhihuAccessSecret: r.cfg.ZhihuAccessSecret,
		SocialToAIAPIKey:  r.cfg.SocialToAIAPIKey,
		FallbackRSSFeeds:  r.cfg.RSSFeeds,
		Browser: browser.Config{
			ExecPath:          r.cfg.BrowserPath,
			WSURL:             r.cfg.BrowserWSURL,
			Headless:          r.cfg.BrowserHeadless,
			Timeout:           r.cfg.BrowserTimeout,
			MaxConcurrency:    r.cfg.BrowserMaxConcurrency,
			UserAgent:         r.cfg.BrowserUserAgent,
			ProxyURL:          r.cfg.ProxyURL,
			DefaultProfileDir: r.cfg.BrowserProfileDir,
		},
		BrowserFetcher: r.browserClient,
	})
	if err != nil {
		r.finishFailure(ctx, runID, src, start, source.ErrInvalidConfig, err)
		return err
	}

	cursor := source.Cursor{}
	if len(src.Cursor) > 0 {
		_ = json.Unmarshal(src.Cursor, &cursor)
	}
	fetchTimeout := r.cfg.SourceTimeout
	if src.AccessMethod == "headless_browser" && r.cfg.BrowserTimeout+15*time.Second > fetchTimeout {
		fetchTimeout = r.cfg.BrowserTimeout + 15*time.Second
	}
	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	fetch, fetchErr := connector.Fetch(fetchCtx, cursor)
	cancel()
	if fetchErr != nil {
		kind := source.KindOf(fetchErr)
		retryAfter := time.Duration(0)
		if ce, ok := source.AsClassified(fetchErr); ok {
			retryAfter = ce.RetryAfter
		}
		next := nextRunAfter(start, src, kind, retryAfter, src.ConsecutiveFailures+1)
		r.finishFailureWithNext(ctx, runID, src, start, kind, fetchErr, next)
		return fetchErr
	}

	capturedAt := time.Now().UTC().Truncate(time.Minute)
	var inserted, updated, errCount int
	var warnings []string
	touched := map[uuid.UUID]bool{}
	hadNewEvent := false
	seen := map[string]bool{}

	for _, raw := range fetch.Items {
		if err := ctx.Err(); err != nil {
			warnings = append(warnings, "run cancelled: "+err.Error())
			errCount++
			break
		}
		key := raw.ExternalID
		if key == "" {
			key = raw.URL + "|" + raw.Title
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		it := normalize.Normalize(raw, normalize.Options{
			SourceCode:     src.Code,
			StorageAllowed: src.StorageAllowed != nil && *src.StorageAllowed,
			CollectedAt:    time.Now().UTC(),
		})
		if strings.TrimSpace(it.Title) == "" {
			warnings = append(warnings, "skipped item with empty title")
			errCount++
			continue
		}
		summaryText := ""
		if it.Summary != nil {
			summaryText = *it.Summary
		}
		if skip, _ := normalize.ShouldFilterNoise(src.Code, it.Title, summaryText); skip {
			continue
		}
		itemID, wasInserted, err := r.store.UpsertItem(ctx, src.ID, it)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("upsert %s: %v", truncate(key, 60), err))
			errCount++
			continue
		}
		if wasInserted {
			inserted++
		} else {
			updated++
		}
		if len(raw.Metrics) > 0 {
			if err := r.store.InsertMetrics(ctx, itemID, capturedAt, raw.Metrics); err != nil {
				warnings = append(warnings, fmt.Sprintf("metrics %s: %v", truncate(key, 60), err))
				errCount++
			}
		}
		res, err := r.processor.AssignItem(ctx, itemID, it)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("cluster %s: %v", truncate(key, 60), err))
			errCount++
			continue
		}
		touched[res.EventID] = true
		if res.Created {
			hadNewEvent = true
		}
	}
	if err := r.store.RefreshSourceNormalization(ctx, src.ID); err != nil {
		warnings = append(warnings, "normalize source scores: "+err.Error())
		errCount++
	}
	for _, w := range fetch.Warnings {
		warnings = append(warnings, w)
		errCount++
	}

	status := "success"
	health := "healthy"
	if errCount > 0 {
		status = "partial"
		health = "delayed"
	}
	errMsg := ""
	if len(warnings) > 0 {
		errMsg = strings.Join(warnings[:minInt(len(warnings), 3)], "; ")
	}
	next, schedErr := store.ScheduleSpecFor(src).NextRun(start)
	if schedErr != nil {
		next = start.Add(interval)
	}
	if err := r.store.FinishRun(ctx, runID, src.ID, store.RunFinish{
		Status: status, Fetched: len(fetch.Items), Inserted: inserted, Updated: updated,
		Errors: errCount, LatencyMS: time.Since(start).Milliseconds(),
		ErrorCode: errorCode(status), ErrorMessage: errMsg, CursorAfter: cursorJSON(fetch.NextCursor),
	}, next, health); err != nil {
		r.log.Error("finish run failed", "source", src.Code, "error", err)
	}
	r.log.Info("collection run finished", "source", src.Code, "status", status,
		"fetched", len(fetch.Items), "inserted", inserted, "updated", updated,
		"errors", errCount, "events_touched", len(touched))

	// Enrichment is best-effort and cannot roll back stored source content.
	for eventID := range touched {
		if err := r.processor.EnrichEvent(ctx, eventID); err != nil {
			r.log.Warn("event enrichment failed", "event_id", eventID, "error", err)
		}
	}
	if len(touched) > 0 {
		if _, err := r.snapshotter.RunDue(ctx, 5*time.Minute, hadNewEvent); err != nil {
			r.log.Warn("snapshot run failed", "error", err)
		}
	}
	return nil
}

func (r *Runner) finishFailure(ctx context.Context, runID uuid.UUID, src domain.Source, start time.Time, kind source.ErrorKind, cause error) {
	next := nextRunAfter(start, src, kind, 0, src.ConsecutiveFailures+1)
	r.finishFailureWithNext(ctx, runID, src, start, kind, cause, next)
}

func (r *Runner) finishFailureWithNext(ctx context.Context, runID uuid.UUID, src domain.Source, start time.Time, kind source.ErrorKind, cause error, next time.Time) {
	health := healthForKind(kind)
	_ = r.store.FinishRun(ctx, runID, src.ID, store.RunFinish{
		Status: "failed", Errors: 1, LatencyMS: time.Since(start).Milliseconds(),
		ErrorCode: string(kind), ErrorMessage: cause.Error(),
	}, next, health)
	r.log.Error("collection run failed", "source", src.Code, "kind", kind,
		"error", cause, "next_run_at", next)
}

func healthForKind(kind source.ErrorKind) string {
	switch kind {
	case source.ErrRateLimited:
		return "rate_limited"
	case source.ErrAuthRequired:
		return "auth_required"
	case source.ErrParser:
		return "parser_error"
	case source.ErrTimeout, source.ErrUnavailable, source.ErrNetwork:
		return "delayed"
	default:
		return "delayed"
	}
}

// nextRunAfter applies exponential backoff for failures. Rate-limit responses
// honor Retry-After. Auth failures back off for six hours.
func nextRunAfter(now time.Time, src domain.Source, kind source.ErrorKind, retryAfter time.Duration, failures int) time.Time {
	base := time.Duration(src.ScheduleSeconds) * time.Second
	if base < time.Minute {
		base = time.Minute
	}
	switch kind {
	case source.ErrAuthRequired:
		return now.Add(6 * time.Hour)
	case source.ErrRateLimited:
		d := retryAfter
		if d < 15*time.Minute {
			d = 15 * time.Minute
		}
		if d > 6*time.Hour {
			d = 6 * time.Hour
		}
		return now.Add(d)
	case source.ErrParser:
		return now.Add(2 * base)
	}
	mult := math.Pow(2, float64(maxInt(failures-1, 0)))
	d := time.Duration(float64(base) * mult)
	if d > 6*time.Hour {
		d = 6 * time.Hour
	}
	return now.Add(d)
}

func cursorJSON(c *source.Cursor) json.RawMessage {
	if c == nil {
		return nil
	}
	b, _ := json.Marshal(c)
	return b
}

func errorCode(status string) string {
	if status == "partial" {
		return "partial_warnings"
	}
	return ""
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
