package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/schedule"
	"github.com/tping/trendradar/internal/store"
)

var validSourceCodeRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,47}$`)

func (s *Server) adminCheck(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "actor": actorFrom(r)})
}

type sourcePatch struct {
	Name                   *string         `json:"name"`
	AccessMethod           *string         `json:"access_method"`
	AuthorizationStatus    *string         `json:"authorization_status"`
	Enabled                *bool           `json:"enabled"`
	AutomatedAccessAllowed *bool           `json:"automated_access_allowed"`
	StorageAllowed         *bool           `json:"storage_allowed"`
	CommercialUseAllowed   *bool           `json:"commercial_use_allowed"`
	RedistributionAllowed  *bool           `json:"redistribution_allowed"`
	AttributionRequired    *bool           `json:"attribution_required"`
	RetentionDays          *int            `json:"retention_days"`
	RateLimitPolicy        *string         `json:"rate_limit_policy"`
	ScheduleSeconds        *int            `json:"schedule_seconds"`
	ScheduleType           *string         `json:"schedule_type"`
	ScheduleCron           *string         `json:"schedule_cron"`
	ScheduleTimes          *[]string       `json:"schedule_times"`
	ScheduleTimezone       *string         `json:"schedule_timezone"`
	ActiveWindowStart      *string         `json:"active_window_start"`
	ActiveWindowEnd        *string         `json:"active_window_end"`
	Config                 json.RawMessage `json:"config"`
	ReviewerNotes          *string         `json:"reviewer_notes"`
	TermsURL               *string         `json:"terms_url"`
	Reason                 string          `json:"reason"`
}

func (s *Server) patchSource(w http.ResponseWriter, r *http.Request) {
	code := chiURLParam(r, "code")
	var body sourcePatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_body", "invalid JSON body")
		return
	}
	if body.AccessMethod != nil {
		switch *body.AccessMethod {
		case "api", "rss", "dataset", "public_web", "headless_browser":
		default:
			writeError(w, r, http.StatusBadRequest, "invalid_access_method", "unknown access_method")
			return
		}
	}
	if body.AuthorizationStatus != nil {
		switch *body.AuthorizationStatus {
		case "approved", "review_required", "restricted", "disabled":
		default:
			writeError(w, r, http.StatusBadRequest, "invalid_status", "unknown authorization_status")
			return
		}
	}
	if body.ScheduleType != nil {
		switch *body.ScheduleType {
		case schedule.TypeInterval, schedule.TypeCron, schedule.TypeDailyTimes:
		default:
			writeError(w, r, http.StatusBadRequest, "invalid_schedule", "schedule_type must be interval, daily_times, or cron")
			return
		}
	}
	if body.ScheduleSeconds != nil && *body.ScheduleSeconds < 60 {
		writeError(w, r, http.StatusBadRequest, "invalid_schedule", "schedule_seconds must be at least 60")
		return
	}
	if len(body.Config) > 0 && !json.Valid(body.Config) {
		writeError(w, r, http.StatusBadRequest, "invalid_config", "config must be valid JSON")
		return
	}
	updated, err := s.store.UpdateSourceAuthorization(r.Context(), code, store.SourceAuthorizationPatch{
		Name: body.Name, AccessMethod: body.AccessMethod,
		AuthorizationStatus: body.AuthorizationStatus, Enabled: body.Enabled,
		AutomatedAccessAllowed: body.AutomatedAccessAllowed, StorageAllowed: body.StorageAllowed,
		CommercialUseAllowed:  body.CommercialUseAllowed,
		RedistributionAllowed: body.RedistributionAllowed,
		AttributionRequired:   body.AttributionRequired, RetentionDays: body.RetentionDays,
		RateLimitPolicy: body.RateLimitPolicy, ScheduleSeconds: body.ScheduleSeconds,
		ScheduleType: body.ScheduleType, ScheduleCron: body.ScheduleCron,
		ScheduleTimes: body.ScheduleTimes, ScheduleTimezone: body.ScheduleTimezone,
		ActiveWindowStart: body.ActiveWindowStart, ActiveWindowEnd: body.ActiveWindowEnd,
		Config: body.Config, ReviewerNotes: body.ReviewerNotes, TermsURL: body.TermsURL,
		Actor: actorFrom(r), Reason: body.Reason,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "source not found")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeError(w, r, http.StatusConflict, "authorization_conflict", err.Error())
		return
	}
	if err != nil {
		s.log.Error("patch source failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to update source")
		return
	}
	updated.Config = redactSourceConfig(updated.Config)
	writeJSON(w, http.StatusOK, updated)
}

type createSourceRequest struct {
	Code                   string          `json:"code"`
	Name                   string          `json:"name"`
	AccessMethod           string          `json:"access_method"`
	TermsURL               *string         `json:"terms_url"`
	AuthorizationStatus    string          `json:"authorization_status"`
	Enabled                bool            `json:"enabled"`
	AutomatedAccessAllowed *bool           `json:"automated_access_allowed"`
	StorageAllowed         *bool           `json:"storage_allowed"`
	ScheduleSeconds        int             `json:"schedule_seconds"`
	ScheduleType           string          `json:"schedule_type"`
	ScheduleCron           string          `json:"schedule_cron"`
	ScheduleTimes          []string        `json:"schedule_times"`
	ScheduleTimezone       string          `json:"schedule_timezone"`
	ActiveWindowStart      string          `json:"active_window_start"`
	ActiveWindowEnd        string          `json:"active_window_end"`
	Config                 json.RawMessage `json:"config"`
	ReviewerNotes          *string         `json:"reviewer_notes"`
	Reason                 string          `json:"reason"`
}

func (s *Server) createSource(w http.ResponseWriter, r *http.Request) {
	var body createSourceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_body", "invalid JSON body")
		return
	}
	body.Code = strings.ToLower(strings.TrimSpace(body.Code))
	body.Name = strings.TrimSpace(body.Name)
	if !validSourceCodeRE.MatchString(body.Code) {
		writeError(w, r, http.StatusBadRequest, "invalid_code", "code 需为 2-48 位小写字母、数字、下划线或连字符")
		return
	}
	if body.Name == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_name", "name must not be empty")
		return
	}
	if body.AccessMethod == "" {
		body.AccessMethod = "headless_browser"
	}
	switch body.AccessMethod {
	case "headless_browser", "rss", "public_web", "api":
	default:
		writeError(w, r, http.StatusBadRequest, "invalid_access_method", "unsupported access_method")
		return
	}
	if body.AuthorizationStatus == "" {
		if body.Enabled {
			body.AuthorizationStatus = "approved"
		} else {
			body.AuthorizationStatus = "review_required"
		}
	}
	if body.Enabled {
		t := true
		if body.AutomatedAccessAllowed == nil {
			body.AutomatedAccessAllowed = &t
		}
		if body.StorageAllowed == nil {
			body.StorageAllowed = &t
		}
	}
	if len(body.Config) > 0 && !json.Valid(body.Config) {
		writeError(w, r, http.StatusBadRequest, "invalid_config", "config must be valid JSON")
		return
	}
	if body.ScheduleSeconds == 0 {
		body.ScheduleSeconds = 1800
	}
	if body.ScheduleTimezone == "" {
		body.ScheduleTimezone = s.cfg.DefaultTimezone
	}
	spec := schedule.Spec{
		Type:            body.ScheduleType,
		IntervalSeconds: body.ScheduleSeconds,
		CronExpr:        body.ScheduleCron,
		DailyTimes:      body.ScheduleTimes,
		Timezone:        body.ScheduleTimezone,
		WindowStart:     body.ActiveWindowStart,
		WindowEnd:       body.ActiveWindowEnd,
	}.Normalize()
	if err := spec.Validate(); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_schedule", err.Error())
		return
	}
	created, err := s.store.CreateSource(r.Context(), store.CreateSourceParams{
		Code:                   body.Code,
		Name:                   body.Name,
		AccessMethod:           body.AccessMethod,
		TermsURL:               body.TermsURL,
		AuthorizationStatus:    body.AuthorizationStatus,
		Enabled:                body.Enabled,
		AutomatedAccessAllowed: body.AutomatedAccessAllowed,
		StorageAllowed:         body.StorageAllowed,
		Schedule:               spec,
		Config:                 body.Config,
		ReviewerNotes:          body.ReviewerNotes,
		Actor:                  actorFrom(r),
		Reason:                 body.Reason,
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, r, http.StatusConflict, "source_conflict", err.Error())
		return
	}
	if err != nil {
		s.log.Error("create source failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to create source")
		return
	}
	created.Config = redactSourceConfig(created.Config)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) deleteSource(w http.ResponseWriter, r *http.Request) {
	code := chiURLParam(r, "code")
	if err := s.store.DeleteSource(r.Context(), code, actorFrom(r), "deleted via web UI"); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "source not found")
			return
		}
		s.log.Error("delete source failed", "code", code, "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to delete source")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "code": code})
}

func (s *Server) triggerSourceRun(w http.ResponseWriter, r *http.Request) {
	code := chiURLParam(r, "code")
	created, err := s.store.TriggerSourceNow(r.Context(), code, actorFrom(r))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "source not found")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeError(w, r, http.StatusConflict, "trigger_conflict", err.Error())
		return
	}
	if err != nil {
		s.log.Error("trigger source run failed", "code", code, "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to enqueue collection run")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":  "queued",
		"created": created,
		"code":    code,
	})
}

type batchScheduleRequest struct {
	Scope             string   `json:"scope"` // headless | enabled | all | codes
	Codes             []string `json:"codes"`
	ScheduleType      string   `json:"schedule_type"`
	ScheduleSeconds   int      `json:"schedule_seconds"`
	ScheduleCron      string   `json:"schedule_cron"`
	ScheduleTimes     []string `json:"schedule_times"`
	ScheduleTimezone  string   `json:"schedule_timezone"`
	ActiveWindowStart string   `json:"active_window_start"`
	ActiveWindowEnd   string   `json:"active_window_end"`
	Reason            string   `json:"reason"`
}

func (s *Server) batchScheduleSources(w http.ResponseWriter, r *http.Request) {
	var body batchScheduleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_body", "invalid JSON body")
		return
	}
	if body.Scope == "" {
		body.Scope = "headless"
	}
	if body.ScheduleSeconds == 0 {
		body.ScheduleSeconds = 1800
	}
	if body.ScheduleTimezone == "" {
		body.ScheduleTimezone = s.cfg.DefaultTimezone
	}
	spec := schedule.Spec{
		Type:            body.ScheduleType,
		IntervalSeconds: body.ScheduleSeconds,
		CronExpr:        body.ScheduleCron,
		DailyTimes:      body.ScheduleTimes,
		Timezone:        body.ScheduleTimezone,
		WindowStart:     body.ActiveWindowStart,
		WindowEnd:       body.ActiveWindowEnd,
	}.Normalize()
	if err := spec.Validate(); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_schedule", err.Error())
		return
	}
	count, err := s.store.BatchUpdateSchedule(r.Context(), body.Scope, body.Codes, spec, actorFrom(r), body.Reason)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, r, http.StatusBadRequest, "invalid_schedule", err.Error())
		return
	}
	if err != nil {
		s.log.Error("batch schedule update failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to update schedules")
		return
	}
	next, _ := spec.NextRun(time.Now().UTC())
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":     count,
		"scope":       body.Scope,
		"description": spec.Describe(),
		"next_run_at": next,
	})
}

func chiURLParam(r *http.Request, name string) string {
	return strings.TrimSpace(chi.URLParam(r, name))
}

type mergeRequest struct {
	TargetEventID string `json:"target_event_id"`
	Reason        string `json:"reason"`
}

func (s *Server) mergeEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	var body mergeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_body", "invalid JSON body")
		return
	}
	target, err := uuid.Parse(strings.TrimSpace(body.TargetEventID))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_target", "target_event_id must be a UUID")
		return
	}
	merged, err := s.store.MergeEvents(r.Context(), id, target, actorFrom(r), body.Reason)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "event not found")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeError(w, r, http.StatusConflict, "merge_conflict", err.Error())
		return
	}
	if err != nil {
		s.log.Error("merge event failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to merge events")
		return
	}
	s.enqueueEventAnalysis(r.Context(), merged.ID)
	writeJSON(w, http.StatusOK, map[string]any{"data": merged, "note": "合并已写入审计日志和事件版本。"})
}

type splitRequest struct {
	ItemIDs  []string `json:"item_ids"`
	NewTitle string   `json:"new_title"`
	Reason   string   `json:"reason"`
}

func (s *Server) splitEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	var body splitRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_body", "invalid JSON body")
		return
	}
	if len(body.ItemIDs) == 0 {
		writeError(w, r, http.StatusBadRequest, "invalid_items", "item_ids must not be empty")
		return
	}
	ids := make([]uuid.UUID, 0, len(body.ItemIDs))
	for _, raw := range body.ItemIDs {
		itemID, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_items", "item_ids must be UUIDs")
			return
		}
		ids = append(ids, itemID)
	}
	newEvent, err := s.store.SplitEvent(r.Context(), id, ids, body.NewTitle, actorFrom(r), body.Reason)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "event not found")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		writeError(w, r, http.StatusConflict, "split_conflict", err.Error())
		return
	}
	if err != nil {
		s.log.Error("split event failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to split event")
		return
	}
	s.enqueueEventAnalysis(r.Context(), newEvent.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"data": newEvent, "note": "拆分已写入审计日志和事件版本。"})
}

func (s *Server) archiveEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)
	ev, err := s.store.ArchiveEvent(r.Context(), id, actorFrom(r), body.Reason)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "event not found")
		return
	}
	if err != nil {
		s.log.Error("archive event failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to archive event")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": ev})
}

func (s *Server) listReviews(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}
	reviews, err := s.store.ListReviews(r.Context(), status, limitParam(r, 50, 200))
	if err != nil {
		s.log.Error("list reviews failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to list reviews")
		return
	}
	if reviews == nil {
		reviews = []domain.Review{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": reviews,
		"note": "灰区聚类默认保守新建事件，待人工审核；批准会将新事件合并到候选事件并记录审计。",
	})
}

func (s *Server) approveReview(w http.ResponseWriter, r *http.Request) {
	s.resolveReview(w, r, true)
}

func (s *Server) rejectReview(w http.ResponseWriter, r *http.Request) {
	s.resolveReview(w, r, false)
}

func (s *Server) resolveReview(w http.ResponseWriter, r *http.Request, approve bool) {
	id, ok := uuidParam(r, "reviewID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "review id must be a UUID")
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)
	if approve {
		ev, err := s.store.ApproveReview(r.Context(), id, actorFrom(r), body.Note)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "review not found")
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeError(w, r, http.StatusConflict, "review_conflict", err.Error())
			return
		}
		if err != nil {
			s.log.Error("approve review failed", "error", err)
			writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to approve review")
			return
		}
		if ev != nil {
			s.enqueueEventAnalysis(r.Context(), ev.ID)
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "approved", "event": ev})
		return
	}
	if err := s.store.RejectReview(r.Context(), id, actorFrom(r), body.Note); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, r, http.StatusConflict, "review_conflict", err.Error())
			return
		}
		s.log.Error("reject review failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to reject review")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "rejected"})
}

func (s *Server) enqueueEventAnalysis(ctx context.Context, eventID uuid.UUID) {
	if _, err := s.store.EnqueueJob(ctx, "analyze_event", nil, &eventID, time.Now().UTC(), nil); err != nil {
		s.log.Warn("enqueue event analysis failed", "event_id", eventID, "error", err)
	}
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.ListAudit(r.Context(), r.URL.Query().Get("target_type"),
		r.URL.Query().Get("target_id"), limitParam(r, 50, 200))
	if err != nil {
		s.log.Error("list audit failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to list audit logs")
		return
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": rows})
}

type generateReportRequest struct {
	ReportType  string `json:"report_type"`
	Topic       string `json:"topic"`
	PeriodStart string `json:"period_start"`
	PeriodEnd   string `json:"period_end"`
	Force       bool   `json:"force"`
}

func (s *Server) generateReport(w http.ResponseWriter, r *http.Request) {
	var body generateReportRequest
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body)
	if body.ReportType == "" {
		body.ReportType = "daily"
	}
	body.Topic = strings.TrimSpace(body.Topic)
	switch body.ReportType {
	case "daily", "weekly", "opportunity":
		body.Topic = ""
	case "industry":
		if body.Topic == "" {
			writeError(w, r, http.StatusBadRequest, "missing_topic", "industry reports require a topic")
			return
		}
		if len([]rune(body.Topic)) > 100 {
			writeError(w, r, http.StatusBadRequest, "invalid_topic", "topic must be at most 100 characters")
			return
		}
	default:
		writeError(w, r, http.StatusBadRequest, "invalid_type", "report_type must be daily, weekly, industry or opportunity")
		return
	}
	now := time.Now().UTC()
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := end.Add(-24 * time.Hour)
	if body.ReportType == "weekly" || body.ReportType == "industry" || body.ReportType == "opportunity" {
		start = end.Add(-7 * 24 * time.Hour)
	}
	// Manual industry/opportunity briefs should include the current day. The
	// scheduled daily/weekly reports remain aligned to completed UTC days.
	if body.PeriodStart == "" && body.PeriodEnd == "" &&
		(body.ReportType == "industry" || body.ReportType == "opportunity") {
		end = now.Truncate(time.Minute)
		start = end.Add(-7 * 24 * time.Hour)
	}
	if body.PeriodStart != "" {
		t, err := time.Parse(time.RFC3339, body.PeriodStart)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_period", "period_start must be RFC3339")
			return
		}
		start = t
	}
	if body.PeriodEnd != "" {
		t, err := time.Parse(time.RFC3339, body.PeriodEnd)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_period", "period_end must be RFC3339")
			return
		}
		end = t
	}
	if !end.After(start) {
		writeError(w, r, http.StatusBadRequest, "invalid_period", "period_end must be after period_start")
		return
	}
	if !body.Force {
		exists, err := s.store.HasReportForPeriod(r.Context(), body.ReportType, body.Topic, start)
		if err != nil {
			s.log.Error("check report failed", "error", err)
			writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to check report")
			return
		}
		if exists {
			writeJSON(w, http.StatusOK, map[string]any{
				"status": "exists", "report_type": body.ReportType, "topic": body.Topic,
				"period_start": start,
			})
			return
		}
	}
	created, err := s.store.EnsureReportJob(r.Context(), body.ReportType, body.Topic, start, end, body.Force)
	if err != nil {
		s.log.Error("enqueue report failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to enqueue report")
		return
	}
	_ = s.store.Audit(r.Context(), actorFrom(r), "report.request", "report", body.ReportType,
		"manual generation request", map[string]any{
			"topic": body.Topic, "period_start": start, "period_end": end, "created": created,
		})
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status": "queued", "created": created, "report_type": body.ReportType,
		"topic": body.Topic, "period_start": start, "period_end": end,
	})
}
