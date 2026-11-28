package store

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tping/trendradar/internal/domain"
)

// ReportDataset is the evidence-bound input used by the report generator.
type ReportDataset struct {
	ReportType     string
	Topic          string
	PeriodStart    time.Time
	PeriodEnd      time.Time
	TotalEvents    int
	Events         []domain.Event
	Evidence       map[uuid.UUID][]domain.Evidence
	Opportunities  []domain.Opportunity
	Sources        []domain.SourceHealth
	ItemsBySource  map[string]int
	MissingSources []string
}

// LoadReportDataset assembles the data for a daily, weekly or opportunity report.
func (s *Store) LoadReportDataset(ctx context.Context, reportType string, start, end time.Time) (*ReportDataset, error) {
	return s.loadReportDataset(ctx, reportType, "", start, end)
}

// LoadIndustryReportDataset loads events matching a topic. The match is
// deliberately simple and explainable: title, summary, keywords, category or
// region contains the topic (case-insensitive substring). It is not a semantic
// search and the report states this limitation.
func (s *Store) LoadIndustryReportDataset(ctx context.Context, topic string, start, end time.Time) (*ReportDataset, error) {
	return s.loadReportDataset(ctx, "industry", topic, start, end)
}

func (s *Store) loadReportDataset(ctx context.Context, reportType, topic string, start, end time.Time) (*ReportDataset, error) {
	if end.Before(start) {
		return nil, ErrConflict
	}
	topic = strings.TrimSpace(topic)
	where := `e.last_seen_at >= $1 AND e.last_seen_at < $2`
	args := []any{start, end}
	if topic != "" {
		if containsCJK(topic) {
			// Chinese has no whitespace word boundaries; substring matching is
			// the practical MVP behaviour and is disclosed in the report.
			where += ` AND (strpos(lower(e.title), lower($3)) > 0
			          OR strpos(lower(COALESCE(e.summary,'')), lower($3)) > 0
			          OR strpos(lower(e.keywords::text), lower($3)) > 0
			          OR strpos(lower(COALESCE(e.category,'')), lower($3)) > 0
			          OR strpos(lower(COALESCE(e.region,'')), lower($3)) > 0)`
			args = append(args, topic)
		} else {
			// ASCII topics use explicit token boundaries so "AI" does not
			// match "said" or "training", while "AI芯片" still matches.
			where += ` AND (e.title ~* $3
			          OR COALESCE(e.summary,'') ~* $3
			          OR e.keywords::text ~* $3
			          OR COALESCE(e.category,'') ~* $3
			          OR COALESCE(e.region,'') ~* $3)`
			args = append(args, `(^|[^a-zA-Z0-9_])`+regexp.QuoteMeta(topic)+`([^a-zA-Z0-9_]|$)`)

		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+eventCols+` FROM events e
		WHERE `+where+`
		ORDER BY COALESCE(e.hot_score, 0) DESC, e.last_seen_at DESC
		LIMIT 30`, args...)
	if err != nil {
		return nil, err
	}
	var events []domain.Event
	var ids []uuid.UUID
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		events = append(events, *ev)
		ids = append(ids, ev.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var totalEvents int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM events e WHERE `+where, args...).Scan(&totalEvents); err != nil {
		return nil, err
	}

	evByID := map[uuid.UUID][]domain.Evidence{}
	if len(ids) > 0 {
		rows, err = s.pool.Query(ctx, `
			SELECT ev.id, ev.event_id, ev.source_item_id, ev.claim, ev.evidence_type,
			       ev.source_independence_group, ev.confidence, ev.created_at,
			       si.title, si.url, s.code
			FROM event_evidence ev
			LEFT JOIN source_items si ON si.id=ev.source_item_id
			LEFT JOIN sources s ON s.id=si.source_id
			WHERE ev.event_id = ANY($1)
			ORDER BY ev.created_at ASC`, ids)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var ev domain.Evidence
			var itemTitle, itemURL, sourceCode *string
			if err := rows.Scan(&ev.ID, &ev.EventID, &ev.SourceItemID, &ev.Claim,
				&ev.EvidenceType, &ev.SourceIndependenceGroup, &ev.Confidence, &ev.CreatedAt,
				&itemTitle, &itemURL, &sourceCode); err != nil {
				rows.Close()
				return nil, err
			}
			if itemURL != nil || sourceCode != nil {
				item := &domain.SourceItem{URL: itemURL}
				if itemTitle != nil {
					item.Title = *itemTitle
				}
				if sourceCode != nil {
					item.SourceCode = *sourceCode
					item.Platform = *sourceCode
				}
				ev.Item = item
			}
			evByID[ev.EventID] = append(evByID[ev.EventID], ev)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	var opps []domain.Opportunity
	if topic != "" {
		opps, err = s.listOpportunitiesForEvents(ctx, ids, 30)
	} else {
		opps, err = s.ListOpportunitiesForPeriod(ctx, start, end, 30)
	}
	if err != nil {
		return nil, err
	}
	sources, err := s.SourceHealth(ctx)
	if err != nil {
		return nil, err
	}
	itemsBySource, err := s.ItemsCollectedBySource(ctx, start, end)
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, src := range sources {
		if src.Enabled && src.AuthorizationStatus == "approved" && itemsBySource[src.Code] == 0 {
			missing = append(missing, src.Code)
		}
	}
	return &ReportDataset{
		ReportType: reportType, Topic: topic, PeriodStart: start, PeriodEnd: end,
		TotalEvents: totalEvents,
		Events:      events, Evidence: evByID, Opportunities: opps,
		Sources: sources, ItemsBySource: itemsBySource, MissingSources: missing,
	}, nil
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// listOpportunitiesForEvents returns hypotheses attached to the events that
// passed the industry topic filter.
func (s *Store) listOpportunitiesForEvents(ctx context.Context, eventIDs []uuid.UUID, limit int) ([]domain.Opportunity, error) {
	if len(eventIDs) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+opportunityCols+` FROM opportunities o
		WHERE o.event_id = ANY($1)
		ORDER BY o.total_score DESC NULLS LAST LIMIT $2`, eventIDs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOpportunities(rows)
}

// ListOpportunitiesForPeriod returns opportunities created in a period.
func (s *Store) ListOpportunitiesForPeriod(ctx context.Context, start, end time.Time, limit int) ([]domain.Opportunity, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+opportunityCols+` FROM opportunities o
		WHERE o.created_at >= $1 AND o.created_at < $2
		ORDER BY o.total_score DESC NULLS LAST LIMIT $3`, start, end, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOpportunities(rows)
}

// ItemsCollectedBySource counts items collected per source in a period.
func (s *Store) ItemsCollectedBySource(ctx context.Context, start, end time.Time) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.code, count(*)::int FROM source_items si
		JOIN sources s ON s.id=si.source_id
		WHERE si.collected_at >= $1 AND si.collected_at < $2
		GROUP BY s.code`, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var code string
		var n int
		if err := rows.Scan(&code, &n); err != nil {
			return nil, err
		}
		out[code] = n
	}
	return out, rows.Err()
}

// UpsertReport creates or replaces a report identified by
// (type, period_start, topic). Daily/weekly reports have a NULL topic; industry
// reports are unique per topic and period.
func (s *Store) UpsertReport(ctx context.Context, r domain.Report) (*domain.Report, error) {
	q := `
		INSERT INTO reports(report_type, topic, title, period_start, period_end, content_markdown,
		                    model_name, model_version, prompt_version, coverage)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`
	if r.Topic == nil {
		q += `
		ON CONFLICT (report_type, period_start)
		  WHERE period_start IS NOT NULL AND topic IS NULL DO UPDATE SET
		  title=EXCLUDED.title, period_end=EXCLUDED.period_end,
		  content_markdown=EXCLUDED.content_markdown, model_name=EXCLUDED.model_name,
		  model_version=EXCLUDED.model_version, prompt_version=EXCLUDED.prompt_version,
		  coverage=EXCLUDED.coverage, created_at=now()`
	} else {
		q += `
		ON CONFLICT (report_type, period_start, topic)
		  WHERE period_start IS NOT NULL AND topic IS NOT NULL DO UPDATE SET
		  title=EXCLUDED.title, period_end=EXCLUDED.period_end,
		  content_markdown=EXCLUDED.content_markdown, model_name=EXCLUDED.model_name,
		  model_version=EXCLUDED.model_version, prompt_version=EXCLUDED.prompt_version,
		  coverage=EXCLUDED.coverage, created_at=now()`
	}
	q += `
		RETURNING id, report_type, topic, title, period_start, period_end, content_markdown,
		          model_name, model_version, prompt_version, coverage, created_at`
	row := s.pool.QueryRow(ctx, q,
		r.ReportType, r.Topic, r.Title, r.PeriodStart, r.PeriodEnd, r.ContentMarkdown,
		r.ModelName, r.ModelVersion, r.PromptVersion, string(r.Coverage))
	var out domain.Report
	var coverage []byte
	err := row.Scan(&out.ID, &out.ReportType, &out.Topic, &out.Title, &out.PeriodStart, &out.PeriodEnd,
		&out.ContentMarkdown, &out.ModelName, &out.ModelVersion, &out.PromptVersion,
		&coverage, &out.CreatedAt)
	if err != nil {
		return nil, err
	}
	out.Coverage = json.RawMessage(coverage)
	return &out, nil
}

// ListReports returns recent reports.
func (s *Store) ListReports(ctx context.Context, reportType string, limit int) ([]domain.Report, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, report_type, topic, title, period_start, period_end, content_markdown,
		       model_name, model_version, prompt_version, coverage, created_at
		FROM reports WHERE ($1='' OR report_type=$1)
		ORDER BY created_at DESC LIMIT $2`, reportType, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Report
	for rows.Next() {
		var r domain.Report
		var cov []byte
		if err := rows.Scan(&r.ID, &r.ReportType, &r.Topic, &r.Title, &r.PeriodStart, &r.PeriodEnd,
			&r.ContentMarkdown, &r.ModelName, &r.ModelVersion, &r.PromptVersion,
			&cov, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Coverage = json.RawMessage(cov)
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetReport loads one report.
func (s *Store) GetReport(ctx context.Context, id uuid.UUID) (*domain.Report, error) {
	var r domain.Report
	var cov []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, report_type, topic, title, period_start, period_end, content_markdown,
		       model_name, model_version, prompt_version, coverage, created_at
		FROM reports WHERE id=$1`, id).Scan(&r.ID, &r.ReportType, &r.Topic, &r.Title, &r.PeriodStart,
		&r.PeriodEnd, &r.ContentMarkdown, &r.ModelName, &r.ModelVersion,
		&r.PromptVersion, &cov, &r.CreatedAt)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Coverage = json.RawMessage(cov)
	return &r, nil
}

// HasReportForPeriod reports whether an identical report already exists.
// topic is empty for daily/weekly/opportunity briefs.
func (s *Store) HasReportForPeriod(ctx context.Context, reportType, topic string, start time.Time) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
		  SELECT 1 FROM reports
		  WHERE report_type=$1 AND period_start=$2
		    AND topic IS NOT DISTINCT FROM NULLIF($3,'')
		)`, reportType, start, strings.TrimSpace(topic)).Scan(&exists)
	return exists, err
}

// Job is a claimed unit of work.
type Job struct {
	ID          uuid.UUID
	Kind        string
	SourceID    *uuid.UUID
	EventID     *uuid.UUID
	Attempts    int
	MaxAttempts int
	Payload     json.RawMessage
}

// EnqueueJob inserts a job unless an equivalent active job exists.
func (s *Store) EnqueueJob(ctx context.Context, kind string, sourceID, eventID *uuid.UUID, runAt time.Time, payload any) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO jobs(kind, source_id, event_id, run_at, payload)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`,
		kind, sourceID, eventID, runAt, string(jsonBytes(payload)))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// EnsureSourceJob enqueues one collection job and schedules the next run at nextRunAt.
func (s *Store) EnsureSourceJob(ctx context.Context, sourceID uuid.UUID, nextRunAt time.Time, maxAttempts int) (bool, error) {
	if maxAttempts < 1 {
		maxAttempts = 3
	}
	var inserted bool
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var jobID uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO jobs(kind, source_id, max_attempts) VALUES('collect_source',$1,$2)
			ON CONFLICT DO NOTHING RETURNING id`, sourceID, maxAttempts).Scan(&jobID)
		created := err == nil
		if err != nil && !isNoRows(err) {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE sources SET next_run_at=$2 WHERE id=$1`,
			sourceID, nextRunAt.UTC())
		if err != nil {
			return err
		}
		inserted = created
		return nil
	})
	return inserted, err
}

// EnsureRecurringJob inserts a recurring job if one is not active and the last
// one is older than interval.
func (s *Store) EnsureRecurringJob(ctx context.Context, kind string, interval time.Duration, payload any) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO jobs(kind, payload)
		SELECT $1, $2
		WHERE NOT EXISTS (
		  SELECT 1 FROM jobs
		  WHERE kind=$1 AND (status IN ('pending','running') OR created_at > now() - make_interval(secs => $3))
		)
		ON CONFLICT DO NOTHING`, kind, string(jsonBytes(payload)), int(interval.Seconds()))
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// EnsureReportJob enqueues a report generation job once per period and topic.
func (s *Store) EnsureReportJob(ctx context.Context, reportType, topic string, start, end time.Time, force bool) (bool, error) {
	topic = strings.TrimSpace(topic)
	payload := map[string]any{
		"report_type":  reportType,
		"period_start": start.UTC().Format(time.RFC3339),
		"period_end":   end.UTC().Format(time.RFC3339),
	}
	if topic != "" {
		payload["topic"] = topic
	}
	if force {
		payload["force"] = true
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO jobs(kind, payload)
		SELECT 'generate_report', $1
		WHERE NOT EXISTS (
		  SELECT 1 FROM jobs WHERE kind='generate_report'
		    AND status IN ('pending','running')
		    AND payload->>'period_start' = $2
		    AND COALESCE(payload->>'topic','') = $3
		)
		ON CONFLICT DO NOTHING`, string(jsonBytes(payload)), start.UTC().Format(time.RFC3339), topic)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ClaimJob atomically takes the next due job.
func (s *Store) ClaimJob(ctx context.Context) (*Job, error) {
	var j Job
	err := s.pool.QueryRow(ctx, `
		UPDATE jobs SET status='running', attempts=attempts+1, locked_at=now(), updated_at=now()
		WHERE id=(
		  SELECT id FROM jobs WHERE status='pending' AND run_at <= now()
		  ORDER BY run_at ASC LIMIT 1 FOR UPDATE SKIP LOCKED
		)
		RETURNING id, kind, source_id, event_id, attempts, max_attempts, payload`).
		Scan(&j.ID, &j.Kind, &j.SourceID, &j.EventID, &j.Attempts, &j.MaxAttempts, &j.Payload)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// CompleteJob marks a job successful.
func (s *Store) CompleteJob(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE jobs SET status='success', finished_at=now(), last_error=NULL, updated_at=now()
		WHERE id=$1`, id)
	return err
}

// FailJob retries with backoff until max_attempts, then marks it failed.
func (s *Store) FailJob(ctx context.Context, id uuid.UUID, attempts, maxAttempts int, msg string, retryAfter time.Duration) error {
	if retryAfter <= 0 {
		retryAfter = time.Minute
	}
	if attempts >= maxAttempts {
		_, err := s.pool.Exec(ctx, `
			UPDATE jobs SET status='failed', finished_at=now(), last_error=$2, updated_at=now()
			WHERE id=$1`, id, msg)
		return err
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE jobs SET status='pending', run_at=now() + make_interval(secs => $2),
		  last_error=$3, updated_at=now() WHERE id=$1`, id, int(retryAfter.Seconds()), msg)
	return err
}

// CleanupRetention removes expired operational data. Source items that are
// still linked to events are kept so evidence and event history remain
// traceable; an operator can explicitly delete a source's data through the SQL
// procedure documented in the README.
func (s *Store) CleanupRetention(ctx context.Context, now time.Time) (map[string]int64, error) {
	out := map[string]int64{}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		steps := []struct {
			name string
			sql  string
		}{
			{"item_metrics", `DELETE FROM item_metrics WHERE captured_at < $1::timestamptz - interval '180 days'`},
			{"source_runs", `DELETE FROM source_runs WHERE started_at < $1::timestamptz - interval '90 days'`},
			{"jobs", `DELETE FROM jobs WHERE status IN ('success','failed') AND finished_at < $1::timestamptz - interval '30 days'`},
			{"source_items", `
				DELETE FROM source_items si USING sources s
				WHERE si.source_id = s.id
				  AND s.retention_days IS NOT NULL
				  AND si.collected_at < $1::timestamptz - make_interval(days => s.retention_days)
				  AND NOT EXISTS (SELECT 1 FROM event_items ei WHERE ei.source_item_id = si.id)`},
		}
		for _, step := range steps {
			tag, err := tx.Exec(ctx, step.sql, now)
			if err != nil {
				return err
			}
			out[step.name] = tag.RowsAffected()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RecoverStaleJobs re-queues jobs whose worker died.
func (s *Store) RecoverStaleJobs(ctx context.Context, olderThan time.Duration) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE jobs SET status=CASE WHEN attempts >= max_attempts THEN 'failed' ELSE 'pending' END,
		  run_at=now(), updated_at=now(), last_error='worker timeout'
		WHERE status='running' AND locked_at < now() - make_interval(secs => $1)`,
		int(olderThan.Seconds()))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
