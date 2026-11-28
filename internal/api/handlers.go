package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/browser"
	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/source/headless"
	"github.com/tping/trendradar/internal/store"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"code":       code,
		"message":    message,
		"request_id": requestIDFrom(r.Context()),
	})
}

func uuidParam(r *http.Request, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

func limitParam(r *http.Request, def, max int) int {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

type eventsResponse struct {
	Data        []domain.Event `json:"data"`
	NextCursor  string         `json:"next_cursor,omitempty"`
	GeneratedAt time.Time      `json:"generated_at"`
	Notes       string         `json:"notes,omitempty"`
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	channel := q.Get("channel")
	if channel != "" && channel != "radar" && channel != "latest" {
		writeError(w, r, http.StatusBadRequest, "invalid_channel", "channel must be radar or latest")
		return
	}
	f := store.ListEventsFilter{
		Region: q.Get("region"), Category: q.Get("category"), Status: q.Get("status"),
		Language: q.Get("language"), Source: q.Get("source"), Query: q.Get("q"),
		Sort: q.Get("sort"), Cursor: q.Get("cursor"), Limit: limitParam(r, 20, 100),
		RadarOnly: channel == "radar", RadarMinHot: s.cfg.RadarMinHot,
	}
	if f.Sort != "hot" && f.Sort != "trend" && f.Sort != "recent" {
		f.Sort = "hot"
	}
	if since := q.Get("since"); since != "" {
		t, err := time.Parse(time.RFC3339, since)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_since", "since must be RFC3339")
			return
		}
		f.Since = &t
	}
	if f.MinSources, _ = strconv.Atoi(q.Get("min_sources")); f.MinSources < 0 {
		f.MinSources = 0
	}
	events, next, err := s.store.ListEvents(r.Context(), f)
	if err != nil {
		if strings.Contains(err.Error(), "cursor") {
			writeError(w, r, http.StatusBadRequest, "invalid_cursor", "cursor is invalid")
			return
		}
		s.log.Error("list events failed", "error", err, "request_id", requestIDFrom(r.Context()))
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to list events")
		return
	}
	if events == nil {
		events = []domain.Event{}
	}
	notes := "趋势与热度为来源内归一化后的启发式指标，不跨平台相加原始热度。"
	if f.RadarOnly {
		notes = "雷达通道：仅显示多内容、多来源、上升/峰值或热度 ≥ " +
			strconv.FormatFloat(s.cfg.RadarMinHot, 'f', 2, 64) +
			" 的事件；其余事件请在「最新收录」查看。趋势与热度为启发式指标。"
	}
	writeJSON(w, http.StatusOK, eventsResponse{
		Data: events, NextCursor: next, GeneratedAt: time.Now().UTC(),
		Notes: notes,
	})
}

type eventDetail struct {
	domain.Event
	Items         []domain.SourceItem  `json:"items"`
	Evidence      []domain.Evidence    `json:"evidence"`
	Sentiment     *domain.Sentiment    `json:"sentiment"`
	Opportunities []domain.Opportunity `json:"opportunities"`
	SourceMix     map[string]int       `json:"source_mix"`
	Sources       []sourceRef          `json:"sources"`
}

type sourceRef struct {
	Code     string  `json:"code"`
	Name     string  `json:"name"`
	Count    int     `json:"count"`
	TermsURL *string `json:"terms_url"`
}

func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	ev, err := s.store.GetEvent(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "event not found")
		return
	}
	if err != nil {
		s.log.Error("get event failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to get event")
		return
	}
	items, err := s.store.ListEventItems(r.Context(), id, limitParam(r, 50, 200))
	if err != nil {
		s.log.Error("list event items failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load event items")
		return
	}
	evidence, err := s.store.ListEvidence(r.Context(), id)
	if err != nil {
		s.log.Error("list evidence failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load evidence")
		return
	}
	senti, err := s.store.GetEventSentiment(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		senti = nil
	} else if err != nil {
		s.log.Warn("load sentiment failed", "error", err)
	}
	opps, err := s.store.ListOpportunitiesForEvent(r.Context(), id)
	if err != nil {
		s.log.Warn("load opportunities failed", "error", err)
	}
	sourceMix := map[string]int{}
	for _, it := range items {
		sourceMix[it.SourceCode]++
	}
	sourceList, err := s.store.ListSources(r.Context())
	if err != nil {
		s.log.Warn("load sources failed", "error", err)
	}
	refs := make([]sourceRef, 0, len(sourceMix))
	for _, src := range sourceList {
		if n := sourceMix[src.Code]; n > 0 {
			refs = append(refs, sourceRef{Code: src.Code, Name: src.Name, Count: n, TermsURL: src.TermsURL})
		}
	}
	if items == nil {
		items = []domain.SourceItem{}
	}
	if evidence == nil {
		evidence = []domain.Evidence{}
	}
	if opps == nil {
		opps = []domain.Opportunity{}
	}
	writeJSON(w, http.StatusOK, eventDetail{
		Event: *ev, Items: items, Evidence: evidence, Sentiment: senti,
		Opportunities: opps, SourceMix: sourceMix, Sources: refs,
	})
}

type timelinePoint struct {
	CapturedAt   time.Time       `json:"captured_at"`
	HotScore     *float64        `json:"hot_score"`
	TrendScore   *float64        `json:"trend_score"`
	Growth       *float64        `json:"growth"`
	Acceleration *float64        `json:"acceleration"`
	AnomalyScore *float64        `json:"anomaly_score"`
	SourceCount  int             `json:"source_count"`
	ItemCount    int             `json:"item_count"`
	DataQuality  string          `json:"data_quality"`
	Coverage     json.RawMessage `json:"coverage"`
}

func (s *Server) ensureEvent(w http.ResponseWriter, r *http.Request, id uuid.UUID) bool {
	if _, err := s.store.GetEvent(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "event not found")
		return false
	} else if err != nil {
		s.log.Error("check event failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load event")
		return false
	}
	return true
}

func (s *Server) eventTimeline(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	if !s.ensureEvent(w, r, id) {
		return
	}
	snaps, err := s.store.Timeline(r.Context(), id, 1000)
	if err != nil {
		s.log.Error("timeline failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load timeline")
		return
	}
	points := make([]timelinePoint, 0, len(snaps))
	dataQuality := "insufficient_data"
	var missing []string
	for _, snap := range snaps {
		points = append(points, timelinePoint{
			CapturedAt: snap.CapturedAt, HotScore: snap.HotScore, TrendScore: snap.TrendScore,
			Growth: snap.Growth, Acceleration: snap.Acceleration, AnomalyScore: snap.AnomalyScore,
			SourceCount: snap.SourceCount, ItemCount: snap.ItemCount,
			DataQuality: snap.DataQuality, Coverage: snap.Coverage,
		})
		dataQuality = snap.DataQuality
		var cov struct {
			MissingSources []string `json:"missing_sources"`
		}
		if len(snap.Coverage) > 0 && json.Unmarshal(snap.Coverage, &cov) == nil {
			missing = cov.MissingSources
		}
	}
	insufficient := len(points) < 2
	if insufficient {
		dataQuality = "insufficient_data"
	}
	note := "至少需要两个完整快照才能计算增长；采集失败按缺失值处理。"
	writeJSON(w, http.StatusOK, map[string]any{
		"event_id": id, "points": points, "data_quality": dataQuality,
		"insufficient_data": insufficient, "missing_sources": missing, "note": note,
	})
}

func (s *Server) eventItems(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	if !s.ensureEvent(w, r, id) {
		return
	}
	items, err := s.store.ListEventItems(r.Context(), id, limitParam(r, 50, 200))
	if err != nil {
		s.log.Error("event items failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load items")
		return
	}
	if items == nil {
		items = []domain.SourceItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) eventEvidence(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	if !s.ensureEvent(w, r, id) {
		return
	}
	evidence, err := s.store.ListEvidence(r.Context(), id)
	if err != nil {
		s.log.Error("event evidence failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load evidence")
		return
	}
	if evidence == nil {
		evidence = []domain.Evidence{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": evidence})
}

func (s *Server) eventSentiment(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	if !s.ensureEvent(w, r, id) {
		return
	}
	senti, err := s.store.GetEventSentiment(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{
			"data": nil, "note": "尚未完成情感分析；不输出未知结果。",
		})
		return
	}
	if err != nil {
		s.log.Error("event sentiment failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load sentiment")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": senti,
		"note": "情感结果仅反映所收集文本语气，须结合样本量、来源构成和语言解读，不代表公众整体态度。",
	})
}

func (s *Server) eventOpportunities(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "eventID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "event id must be a UUID")
		return
	}
	if !s.ensureEvent(w, r, id) {
		return
	}
	opps, err := s.store.ListOpportunitiesForEvent(r.Context(), id)
	if err != nil {
		s.log.Error("event opportunities failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load opportunities")
		return
	}
	if opps == nil {
		opps = []domain.Opportunity{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": opps})
}

func (s *Server) listTrends(w http.ResponseWriter, r *http.Request) {
	since := time.Now().UTC().Add(-48 * time.Hour)
	if v := r.URL.Query().Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_since", "since must be RFC3339")
			return
		}
		since = t
	}
	events, _, err := s.store.ListEvents(r.Context(), store.ListEventsFilter{
		Sort: "trend", Since: &since, Limit: limitParam(r, 50, 100),
		Status: r.URL.Query().Get("status"),
	})
	if err != nil {
		s.log.Error("list trends failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to list trends")
		return
	}
	if events == nil {
		events = []domain.Event{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": events, "generated_at": time.Now().UTC(),
		"note": "缺少基线数据的事件标记 data_insufficient；采集失败不会被解释为热度下降。",
	})
}

func (s *Server) listOpportunities(w http.ResponseWriter, r *http.Request) {
	minScore := 0.0
	if v := r.URL.Query().Get("min_score"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			minScore = f
		}
	}
	opps, err := s.store.ListOpportunities(r.Context(), limitParam(r, 50, 200), minScore)
	if err != nil {
		s.log.Error("list opportunities failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to list opportunities")
		return
	}
	if opps == nil {
		opps = []domain.Opportunity{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": opps,
		"note": "机会评分是排序辅助，不是市场规模或盈利预测；所有机会均为假设，需按验证计划检验。",
	})
}

type opportunityDetail struct {
	domain.Opportunity
	Evidence []domain.Evidence `json:"evidence"`
}

func (s *Server) getOpportunity(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "opportunityID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "opportunity id must be a UUID")
		return
	}
	opp, err := s.store.GetOpportunity(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "opportunity not found")
		return
	}
	if err != nil {
		s.log.Error("get opportunity failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load opportunity")
		return
	}
	evidence, err := s.store.ListOpportunityEvidence(r.Context(), id)
	if err != nil {
		s.log.Warn("load opportunity evidence failed", "error", err)
	}
	if evidence == nil {
		evidence = []domain.Evidence{}
	}
	writeJSON(w, http.StatusOK, opportunityDetail{Opportunity: *opp, Evidence: evidence})
}

func (s *Server) listReports(w http.ResponseWriter, r *http.Request) {
	reports, err := s.store.ListReports(r.Context(), r.URL.Query().Get("type"), limitParam(r, 20, 100))
	if err != nil {
		s.log.Error("list reports failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to list reports")
		return
	}
	if reports == nil {
		reports = []domain.Report{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": reports})
}

func (s *Server) getReport(w http.ResponseWriter, r *http.Request) {
	id, ok := uuidParam(r, "reportID")
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid_id", "report id must be a UUID")
		return
	}
	rep, err := s.store.GetReport(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "report not found")
		return
	}
	if err != nil {
		s.log.Error("get report failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load report")
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) listSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.store.ListSources(r.Context())
	if err != nil {
		s.log.Error("list sources failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to list sources")
		return
	}
	health, err := s.store.SourceHealth(r.Context())
	if err != nil {
		s.log.Error("source health failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load source health")
		return
	}
	if sources == nil {
		sources = []domain.Source{}
	}
	for i := range sources {
		sources[i].Config = redactSourceConfig(sources[i].Config)
	}
	if health == nil {
		health = []domain.SourceHealth{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": sources, "health": health,
		"note": "授权未知值保持 null，不默认为允许；未批准的来源不会进入采集队列。",
	})
}

func redactSourceConfig(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return raw
	}
	changed := false
	if ck, ok := m["cookies"].(string); ok && strings.TrimSpace(ck) != "" {
		m["cookies"] = store.MaskedSecretPlaceholder
		m["has_cookies"] = true
		changed = true
	}
	if hdrs, ok := m["headers"].(map[string]any); ok {
		for k, v := range hdrs {
			lk := strings.ToLower(strings.TrimSpace(k))
			if (lk == "cookie" || lk == "authorization") && v != nil && strings.TrimSpace(toString(v)) != "" {
				hdrs[k] = store.MaskedSecretPlaceholder
				changed = true
			}
		}
	}
	if !changed {
		return raw
	}
	out, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return out
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func (s *Server) sourceRuns(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	runs, err := s.store.ListRuns(r.Context(), code, limitParam(r, 30, 200))
	if err != nil {
		s.log.Error("source runs failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load runs")
		return
	}
	if runs == nil {
		runs = []domain.SourceRun{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": runs})
}

func (s *Server) systemRuntime(w http.ResponseWriter, r *http.Request) {
	status := browser.Inspect(browser.Config{
		ExecPath:          s.cfg.BrowserPath,
		WSURL:             s.cfg.BrowserWSURL,
		Headless:          s.cfg.BrowserHeadless,
		Timeout:           s.cfg.BrowserTimeout,
		MaxConcurrency:    s.cfg.BrowserMaxConcurrency,
		UserAgent:         s.cfg.BrowserUserAgent,
		ProxyURL:          s.cfg.ProxyURL,
		DefaultProfileDir: s.cfg.BrowserProfileDir,
	})
	sources, _ := s.store.ListSources(r.Context())
	headlessCount := 0
	headlessEnabled := 0
	for _, src := range sources {
		if src.AccessMethod == "headless_browser" {
			headlessCount++
			if src.Enabled {
				headlessEnabled++
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"browser":          status,
		"default_timezone": s.cfg.DefaultTimezone,
		"worker_count":     s.cfg.WorkerCount,
		"presets":          headless.PresetNames(),
		"headless_sources": headlessCount,
		"headless_enabled": headlessEnabled,
		"server_time_utc":  time.Now().UTC(),
	})
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	events24h, items24h, opps, err := s.store.DashboardCounts(ctx)
	if err != nil {
		s.log.Error("dashboard counts failed", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "failed to load dashboard")
		return
	}
	since := time.Now().UTC().Add(-24 * time.Hour)
	candidates, _, err := s.store.ListEvents(ctx, store.ListEventsFilter{
		Sort: "hot", Since: &since, Limit: 48,
		RadarOnly: true, RadarMinHot: s.cfg.RadarMinHot,
	})
	if err != nil {
		s.log.Error("dashboard today failed", "error", err)
	}
	if len(candidates) == 0 {
		if fallback, _, ferr := s.store.ListEvents(ctx, store.ListEventsFilter{Sort: "hot", Since: &since, Limit: 30}); ferr == nil {
			candidates = fallback
		}
	}
	today := selectDiverseTop(candidates, 12, 2)
	rising, _, err := s.store.ListEvents(ctx, store.ListEventsFilter{Sort: "trend", Since: &since, TrendLabel: "rising", Limit: 8})
	if err != nil {
		s.log.Error("dashboard rising failed", "error", err)
	}
	cross, _, err := s.store.ListEvents(ctx, store.ListEventsFilter{Sort: "hot", Since: &since, MinSources: 2, Limit: 8})
	if err != nil {
		s.log.Error("dashboard cross-source failed", "error", err)
	}
	health, err := s.store.SourceHealth(ctx)
	if err != nil {
		s.log.Error("dashboard source health failed", "error", err)
	}
	sources, err := s.store.ListSources(ctx)
	if err != nil {
		s.log.Error("dashboard sources failed", "error", err)
	}
	enabled := 0
	for _, src := range sources {
		if src.Enabled {
			enabled++
		}
	}
	if today == nil {
		today = []domain.Event{}
	}
	if rising == nil {
		rising = []domain.Event{}
	}
	if cross == nil {
		cross = []domain.Event{}
	}
	if health == nil {
		health = []domain.SourceHealth{}
	}
	writeJSON(w, http.StatusOK, domain.Dashboard{
		GeneratedAt: time.Now().UTC(), SourceCount: len(sources), EnabledSources: enabled,
		EventCount24h: events24h, ItemCount24h: items24h, OpportunityCount: opps,
		Today: today, Rising: rising, CrossSource: cross, Sources: health,
	})
}

// selectDiverseTop prevents any single high-volume source from monopolizing
// the homepage "Today's Hotspots" list. Multi-source consensus events always
// enter first; single-source events are capped at maxPerSource per platform,
// with a second pass filling any remaining slots if total candidates are sparse.
func selectDiverseTop(candidates []domain.Event, limit, maxPerSource int) []domain.Event {
	if len(candidates) == 0 || limit <= 0 {
		return []domain.Event{}
	}
	picked := make([]domain.Event, 0, limit)
	used := make([]bool, len(candidates))
	perSource := map[string]int{}

	for i, ev := range candidates {
		if len(picked) >= limit {
			break
		}
		if ev.SourceCount >= 2 {
			picked = append(picked, ev)
			used[i] = true
			continue
		}
		primary := ""
		if len(ev.Sources) > 0 {
			primary = ev.Sources[0].Code
		}
		if primary != "" && perSource[primary] >= maxPerSource {
			continue
		}
		if primary != "" {
			perSource[primary]++
		}
		picked = append(picked, ev)
		used[i] = true
	}
	// Backfill if strict diversity left empty slots.
	for i, ev := range candidates {
		if len(picked) >= limit {
			break
		}
		if used[i] {
			continue
		}
		picked = append(picked, ev)
	}
	return picked
}
