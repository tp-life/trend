package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tping/trendradar/internal/domain"
)

const sourceCols = `id, code, name, access_method, terms_url, authorization_status,
	automated_access_allowed, storage_allowed, commercial_use_allowed,
	redistribution_allowed, attribution_required, retention_days, rate_limit_policy,
	enabled, schedule_seconds, config, cursor, next_run_at, last_attempt_at,
	last_success_at, consecutive_failures, last_health_status, last_error,
	reviewed_at, reviewer_notes, created_at, updated_at`

func scanSource(row interface{ Scan(...any) error }) (*domain.Source, error) {
	var s domain.Source
	var config, cursor []byte
	err := row.Scan(
		&s.ID, &s.Code, &s.Name, &s.AccessMethod, &s.TermsURL, &s.AuthorizationStatus,
		&s.AutomatedAccessAllowed, &s.StorageAllowed, &s.CommercialUseAllowed,
		&s.RedistributionAllowed, &s.AttributionRequired, &s.RetentionDays, &s.RateLimitPolicy,
		&s.Enabled, &s.ScheduleSeconds, &config, &cursor, &s.NextRunAt, &s.LastAttemptAt,
		&s.LastSuccessAt, &s.ConsecutiveFailures, &s.LastHealthStatus, &s.LastError,
		&s.ReviewedAt, &s.ReviewerNotes, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if len(config) == 0 {
		config = []byte("{}")
	}
	s.Config = json.RawMessage(config)
	if len(cursor) == 0 {
		cursor = []byte("{}")
	}
	s.Cursor = json.RawMessage(cursor)
	return &s, nil
}

// ListSources returns all registered sources.
func (s *Store) ListSources(ctx context.Context) ([]domain.Source, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+sourceCols+` FROM sources ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Source
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *src)
	}
	return out, rows.Err()
}

// GetSourceByCode loads one source.
func (s *Store) GetSourceByCode(ctx context.Context, code string) (*domain.Source, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+sourceCols+` FROM sources WHERE code=$1`, code)
	src, err := scanSource(row)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return src, err
}

// GetSourceByID loads one source by id.
func (s *Store) GetSourceByID(ctx context.Context, id uuid.UUID) (*domain.Source, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+sourceCols+` FROM sources WHERE id=$1`, id)
	src, err := scanSource(row)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return src, err
}

// DueSources returns sources that are authorized and ready to collect.
func (s *Store) DueSources(ctx context.Context, now time.Time, limit int) ([]domain.Source, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+sourceCols+` FROM sources
		WHERE enabled
		  AND authorization_status = 'approved'
		  AND automated_access_allowed IS TRUE
		  AND storage_allowed IS TRUE
		  AND (next_run_at IS NULL OR next_run_at <= $1)
		  AND consecutive_failures < 10
		ORDER BY COALESCE(next_run_at, to_timestamp(0)) ASC
		LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Source
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *src)
	}
	return out, rows.Err()
}

// SourceAuthorizationPatch contains nullable updates. nil leaves a field
// unchanged.
type SourceAuthorizationPatch struct {
	AuthorizationStatus    *string
	Enabled                *bool
	AutomatedAccessAllowed *bool
	StorageAllowed         *bool
	CommercialUseAllowed   *bool
	RedistributionAllowed  *bool
	AttributionRequired    *bool
	RetentionDays          *int
	RateLimitPolicy        *string
	ScheduleSeconds        *int
	Config                 json.RawMessage
	ReviewerNotes          *string
	TermsURL               *string
	Actor                  string
	Reason                 string
}

// UpdateSourceAuthorization applies an operator decision and writes an audit
// record. Enabling a source requires authorization_status to be approved after
// the patch, and requires automated access and storage to be explicitly true.
func (s *Store) UpdateSourceAuthorization(ctx context.Context, code string, p SourceAuthorizationPatch) (*domain.Source, error) {
	if p.Actor == "" {
		p.Actor = "operator"
	}
	var out *domain.Source
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		cur, err := scanSource(tx.QueryRow(ctx, `SELECT `+sourceCols+` FROM sources WHERE code=$1 FOR UPDATE`, code))
		if isNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		status := cur.AuthorizationStatus
		if p.AuthorizationStatus != nil {
			status = *p.AuthorizationStatus
		}
		enabled := cur.Enabled
		if p.Enabled != nil {
			enabled = *p.Enabled
		}
		automated := cur.AutomatedAccessAllowed
		if p.AutomatedAccessAllowed != nil {
			automated = p.AutomatedAccessAllowed
		}
		storage := cur.StorageAllowed
		if p.StorageAllowed != nil {
			storage = p.StorageAllowed
		}
		if enabled {
			if status != "approved" {
				return fmt.Errorf("%w: source must be approved before it can be enabled", ErrConflict)
			}
			if automated == nil || !*automated {
				return fmt.Errorf("%w: automated_access_allowed must be true to enable a source", ErrConflict)
			}
			if storage == nil || !*storage {
				return fmt.Errorf("%w: storage_allowed must be true to enable a source", ErrConflict)
			}
		}
		row := tx.QueryRow(ctx, `
			UPDATE sources SET
			  authorization_status = COALESCE($2, authorization_status),
			  enabled = COALESCE($3, enabled),
			  automated_access_allowed = COALESCE($4, automated_access_allowed),
			  storage_allowed = COALESCE($5, storage_allowed),
			  commercial_use_allowed = COALESCE($6, commercial_use_allowed),
			  redistribution_allowed = COALESCE($7, redistribution_allowed),
			  attribution_required = COALESCE($8, attribution_required),
			  retention_days = CASE WHEN $9 = 0 THEN NULL ELSE COALESCE($9, retention_days) END,
			  rate_limit_policy = COALESCE($10, rate_limit_policy),
			  schedule_seconds = COALESCE($11, schedule_seconds),
			  config = COALESCE($12, config),
			  reviewer_notes = COALESCE($13, reviewer_notes),
			  terms_url = COALESCE($14, terms_url),
			  reviewed_at = CASE WHEN $2 IS NOT NULL THEN now() ELSE reviewed_at END,
			  next_run_at = CASE WHEN $3 IS TRUE THEN NULL ELSE next_run_at END,
			  consecutive_failures = CASE WHEN $3 IS TRUE THEN 0 ELSE consecutive_failures END,
			  last_error = CASE WHEN $3 IS TRUE THEN NULL ELSE last_error END,
			  updated_at = now()
			WHERE code=$1
			RETURNING `+sourceCols,
			code, p.AuthorizationStatus, p.Enabled, p.AutomatedAccessAllowed, p.StorageAllowed,
			p.CommercialUseAllowed, p.RedistributionAllowed, p.AttributionRequired,
			p.RetentionDays, p.RateLimitPolicy, p.ScheduleSeconds, nullableJSON(p.Config),
			p.ReviewerNotes, p.TermsURL)
		out, err = scanSource(row)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
			VALUES($1,'source.authorization.update','source',$2,NULLIF($3,''),$4)`,
			p.Actor, code, p.Reason, jsonBytes(map[string]any{
				"authorization_status": out.AuthorizationStatus,
				"enabled":              out.Enabled,
				"automated_access":     out.AutomatedAccessAllowed,
				"storage":              out.StorageAllowed,
				"commercial_use":       out.CommercialUseAllowed,
				"redistribution":       out.RedistributionAllowed,
			}))
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func nullableJSON(v json.RawMessage) any {
	if len(v) == 0 {
		return nil
	}
	return string(v)
}

// EnsureRSSConfig applies operator-provided feed URLs. If autoApprove is true,
// the operator explicitly attests that every configured feed has been reviewed;
// the source is then marked approved and enabled. Without autoApprove the
// source remains in review_required and the worker will not collect it.
func (s *Store) EnsureRSSConfig(ctx context.Context, feeds []string, autoApprove bool, actor string) error {
	if len(feeds) == 0 {
		return nil
	}
	config := string(jsonBytes(map[string]any{"feeds": feeds}))
	return s.withTx(ctx, func(tx pgx.Tx) error {
		cur, err := scanSource(tx.QueryRow(ctx, `SELECT `+sourceCols+` FROM sources WHERE code='rss' FOR UPDATE`))
		if err != nil {
			return err
		}
		if autoApprove && cur.AuthorizationStatus != "approved" {
			_, err := tx.Exec(ctx, `
				UPDATE sources SET config=$1, authorization_status='approved', enabled=true,
				  automated_access_allowed=true, storage_allowed=true,
				  reviewed_at=now(), next_run_at=NULL,
				  reviewer_notes=COALESCE(reviewer_notes,'') || ' Operator approved configured feeds via TRENDRADAR_RSS_AUTO_APPROVE.'
				WHERE code='rss'`, config)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
				VALUES($1,'source.authorization.update','source','rss','operator auto-approved configured RSS feeds',$2)`,
				actor, jsonBytes(map[string]any{"feeds": feeds, "auto_approve": true}))
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE sources SET config=$1, updated_at=now() WHERE code='rss'`, config)
		return err
	})
}

// RecordRunStart creates a running source_run row.
func (s *Store) RecordRunStart(ctx context.Context, sourceID uuid.UUID, cursorBefore json.RawMessage) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `
		INSERT INTO source_runs(source_id, status, cursor_before)
		VALUES($1,'running',$2) RETURNING id`, sourceID, nullableJSON(cursorBefore)).Scan(&id)
	return id, err
}

// RunFinish describes the outcome of one collection run.
type RunFinish struct {
	Status       string
	Fetched      int
	Inserted     int
	Updated      int
	Errors       int
	LatencyMS    int64
	ErrorCode    string
	ErrorMessage string
	CursorAfter  json.RawMessage
}

// FinishRun updates the run and the source's health/cursor state atomically.
func (s *Store) FinishRun(ctx context.Context, runID, sourceID uuid.UUID, f RunFinish, nextRunAt time.Time, healthStatus string) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE source_runs SET status=$2, finished_at=now(), fetched_count=$3,
			  inserted_count=$4, updated_count=$5, error_count=$6, latency_ms=$7,
			  error_code=NULLIF($8,''), error_message=NULLIF($9,''), cursor_after=$10
			WHERE id=$1`,
			runID, f.Status, f.Fetched, f.Inserted, f.Updated, f.Errors, f.LatencyMS,
			f.ErrorCode, f.ErrorMessage, nullableJSON(f.CursorAfter))
		if err != nil {
			return err
		}
		// A failed collection must never be interpreted as zero activity: the
		// source cursor is only advanced on success/partial outcomes.
		advanced := f.Status == "success" || f.Status == "partial"
		failures := 0
		if f.Status == "failed" || f.Status == "partial" {
			failures = 1
		}
		_, err = tx.Exec(ctx, `
			UPDATE sources SET
			  last_attempt_at=now(),
			  last_success_at=CASE WHEN $2 IN ('success','partial') THEN now() ELSE last_success_at END,
			  cursor=CASE WHEN $3 THEN COALESCE($4, cursor) ELSE cursor END,
			  consecutive_failures=CASE WHEN $5 = 0 THEN 0 ELSE consecutive_failures + 1 END,
			  last_health_status=$6,
			  last_error=CASE WHEN $7='' THEN NULL ELSE $7 END,
			  next_run_at=$8
			WHERE id=$1`,
			sourceID, f.Status, advanced, nullableJSON(f.CursorAfter), failures,
			healthStatus, f.ErrorMessage, nextRunAt)
		return err
	})
}

// SourceHealth returns operational stats for every source.
func (s *Store) SourceHealth(ctx context.Context) ([]domain.SourceHealth, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.code, s.name, s.enabled, s.authorization_status, s.last_health_status,
		       s.last_success_at, s.last_attempt_at, s.consecutive_failures,
		       COALESCE(st.runs,0), COALESCE(st.successes,0), st.median_latency,
		       st.avg_items, s.last_error, s.schedule_seconds, s.terms_url,
		       s.attribution_required, s.redistribution_allowed
		FROM sources s
		LEFT JOIN LATERAL (
		  SELECT count(*)::int AS runs,
		         count(*) FILTER (WHERE status='success')::int AS successes,
		         percentile_cont(0.5) WITHIN GROUP (ORDER BY latency_ms)
		           FILTER (WHERE latency_ms IS NOT NULL) AS median_latency,
		         avg(fetched_count)::float8 AS avg_items
		  FROM source_runs r
		  WHERE r.source_id=s.id AND r.started_at > now() - interval '24 hours'
		) st ON true
		ORDER BY s.code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SourceHealth
	for rows.Next() {
		var h domain.SourceHealth
		var runs, successes int
		var median, avgItems *float64
		if err := rows.Scan(&h.SourceID, &h.Code, &h.Name, &h.Enabled, &h.AuthorizationStatus,
			&h.LastHealthStatus, &h.LastSuccessAt, &h.LastAttemptAt, &h.ConsecutiveFailures,
			&runs, &successes, &median, &avgItems, &h.LastError, &h.ScheduleSeconds,
			&h.TermsURL, &h.AttributionRequired, &h.RedistributionAllowed); err != nil {
			return nil, err
		}
		h.Runs24h = runs
		if runs > 0 {
			rate := float64(successes) / float64(runs)
			h.SuccessRate24h = &rate
		}
		h.MedianLatencyMS = median
		h.ItemsPerRun = avgItems
		out = append(out, h)
	}
	return out, rows.Err()
}

// ListRuns returns recent collection runs for a source code.
func (s *Store) ListRuns(ctx context.Context, code string, limit int) ([]domain.SourceRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.source_id, r.status, r.started_at, r.finished_at, r.fetched_count,
		       r.inserted_count, r.updated_count, r.error_count, r.latency_ms,
		       r.error_code, r.error_message, r.cursor_before, r.cursor_after
		FROM source_runs r JOIN sources s ON s.id=r.source_id
		WHERE s.code=$1 ORDER BY r.started_at DESC LIMIT $2`, code, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SourceRun
	for rows.Next() {
		var r domain.SourceRun
		var before, after []byte
		if err := rows.Scan(&r.ID, &r.SourceID, &r.Status, &r.StartedAt, &r.FinishedAt,
			&r.FetchedCount, &r.InsertedCount, &r.UpdatedCount, &r.ErrorCount, &r.LatencyMS,
			&r.ErrorCode, &r.ErrorMessage, &before, &after); err != nil {
			return nil, err
		}
		if len(before) > 0 {
			r.CursorBefore = json.RawMessage(before)
		}
		if len(after) > 0 {
			r.CursorAfter = json.RawMessage(after)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
