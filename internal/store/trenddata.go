package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
)

// TrendItemSignal is the per-item input to trend aggregation. Normalized is a
// within-source percentile; nil means the source exposes no comparable metric.
type TrendItemSignal struct {
	SourceCode  string
	PublishedAt *time.Time
	CollectedAt time.Time
	Normalized  *float64
	Metrics     map[string]float64
}

// TrendInput bundles everything needed to compute one event snapshot, loaded in
// a bounded number of queries rather than per-event queries.
type TrendInput struct {
	Event          domain.Event
	Items          []TrendItemSignal
	Snapshots      []domain.EventSnapshot
	EnabledSources []string
	HealthySources map[string]bool
}

// LoadTrendInputs loads active events and their item/snapshot signals.
func (s *Store) LoadTrendInputs(ctx context.Context, since time.Time, limit int) ([]TrendInput, error) {
	return s.loadTrendInputs(ctx, since, limit, nil)
}

// LoadTrendInputsForEvent loads the same signals for one event.
func (s *Store) LoadTrendInputsForEvent(ctx context.Context, eventID uuid.UUID, since time.Time) ([]TrendInput, error) {
	return s.loadTrendInputs(ctx, since, 1, &eventID)
}

func (s *Store) loadTrendInputs(ctx context.Context, since time.Time, limit int, only *uuid.UUID) ([]TrendInput, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	now := time.Now().UTC()
	var onlyArg any
	if only != nil {
		onlyArg = *only
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+eventCols+` FROM events e
		WHERE e.last_seen_at >= $1 AND e.status <> 'archived'
		  AND ($3::uuid IS NULL OR e.id=$3::uuid)
		ORDER BY e.last_seen_at DESC LIMIT $2`, since, limit, onlyArg)
	if err != nil {
		return nil, err
	}
	var inputs []TrendInput
	index := map[uuid.UUID]int{}
	var ids []uuid.UUID
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		index[ev.ID] = len(inputs)
		inputs = append(inputs, TrendInput{Event: *ev, HealthySources: map[string]bool{}})
		ids = append(ids, ev.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(inputs) == 0 {
		return inputs, nil
	}

	itemRows, err := s.pool.Query(ctx, `
		SELECT ei.event_id, s.code, si.published_at, si.collected_at,
		       im.normalized_score, im.metrics
		FROM event_items ei
		JOIN source_items si ON si.id=ei.source_item_id
		JOIN sources s ON s.id=si.source_id
		LEFT JOIN LATERAL (
		  SELECT normalized_score, metrics FROM item_metrics im2
		  WHERE im2.source_item_id=si.id
		  ORDER BY captured_at DESC LIMIT 1
		) im ON true
		WHERE ei.event_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	for itemRows.Next() {
		var eventID uuid.UUID
		var sig TrendItemSignal
		var norm *float64
		var metricRaw []byte
		if err := itemRows.Scan(&eventID, &sig.SourceCode, &sig.PublishedAt, &sig.CollectedAt, &norm, &metricRaw); err != nil {
			itemRows.Close()
			return nil, err
		}
		if norm != nil {
			sig.Normalized = norm
		}
		if len(metricRaw) > 0 {
			_ = json.Unmarshal(metricRaw, &sig.Metrics)
		}
		if i, ok := index[eventID]; ok {
			inputs[i].Items = append(inputs[i].Items, sig)
		}
	}
	itemRows.Close()
	if err := itemRows.Err(); err != nil {
		return nil, err
	}

	snapRows, err := s.pool.Query(ctx, `
		SELECT event_id, id, captured_at, hot_score, trend_score, growth, acceleration,
		       anomaly_score, source_count, item_count, coverage, data_quality
		FROM event_snapshots
		WHERE event_id = ANY($1) ORDER BY captured_at ASC`, ids)
	if err != nil {
		return nil, err
	}
	for snapRows.Next() {
		var snap domain.EventSnapshot
		var cov []byte
		if err := snapRows.Scan(&snap.EventID, &snap.ID, &snap.CapturedAt, &snap.HotScore,
			&snap.TrendScore, &snap.Growth, &snap.Acceleration, &snap.AnomalyScore,
			&snap.SourceCount, &snap.ItemCount, &cov, &snap.DataQuality); err != nil {
			snapRows.Close()
			return nil, err
		}
		snap.Coverage = json.RawMessage(cov)
		var covMap struct {
			RawHeat *float64 `json:"raw_heat"`
		}
		if len(cov) > 0 {
			_ = json.Unmarshal(cov, &covMap)
		}
		snap.RawHeat = covMap.RawHeat
		if i, ok := index[snap.EventID]; ok {
			inputs[i].Snapshots = append(inputs[i].Snapshots, snap)
		}
	}
	snapRows.Close()
	if err := snapRows.Err(); err != nil {
		return nil, err
	}

	srcRows, err := s.pool.Query(ctx, `
		SELECT code, enabled, authorization_status, last_success_at, schedule_seconds,
		       schedule_type, last_health_status, consecutive_failures
		FROM sources`)
	if err != nil {
		return nil, err
	}
	defer srcRows.Close()
	healthy := map[string]bool{}
	var enabledSources []string
	for srcRows.Next() {
		var code, auth, schedType, lastHealth string
		var enabled bool
		var lastSuccess *time.Time
		var schedule, failures int
		if err := srcRows.Scan(&code, &enabled, &auth, &lastSuccess, &schedule, &schedType, &lastHealth, &failures); err != nil {
			return nil, err
		}
		if enabled && auth == "approved" {
			enabledSources = append(enabledSources, code)
			var window time.Duration
			if schedType == "daily_times" || schedType == "cron" {
				// Scheduled daily/cron sources may intentionally run only once or twice
				// per day; do not penalize them with a short interval*3 window.
				window = 36 * time.Hour
			} else {
				window = time.Duration(schedule) * time.Second * 3
				if window < 15*time.Minute {
					window = 15 * time.Minute
				}
			}
			healthy[code] = failures == 0 && lastHealth != "auth_required" &&
				lastHealth != "rate_limited" && lastSuccess != nil && now.Sub(*lastSuccess) <= window
		}
	}
	for i := range inputs {
		inputs[i].EnabledSources = enabledSources
		inputs[i].HealthySources = healthy
	}
	return inputs, srcRows.Err()
}

// ArchiveStaleEvents archives events with no activity since the cutoff.
func (s *Store) ArchiveStaleEvents(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE events SET status='archived', archived_at=now(), updated_at=now()
		WHERE status <> 'archived' AND last_seen_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// DashboardCounts returns the headline numbers for the landing page.
func (s *Store) DashboardCounts(ctx context.Context) (events24h, items24h, opportunities int, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM events WHERE last_seen_at > now() - interval '24 hours' AND status <> 'archived'),
		  (SELECT count(*) FROM source_items WHERE collected_at > now() - interval '24 hours'),
		  (SELECT count(*) FROM opportunities)`).Scan(&events24h, &items24h, &opportunities)
	return
}

// CountEvents returns the number of events, optionally scoped by status.
func (s *Store) CountEvents(ctx context.Context, status string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM events WHERE ($1='' OR status=$1)`, status).Scan(&n)
	return n, err
}
