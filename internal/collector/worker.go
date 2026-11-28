package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/tping/trendradar/internal/config"
	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/report"
	"github.com/tping/trendradar/internal/source"
	"github.com/tping/trendradar/internal/store"
)

// Worker runs the scheduler and a pool of job consumers.
type Worker struct {
	store       *store.Store
	cfg         config.Config
	log         *slog.Logger
	runner      *Runner
	snapshotter *Snapshotter
}

// NewWorker creates the background worker.
func NewWorker(st *store.Store, cfg config.Config, log *slog.Logger, runner *Runner, snapshotter *Snapshotter) *Worker {
	return &Worker{store: st, cfg: cfg, log: log, runner: runner, snapshotter: snapshotter}
}

// Run blocks until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		w.schedulerLoop(runCtx)
	}()
	for i := 0; i < w.cfg.WorkerCount; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			w.jobLoop(runCtx, id)
		}(i)
	}
	<-ctx.Done()
	cancel()
	wg.Wait()
	return nil
}

func (w *Worker) schedulerLoop(ctx context.Context) {
	ticker := time.NewTicker(w.cfg.SchedulerTick)
	defer ticker.Stop()
	w.scheduleTick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.scheduleTick(ctx)
		}
	}
}

// scheduleTick enqueues due source collections, recurring snapshots and
// reports. It is exported indirectly through tests via ScheduleOnce.
func (w *Worker) scheduleTick(ctx context.Context) {
	now := time.Now().UTC()
	staleAfter := w.cfg.JobTimeout + time.Minute
	if staleAfter < 3*time.Minute {
		staleAfter = 3 * time.Minute
	}
	if recovered, err := w.store.RecoverStaleJobs(ctx, staleAfter); err != nil {
		w.log.Warn("recover stale jobs failed", "error", err)
	} else if recovered > 0 {
		w.log.Warn("recovered stale jobs", "count", recovered)
	}

	due, err := w.store.DueSources(ctx, now, 100)
	if err != nil {
		w.log.Error("load due sources failed", "error", err)
	} else {
		for _, src := range due {
			next, schedErr := store.ScheduleSpecFor(src).NextRun(now)
			if schedErr != nil {
				interval := time.Duration(src.ScheduleSeconds) * time.Second
				if interval < time.Minute {
					interval = time.Minute
				}
				next = now.Add(interval)
			}
			created, err := w.store.EnsureSourceJob(ctx, src.ID, next, w.cfg.MaxJobAttempts)
			if err != nil {
				w.log.Error("enqueue source job failed", "source", src.Code, "error", err)
				continue
			}
			if created {
				w.log.Debug("enqueued collection job", "source", src.Code, "next_run_at", next)
			}
		}
	}
	if _, err := w.store.EnsureRecurringJob(ctx, "snapshot_trends", w.cfg.SnapshotEvery, map[string]any{}); err != nil {
		w.log.Error("enqueue snapshot job failed", "error", err)
	}
	if _, err := w.store.EnsureRecurringJob(ctx, "retention", 24*time.Hour, map[string]any{}); err != nil {
		w.log.Error("enqueue retention job failed", "error", err)
	}
	w.ensureReports(ctx, now)
}

func (w *Worker) ensureReports(ctx context.Context, now time.Time) {
	if now.Hour() < w.cfg.ReportHourUTC {
		return
	}
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := end.Add(-24 * time.Hour)
	if exists, err := w.store.HasReportForPeriod(ctx, "daily", "", start); err == nil && !exists {
		if created, err := w.store.EnsureReportJob(ctx, "daily", "", start, end, false); err != nil {
			w.log.Error("enqueue daily report failed", "error", err)
		} else if created {
			w.log.Info("enqueued daily report", "period_start", start)
		}
	}
	if now.Weekday() == time.Monday {
		wstart := end.Add(-7 * 24 * time.Hour)
		if exists, err := w.store.HasReportForPeriod(ctx, "weekly", "", wstart); err == nil && !exists {
			if created, err := w.store.EnsureReportJob(ctx, "weekly", "", wstart, end, false); err != nil {
				w.log.Error("enqueue weekly report failed", "error", err)
			} else if created {
				w.log.Info("enqueued weekly report", "period_start", wstart)
			}
		}
	}
}

func (w *Worker) jobLoop(ctx context.Context, workerID int) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for {
				job, err := w.store.ClaimJob(ctx)
				if err != nil {
					w.log.Error("claim job failed", "worker", workerID, "error", err)
					break
				}
				if job == nil {
					break
				}
				w.handleJob(ctx, workerID, job)
			}
		}
	}
}

func (w *Worker) handleJob(parent context.Context, workerID int, job *store.Job) {
	jobCtx, cancel := context.WithTimeout(parent, w.cfg.JobTimeout)
	defer cancel()
	log := w.log.With("worker", workerID, "job_id", job.ID, "kind", job.Kind, "attempt", job.Attempts)

	err := w.dispatch(jobCtx, job)
	if err == nil {
		if err := w.store.CompleteJob(context.WithoutCancel(jobCtx), job.ID); err != nil {
			log.Error("complete job failed", "error", err)
		}
		return
	}
	if errors.Is(err, ErrNotAuthorized) {
		log.Warn("job skipped: source not authorized", "error", err)
		_ = w.store.FailJob(context.WithoutCancel(jobCtx), job.ID, job.MaxAttempts, job.MaxAttempts, err.Error(), 0)
		return
	}
	retry := time.Duration(job.Attempts) * 2 * time.Minute
	if ce, ok := source.AsClassified(err); ok && ce.RetryAfter > retry {
		retry = ce.RetryAfter
	}
	if retry > time.Hour {
		retry = time.Hour
	}
	log.Error("job failed", "error", err, "retry_in", retry)
	if err := w.store.FailJob(context.WithoutCancel(jobCtx), job.ID, job.Attempts, job.MaxAttempts, err.Error(), retry); err != nil {
		log.Error("record job failure failed", "error", err)
	}
}

func (w *Worker) dispatch(ctx context.Context, job *store.Job) error {
	switch job.Kind {
	case "collect_source":
		if job.SourceID == nil {
			return fmt.Errorf("collect_source job missing source_id")
		}
		src, err := w.store.GetSourceByID(ctx, *job.SourceID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("%w: source no longer exists", ErrNotAuthorized)
			}
			return err
		}
		return w.runner.RunSource(ctx, *src)
	case "snapshot_trends":
		_, err := w.snapshotter.RunDue(ctx, 0, true)
		return err
	case "retention":
		deleted, err := w.store.CleanupRetention(ctx, time.Now().UTC())
		if err != nil {
			return err
		}
		w.log.Info("retention cleanup finished", "deleted", deleted)
		return nil
	case "analyze_event":
		if job.EventID == nil {
			return fmt.Errorf("analyze_event job missing event_id")
		}
		if err := w.runner.processor.EnrichEvent(ctx, *job.EventID); err != nil {
			return err
		}
		return w.snapshotter.SnapshotEvent(ctx, *job.EventID)
	case "generate_report":
		return w.generateReport(ctx, job)
	default:
		return fmt.Errorf("unknown job kind %q", job.Kind)
	}
}

type reportPayload struct {
	ReportType  string `json:"report_type"`
	Topic       string `json:"topic"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	Force       bool   `json:"force"`
}

func (w *Worker) generateReport(ctx context.Context, job *store.Job) error {
	var p reportPayload
	if err := json.Unmarshal(job.Payload, &p); err != nil {
		return fmt.Errorf("decode report payload: %w", err)
	}
	start, err := time.Parse(time.RFC3339, p.PeriodStart)
	if err != nil {
		return fmt.Errorf("parse period_start: %w", err)
	}
	end, err := time.Parse(time.RFC3339, p.PeriodEnd)
	if err != nil {
		return fmt.Errorf("parse period_end: %w", err)
	}
	switch p.ReportType {
	case "daily", "weekly", "opportunity":
	case "industry":
		if strings.TrimSpace(p.Topic) == "" {
			return fmt.Errorf("industry report requires a topic")
		}
	default:
		return fmt.Errorf("unsupported report type %q", p.ReportType)
	}
	if !p.Force {
		if exists, err := w.store.HasReportForPeriod(ctx, p.ReportType, p.Topic, start); err != nil {
			return err
		} else if exists {
			return nil
		}
	}
	var dataset *store.ReportDataset
	if p.ReportType == "industry" {
		dataset, err = w.store.LoadIndustryReportDataset(ctx, p.Topic, start, end)
	} else {
		dataset, err = w.store.LoadReportDataset(ctx, p.ReportType, start, end)
	}
	if err != nil {
		return err
	}
	events := make([]report.EventData, 0, len(dataset.Events))
	for _, ev := range dataset.Events {
		events = append(events, report.EventData{Event: ev, Evidence: dataset.Evidence[ev.ID]})
	}
	out := report.Generate(report.Dataset{
		ReportType: p.ReportType, Topic: p.Topic, PeriodStart: start, PeriodEnd: end,
		GeneratedAt: time.Now().UTC(), TotalEvents: dataset.TotalEvents,
		Events: events, Opportunities: dataset.Opportunities,
		Sources: dataset.Sources, ItemsBySource: dataset.ItemsBySource,
		MissingSources: dataset.MissingSources,
	})
	var topic *string
	if t := strings.TrimSpace(p.Topic); t != "" {
		topic = &t
	}
	stored, err := w.store.UpsertReport(ctx, domain.Report{
		ReportType: p.ReportType, Topic: topic, Title: out.Title, PeriodStart: &start, PeriodEnd: &end,
		ContentMarkdown: out.Markdown, ModelName: strPtr(out.ModelName),
		ModelVersion: strPtr(out.ModelVersion), PromptVersion: strPtr(out.PromptVersion),
		Coverage: out.Coverage,
	})
	if err != nil {
		return err
	}
	if err := w.store.Audit(ctx, "system", "report.generate", "report", stored.ID.String(),
		"scheduled "+p.ReportType, map[string]any{
			"topic": p.Topic, "period_start": start, "period_end": end, "events": len(events),
		}); err != nil {
		w.log.Warn("audit report failed", "error", err)
	}
	w.log.Info("report generated", "type", p.ReportType, "report_id", stored.ID,
		"period_start", start, "events", len(events))
	return nil
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
