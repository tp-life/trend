package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/schedule"
)

const MaskedSecretPlaceholder = "••••••••"

const sourceCols = `id, code, name, access_method, terms_url, authorization_status,
	automated_access_allowed, storage_allowed, commercial_use_allowed,
	redistribution_allowed, attribution_required, retention_days, rate_limit_policy,
	enabled, schedule_seconds, schedule_type, schedule_cron, schedule_times,
	schedule_timezone, active_window_start, active_window_end,
	config, cursor, next_run_at, last_attempt_at,
	last_success_at, consecutive_failures, last_health_status, last_error,
	reviewed_at, reviewer_notes, created_at, updated_at`

func scanSource(row interface{ Scan(...any) error }) (*domain.Source, error) {
	var s domain.Source
	var config, cursor, schedTimes []byte
	err := row.Scan(
		&s.ID, &s.Code, &s.Name, &s.AccessMethod, &s.TermsURL, &s.AuthorizationStatus,
		&s.AutomatedAccessAllowed, &s.StorageAllowed, &s.CommercialUseAllowed,
		&s.RedistributionAllowed, &s.AttributionRequired, &s.RetentionDays, &s.RateLimitPolicy,
		&s.Enabled, &s.ScheduleSeconds, &s.ScheduleType, &s.ScheduleCron, &schedTimes,
		&s.ScheduleTimezone, &s.ActiveWindowStart, &s.ActiveWindowEnd,
		&config, &cursor, &s.NextRunAt, &s.LastAttemptAt,
		&s.LastSuccessAt, &s.ConsecutiveFailures, &s.LastHealthStatus, &s.LastError,
		&s.ReviewedAt, &s.ReviewerNotes, &s.CreatedAt, &s.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if s.ScheduleType == "" {
		s.ScheduleType = schedule.TypeInterval
	}
	if s.ScheduleTimezone == "" {
		s.ScheduleTimezone = schedule.DefaultTimezone
	}
	s.ScheduleTimes = []string{}
	if len(schedTimes) > 0 {
		_ = json.Unmarshal(schedTimes, &s.ScheduleTimes)
		if s.ScheduleTimes == nil {
			s.ScheduleTimes = []string{}
		}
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
	Name                   *string
	AccessMethod           *string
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
	ScheduleType           *string
	ScheduleCron           *string
	ScheduleTimes          *[]string
	ScheduleTimezone       *string
	ActiveWindowStart      *string
	ActiveWindowEnd        *string
	Config                 json.RawMessage
	ReviewerNotes          *string
	TermsURL               *string
	Actor                  string
	Reason                 string
}

// ScheduleSpecFor extracts a schedule.Spec from a domain.Source.
func ScheduleSpecFor(src domain.Source) schedule.Spec {
	var cronExpr, winStart, winEnd string
	if src.ScheduleCron != nil {
		cronExpr = *src.ScheduleCron
	}
	if src.ActiveWindowStart != nil {
		winStart = *src.ActiveWindowStart
	}
	if src.ActiveWindowEnd != nil {
		winEnd = *src.ActiveWindowEnd
	}
	return schedule.Spec{
		Type:            src.ScheduleType,
		IntervalSeconds: src.ScheduleSeconds,
		CronExpr:        cronExpr,
		DailyTimes:      src.ScheduleTimes,
		Timezone:        src.ScheduleTimezone,
		WindowStart:     winStart,
		WindowEnd:       winEnd,
	}.Normalize()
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

		// Merge and validate schedule fields.
		spec := ScheduleSpecFor(*cur)
		scheduleChanged := false
		if p.ScheduleSeconds != nil {
			spec.IntervalSeconds = *p.ScheduleSeconds
			scheduleChanged = true
		}
		if p.ScheduleType != nil {
			spec.Type = *p.ScheduleType
			scheduleChanged = true
		}
		if p.ScheduleCron != nil {
			spec.CronExpr = *p.ScheduleCron
			scheduleChanged = true
		}
		if p.ScheduleTimes != nil {
			spec.DailyTimes = *p.ScheduleTimes
			scheduleChanged = true
		}
		if p.ScheduleTimezone != nil {
			spec.Timezone = *p.ScheduleTimezone
			scheduleChanged = true
		}
		if p.ActiveWindowStart != nil {
			spec.WindowStart = *p.ActiveWindowStart
			scheduleChanged = true
		}
		if p.ActiveWindowEnd != nil {
			spec.WindowEnd = *p.ActiveWindowEnd
			scheduleChanged = true
		}
		spec = spec.Normalize()
		if scheduleChanged {
			if err := spec.Validate(); err != nil {
				return fmt.Errorf("%w: %v", ErrConflict, err)
			}
		}

		nextRunAt := cur.NextRunAt
		if p.Enabled != nil && *p.Enabled && !cur.Enabled {
			// Freshly enabled: run as soon as possible.
			nextRunAt = nil
		} else if scheduleChanged {
			if next, err := spec.NextRun(time.Now().UTC()); err == nil {
				nextRunAt = &next
			}
		}

		timesJSON := jsonBytes(spec.DailyTimes)
		if len(spec.DailyTimes) == 0 {
			timesJSON = []byte("[]")
		}
		mergedCfg := mergeProtectedSourceConfig(cur.Config, p.Config)

		row := tx.QueryRow(ctx, `
			UPDATE sources SET
			  name = COALESCE($2, name),
			  access_method = COALESCE($3, access_method),
			  authorization_status = COALESCE($4, authorization_status),
			  enabled = COALESCE($5, enabled),
			  automated_access_allowed = COALESCE($6, automated_access_allowed),
			  storage_allowed = COALESCE($7, storage_allowed),
			  commercial_use_allowed = COALESCE($8, commercial_use_allowed),
			  redistribution_allowed = COALESCE($9, redistribution_allowed),
			  attribution_required = COALESCE($10, attribution_required),
			  retention_days = CASE WHEN $11 = 0 THEN NULL ELSE COALESCE($11, retention_days) END,
			  rate_limit_policy = COALESCE($12, rate_limit_policy),
			  schedule_seconds = $13,
			  schedule_type = $14,
			  schedule_cron = NULLIF($15, ''),
			  schedule_times = $16::jsonb,
			  schedule_timezone = $17,
			  active_window_start = NULLIF($18, ''),
			  active_window_end = NULLIF($19, ''),
			  config = COALESCE($20, config),
			  reviewer_notes = COALESCE($21, reviewer_notes),
			  terms_url = COALESCE($22, terms_url),
			  reviewed_at = CASE WHEN $4 IS NOT NULL THEN now() ELSE reviewed_at END,
			  next_run_at = $23,
			  consecutive_failures = CASE WHEN $5 IS TRUE THEN 0 ELSE consecutive_failures END,
			  last_error = CASE WHEN $5 IS TRUE THEN NULL ELSE last_error END,
			  updated_at = now()
			WHERE code=$1
			RETURNING `+sourceCols,
			code, p.Name, p.AccessMethod, p.AuthorizationStatus, p.Enabled, p.AutomatedAccessAllowed, p.StorageAllowed,
			p.CommercialUseAllowed, p.RedistributionAllowed, p.AttributionRequired,
			p.RetentionDays, p.RateLimitPolicy,
			spec.IntervalSeconds, spec.Type, spec.CronExpr, string(timesJSON),
			spec.Timezone, spec.WindowStart, spec.WindowEnd,
			nullableJSON(mergedCfg), p.ReviewerNotes, p.TermsURL, nextRunAt)
		out, err = scanSource(row)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
			VALUES($1,'source.authorization.update','source',$2,NULLIF($3,''),$4)`,
			p.Actor, code, p.Reason, jsonBytes(map[string]any{
				"access_method":        out.AccessMethod,
				"authorization_status": out.AuthorizationStatus,
				"enabled":              out.Enabled,
				"schedule_type":        out.ScheduleType,
				"schedule_seconds":     out.ScheduleSeconds,
				"schedule_cron":        out.ScheduleCron,
				"schedule_times":       out.ScheduleTimes,
				"schedule_timezone":    out.ScheduleTimezone,
				"active_window_start":  out.ActiveWindowStart,
				"active_window_end":    out.ActiveWindowEnd,
			}))
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CreateSourceParams describes a new custom source registered via the admin API.
type CreateSourceParams struct {
	Code                   string
	Name                   string
	AccessMethod           string
	TermsURL               *string
	AuthorizationStatus    string
	Enabled                bool
	AutomatedAccessAllowed *bool
	StorageAllowed         *bool
	Schedule               schedule.Spec
	Config                 json.RawMessage
	ReviewerNotes          *string
	Actor                  string
	Reason                 string
}

// CreateSource inserts a new custom source and records an audit entry.
func (s *Store) CreateSource(ctx context.Context, p CreateSourceParams) (*domain.Source, error) {
	if p.Actor == "" {
		p.Actor = "operator"
	}
	spec := p.Schedule.Normalize()
	if spec.IntervalSeconds < 60 {
		spec.IntervalSeconds = 1800
	}
	if err := spec.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	if p.Enabled {
		if p.AuthorizationStatus != "approved" {
			return nil, fmt.Errorf("%w: source must be approved before it can be enabled", ErrConflict)
		}
		if p.AutomatedAccessAllowed == nil || !*p.AutomatedAccessAllowed || p.StorageAllowed == nil || !*p.StorageAllowed {
			return nil, fmt.Errorf("%w: automated_access_allowed and storage_allowed must be true to enable", ErrConflict)
		}
	}
	timesJSON := jsonBytes(spec.DailyTimes)
	if len(spec.DailyTimes) == 0 {
		timesJSON = []byte("[]")
	}
	cfgJSON := p.Config
	if len(cfgJSON) == 0 {
		cfgJSON = json.RawMessage(`{}`)
	}

	var out *domain.Source
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sources WHERE code=$1)`, p.Code).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("%w: source code %q already exists", ErrConflict, p.Code)
		}
		row := tx.QueryRow(ctx, `
			INSERT INTO sources (
			  code, name, access_method, terms_url, authorization_status,
			  automated_access_allowed, storage_allowed, attribution_required,
			  enabled, schedule_seconds, schedule_type, schedule_cron, schedule_times,
			  schedule_timezone, active_window_start, active_window_end,
			  config, reviewer_notes, reviewed_at
			) VALUES (
			  $1, $2, $3, $4, $5,
			  $6, $7, true,
			  $8, $9, $10, NULLIF($11,''), $12::jsonb,
			  $13, NULLIF($14,''), NULLIF($15,''),
			  $16::jsonb, $17, CASE WHEN $5='approved' THEN now() ELSE NULL END
			) RETURNING `+sourceCols,
			p.Code, p.Name, p.AccessMethod, p.TermsURL, p.AuthorizationStatus,
			p.AutomatedAccessAllowed, p.StorageAllowed,
			p.Enabled, spec.IntervalSeconds, spec.Type, spec.CronExpr, string(timesJSON),
			spec.Timezone, spec.WindowStart, spec.WindowEnd,
			string(cfgJSON), p.ReviewerNotes)
		var err error
		out, err = scanSource(row)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
			VALUES($1,'source.create','source',$2,NULLIF($3,''),$4)`,
			p.Actor, p.Code, p.Reason, jsonBytes(map[string]any{
				"name":          out.Name,
				"access_method": out.AccessMethod,
				"enabled":       out.Enabled,
				"schedule_type": out.ScheduleType,
			}))
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteSource removes a custom source and its operational run history.
func (s *Store) DeleteSource(ctx context.Context, code, actor, reason string) error {
	if actor == "" {
		actor = "operator"
	}
	return s.withTx(ctx, func(tx pgx.Tx) error {
		cur, err := scanSource(tx.QueryRow(ctx, `SELECT `+sourceCols+` FROM sources WHERE code=$1 FOR UPDATE`, code))
		if isNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM jobs WHERE source_id=$1`, cur.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM source_runs WHERE source_id=$1`, cur.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM source_items WHERE source_id=$1`, cur.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sources WHERE id=$1`, cur.ID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
			VALUES($1,'source.delete','source',$2,NULLIF($3,''),$4)`,
			actor, code, reason, jsonBytes(map[string]any{"name": cur.Name, "access_method": cur.AccessMethod}))
		return err
	})
}

// TriggerSourceNow queues an immediate collect_source job for an approved source.
func (s *Store) TriggerSourceNow(ctx context.Context, code, actor string) (bool, error) {
	if actor == "" {
		actor = "operator"
	}
	var created bool
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		cur, err := scanSource(tx.QueryRow(ctx, `SELECT `+sourceCols+` FROM sources WHERE code=$1 FOR UPDATE`, code))
		if isNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !cur.Enabled || cur.AuthorizationStatus != "approved" ||
			cur.AutomatedAccessAllowed == nil || !*cur.AutomatedAccessAllowed ||
			cur.StorageAllowed == nil || !*cur.StorageAllowed {
			return fmt.Errorf("%w: 请先批准并启用该数据源后再触发立即采集", ErrConflict)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE sources SET consecutive_failures=0, last_error=NULL, updated_at=now() WHERE id=$1`, cur.ID); err != nil {
			return err
		}
		var jobID uuid.UUID
		err = tx.QueryRow(ctx, `
			INSERT INTO jobs(kind, source_id, run_at) VALUES('collect_source', $1, now())
			ON CONFLICT DO NOTHING RETURNING id`, cur.ID).Scan(&jobID)
		if err != nil && !isNoRows(err) {
			return err
		}
		created = err == nil
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
			VALUES($1,'source.trigger_now','source',$2,'manual trigger via admin API',$3)`,
			actor, code, jsonBytes(map[string]any{"created": created, "access_method": cur.AccessMethod}))
		return err
	})
	return created, err
}

// BatchUpdateSchedule applies one schedule.Spec to matching sources and
// recalculates next_run_at immediately.
func (s *Store) BatchUpdateSchedule(ctx context.Context, scope string, codes []string, spec schedule.Spec, actor, reason string) (int, error) {
	if actor == "" {
		actor = "operator"
	}
	spec = spec.Normalize()
	if err := spec.Validate(); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	next, err := spec.NextRun(time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	timesJSON := jsonBytes(spec.DailyTimes)
	if len(spec.DailyTimes) == 0 {
		timesJSON = []byte("[]")
	}

	var updated int
	err = s.withTx(ctx, func(tx pgx.Tx) error {
		var where string
		args := []any{
			spec.IntervalSeconds, spec.Type, spec.CronExpr, string(timesJSON),
			spec.Timezone, spec.WindowStart, spec.WindowEnd, next,
		}
		switch strings.TrimSpace(scope) {
		case "headless":
			where = `WHERE access_method = 'headless_browser'`
		case "enabled":
			where = `WHERE enabled = true`
		case "all":
			where = ``
		case "codes":
			if len(codes) == 0 {
				return fmt.Errorf("%w: codes must not be empty when scope=codes", ErrConflict)
			}
			where = `WHERE code = ANY($9)`
			args = append(args, codes)
		default:
			return fmt.Errorf("%w: invalid scope %q (expected headless, enabled, all, or codes)", ErrConflict, scope)
		}
		tag, err := tx.Exec(ctx, `
			UPDATE sources SET
			  schedule_seconds = $1,
			  schedule_type = $2,
			  schedule_cron = NULLIF($3, ''),
			  schedule_times = $4::jsonb,
			  schedule_timezone = $5,
			  active_window_start = NULLIF($6, ''),
			  active_window_end = NULLIF($7, ''),
			  next_run_at = $8,
			  updated_at = now()
			`+where, args...)
		if err != nil {
			return err
		}
		updated = int(tag.RowsAffected())
		_, err = tx.Exec(ctx, `
			INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
			VALUES($1,'source.schedule.batch','source',$2,NULLIF($3,''),$4)`,
			actor, scope, reason, jsonBytes(map[string]any{
				"updated_count": updated,
				"schedule":      spec,
				"next_run_at":   next,
			}))
		return err
	})
	return updated, err
}

func nullableJSON(v json.RawMessage) any {
	if len(v) == 0 {
		return nil
	}
	return string(v)
}

// mergeProtectedSourceConfig preserves existing secrets (such as personal
// cookies) when the UI submits MaskedSecretPlaceholder back during an edit.
func mergeProtectedSourceConfig(existing, incoming json.RawMessage) json.RawMessage {
	if len(incoming) == 0 {
		return nil
	}
	var inMap map[string]any
	if err := json.Unmarshal(incoming, &inMap); err != nil || inMap == nil {
		return incoming
	}
	delete(inMap, "has_cookies")

	var exMap map[string]any
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &exMap)
	}
	if ck, ok := inMap["cookies"].(string); ok && ck == MaskedSecretPlaceholder {
		if orig, ok := exMap["cookies"].(string); ok && orig != "" {
			inMap["cookies"] = orig
		} else {
			delete(inMap, "cookies")
		}
	}
	if hdrs, ok := inMap["headers"].(map[string]any); ok {
		exHdrs, _ := exMap["headers"].(map[string]any)
		for k, v := range hdrs {
			if s, ok := v.(string); ok && s == MaskedSecretPlaceholder {
				if orig, ok := exHdrs[k].(string); ok && orig != "" {
					hdrs[k] = orig
				} else {
					delete(hdrs, k)
				}
			}
		}
	}
	out, err := json.Marshal(inMap)
	if err != nil {
		return incoming
	}
	return out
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
		// source cursor is only advanced on success/partial outcomes. Partial runs
		// that actually fetched items reset consecutive_failures so minor feed
		// warnings do not trip the 10-failure circuit breaker.
		advanced := f.Status == "success" || f.Status == "partial"
		failures := 0
		if f.Status == "failed" || (f.Status == "partial" && f.Fetched == 0) {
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
		       st.avg_items, s.last_error, s.schedule_seconds, COALESCE(ev.event_count,0),
		       s.terms_url, s.attribution_required, s.redistribution_allowed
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
		LEFT JOIN LATERAL (
		  SELECT count(DISTINCT ei.event_id)::int AS event_count
		  FROM source_items si
		  JOIN event_items ei ON ei.source_item_id=si.id
		  JOIN events e ON e.id=ei.event_id AND e.status <> 'archived'
		  WHERE si.source_id=s.id
		) ev ON true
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
			&h.EventCount, &h.TermsURL, &h.AttributionRequired, &h.RedistributionAllowed); err != nil {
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
