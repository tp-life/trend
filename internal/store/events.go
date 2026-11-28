package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/normalize"
)

const eventCols = `e.id, e.title, e.summary, e.category, e.language_group, e.region,
	e.keywords, e.status, e.confidence, e.hot_score, e.trend_score, e.trend_label,
	e.growth, e.acceleration, e.anomaly_score, e.source_count, e.item_count,
	e.first_seen_at, e.last_seen_at, e.current_version, e.sentiment_updated_at,
	e.opportunity_updated_at, e.created_at, e.updated_at`

func scanEvent(row interface{ Scan(...any) error }) (*domain.Event, error) {
	var e domain.Event
	var kw []byte
	err := row.Scan(&e.ID, &e.Title, &e.Summary, &e.Category, &e.LanguageGroup, &e.Region,
		&kw, &e.Status, &e.Confidence, &e.HotScore, &e.TrendScore, &e.TrendLabel,
		&e.Growth, &e.Acceleration, &e.AnomalyScore, &e.SourceCount, &e.ItemCount,
		&e.FirstSeenAt, &e.LastSeenAt, &e.CurrentVersion, &e.SentimentUpdatedAt,
		&e.OpportunityUpdatedAt, &e.CreatedAt, &e.UpdatedAt)
	if err != nil {
		return nil, err
	}
	e.Keywords = jsonStrings(kw)
	return &e, nil
}

// EventForItem returns the event an item is already linked to, if any.
func (s *Store) EventForItem(ctx context.Context, itemID uuid.UUID) (uuid.UUID, bool, error) {
	var eventID uuid.UUID
	err := s.pool.QueryRow(ctx, `
		SELECT event_id FROM event_items
		WHERE source_item_id=$1
		ORDER BY assigned_at ASC LIMIT 1`, itemID).Scan(&eventID)
	if isNoRows(err) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	return eventID, true, nil
}

// EventCandidate is an existing event scored against a new item.
type EventCandidate struct {
	Event          domain.Event
	TextSimilarity float64
	KeywordOverlap int
	EntityOverlap  int
	Entities       []string
	// ContentLastSeenAt is the newest publication/collection time among the
	// event's items. Clustering uses it instead of discovery time so that a
	// re-collected older article still matches its own event.
	ContentLastSeenAt time.Time
}

// FindCandidates recalls recent events with lexical, keyword and entity
// signals. It deliberately does not compare against all historical items.
func (s *Store) FindCandidates(ctx context.Context, title string, keywords, entities []string) ([]EventCandidate, error) {
	kw := make([]string, 0, len(keywords))
	for _, k := range keywords {
		kw = append(kw, strings.ToLower(k))
	}
	ents := make([]string, 0, len(entities))
	for _, e := range entities {
		ents = append(ents, strings.ToLower(e))
	}
	rows, err := s.pool.Query(ctx, `
		WITH ent AS (
		  SELECT event_id, count(*)::int AS overlap
		  FROM event_entities
		  WHERE lower(canonical_name) = ANY($3::text[])
		  GROUP BY event_id
		)
		SELECT `+eventCols+`,
		       similarity(e.title, $1)::float8 AS text_sim,
		       COALESCE((SELECT count(*)::int FROM jsonb_array_elements_text(e.keywords) kw
		                 WHERE lower(kw) = ANY($2::text[])), 0) AS kw_overlap,
		       COALESCE(ent.overlap, 0) AS ent_overlap,
		       COALESCE((SELECT array_agg(ee.canonical_name) FROM event_entities ee
		                 WHERE ee.event_id=e.id), '{}') AS ent_names,
		       COALESCE((SELECT max(COALESCE(si.published_at, si.collected_at))
		                 FROM event_items ei
		                 JOIN source_items si ON si.id=ei.source_item_id
		                 WHERE ei.event_id=e.id), e.last_seen_at) AS content_last_seen
		FROM events e
		LEFT JOIN ent ON ent.event_id=e.id
		WHERE e.status <> 'archived'
		  AND e.last_seen_at > now() - interval '7 days'
		  AND (
		    similarity(e.title, $1) > 0.08
		    OR COALESCE(ent.overlap, 0) > 0
		    OR EXISTS (SELECT 1 FROM jsonb_array_elements_text(e.keywords) kw
		               WHERE lower(kw) = ANY($2::text[]))
		  )
		ORDER BY ent_overlap DESC, kw_overlap DESC, text_sim DESC
		LIMIT 40`, title, kw, ents)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventCandidate
	for rows.Next() {
		var c EventCandidate
		var e domain.Event
		var raw []byte
		if err := rows.Scan(&e.ID, &e.Title, &e.Summary, &e.Category, &e.LanguageGroup,
			&e.Region, &raw, &e.Status, &e.Confidence, &e.HotScore, &e.TrendScore,
			&e.TrendLabel, &e.Growth, &e.Acceleration, &e.AnomalyScore, &e.SourceCount,
			&e.ItemCount, &e.FirstSeenAt, &e.LastSeenAt, &e.CurrentVersion,
			&e.SentimentUpdatedAt, &e.OpportunityUpdatedAt, &e.CreatedAt, &e.UpdatedAt,
			&c.TextSimilarity, &c.KeywordOverlap, &c.EntityOverlap, &c.Entities,
			&c.ContentLastSeenAt); err != nil {
			return nil, err
		}
		e.Keywords = jsonStrings(raw)
		c.Event = e
		out = append(out, c)
	}
	return out, rows.Err()
}

// NewEvent describes the initial state of a created event.
type NewEvent struct {
	Title         string
	Summary       string
	Category      string
	LanguageGroup string
	Region        string
	Keywords      []string
	Status        string
	Confidence    float64
	Entities      []normalize.Entity
}

// CreateEventWithItem creates an event and assigns its first item atomically.
func (s *Store) CreateEventWithItem(ctx context.Context, ne NewEvent, itemID uuid.UUID, confidence float64, algorithmVersion string) (*domain.Event, error) {
	if ne.Status == "" {
		ne.Status = "discovered"
	}
	var out *domain.Event
	err := s.withTx(ctx, func(tx pgxTxAlias) error {
		row := tx.QueryRow(ctx, `
			INSERT INTO events AS e(title, summary, category, language_group, region, keywords,
			                   status, confidence, first_seen_at, last_seen_at, item_count, source_count)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,now(),now(),0,0)
			RETURNING `+eventCols,
			ne.Title, nullIfEmpty(ne.Summary), nullIfEmpty(ne.Category), nullIfEmpty(ne.LanguageGroup),
			nullIfEmpty(ne.Region), string(jsonBytes(ne.Keywords)), ne.Status, confidence)
		ev, err := scanEvent(row)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_items(event_id, source_item_id, cluster_confidence, algorithm_version)
			VALUES($1,$2,$3,$4)`, ev.ID, itemID, confidence, algorithmVersion); err != nil {
			return err
		}
		for _, ent := range ne.Entities {
			if _, err := tx.Exec(ctx, `
				INSERT INTO event_entities(event_id, entity_type, canonical_name, confidence)
				VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
				ev.ID, ent.Type, ent.Name, ent.Confidence); err != nil {
				return err
			}
		}
		if err := refreshEventStatsTx(ctx, tx, ev.ID, nil); err != nil {
			return err
		}
		row = tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1`, ev.ID)
		out, err = scanEvent(row)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_versions(event_id, version, title, summary, status, change_type, details)
			VALUES($1,1,$2,$3,$4,'create',$5)
			ON CONFLICT (event_id, version) DO NOTHING`,
			out.ID, out.Title, out.Summary, out.Status, string(jsonBytes(map[string]any{
				"source_item_id": itemID, "algorithm_version": algorithmVersion,
			}))); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// AssignItem links an item to an existing event and refreshes event stats.
func (s *Store) AssignItem(ctx context.Context, eventID, itemID uuid.UUID, confidence float64, algorithmVersion string, keywords []string, entities []normalize.Entity) (*domain.Event, error) {
	var out *domain.Event
	err := s.withTx(ctx, func(tx pgxTxAlias) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_items(event_id, source_item_id, cluster_confidence, algorithm_version)
			VALUES($1,$2,$3,$4)
			ON CONFLICT (event_id, source_item_id) DO UPDATE SET
			  cluster_confidence=GREATEST(COALESCE(event_items.cluster_confidence,0), EXCLUDED.cluster_confidence),
			  algorithm_version=EXCLUDED.algorithm_version,
			  assigned_at=now()`, eventID, itemID, confidence, algorithmVersion); err != nil {
			return err
		}
		for _, ent := range entities {
			if _, err := tx.Exec(ctx, `
				INSERT INTO event_entities(event_id, entity_type, canonical_name, confidence)
				VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
				eventID, ent.Type, ent.Name, ent.Confidence); err != nil {
				return err
			}
		}
		if err := refreshEventStatsTx(ctx, tx, eventID, keywords); err != nil {
			return err
		}
		row := tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1`, eventID)
		var err error
		out, err = scanEvent(row)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// refreshEventStatsTx recomputes counts and merges keywords inside a tx.
func refreshEventStatsTx(ctx context.Context, tx pgxTxAlias, eventID uuid.UUID, mergeKeywordsIn []string) error {
	var kwRaw []byte
	if err := tx.QueryRow(ctx, `SELECT keywords FROM events WHERE id=$1 FOR UPDATE`, eventID).Scan(&kwRaw); err != nil {
		return err
	}
	keywords := mergeKeywords(jsonStrings(kwRaw), mergeKeywordsIn)
	_, err := tx.Exec(ctx, `
		UPDATE events e SET
		  item_count = st.items,
		  source_count = st.sources,
		  last_seen_at = GREATEST(e.last_seen_at, COALESCE(st.last_seen, e.last_seen_at)),
		  keywords = $2,
		  updated_at = now()
		FROM (
		  SELECT count(*)::int AS items,
		         count(DISTINCT si.source_id)::int AS sources,
		         max(COALESCE(si.published_at, si.collected_at)) AS last_seen
		  FROM event_items ei
		  JOIN source_items si ON si.id=ei.source_item_id
		  WHERE ei.event_id=$1
		) st
		WHERE e.id=$1`, eventID, string(jsonBytes(keywords)))
	return err
}

// RecalcEventStats recomputes counts and keywords for an event.
func (s *Store) RecalcEventStats(ctx context.Context, eventID uuid.UUID) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		return refreshEventStatsTx(ctx, tx, eventID, nil)
	})
}

// EventReclassifyInput carries the current category and the text needed to
// recompute it. ItemText concatenates the event's linked item titles and
// summaries so a category can reflect all evidence, not just the first item.
type EventReclassifyInput struct {
	ID       uuid.UUID
	Category *string
	Title    string
	Summary  string
	ItemText string
}

// EventCategoryUpdate is one pending category change.
type EventCategoryUpdate struct {
	ID       uuid.UUID
	Category string
}

// ListEventReclassifyInputs returns every event with its current category and
// linked item text. Used by the one-off reclassify command.
func (s *Store) ListEventReclassifyInputs(ctx context.Context) ([]EventReclassifyInput, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.category, e.title, COALESCE(e.summary, ''),
		       COALESCE(string_agg(si.title || ' ' || COALESCE(si.summary, ''), ' '), '')
		FROM events e
		LEFT JOIN event_items ei ON ei.event_id = e.id
		LEFT JOIN source_items si ON si.id = ei.source_item_id
		GROUP BY e.id
		ORDER BY e.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventReclassifyInput
	for rows.Next() {
		var in EventReclassifyInput
		if err := rows.Scan(&in.ID, &in.Category, &in.Title, &in.Summary, &in.ItemText); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// UpdateEventCategories applies category changes in one transaction.
func (s *Store) UpdateEventCategories(ctx context.Context, updates []EventCategoryUpdate) (int, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	updated := 0
	for _, u := range updates {
		tag, err := tx.Exec(ctx, `
			UPDATE events SET category=$2, updated_at=now()
			WHERE id=$1 AND category IS DISTINCT FROM $2`, u.ID, u.Category)
		if err != nil {
			return 0, err
		}
		updated += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return updated, nil
}

// GetEvent loads an event.
func (s *Store) GetEvent(ctx context.Context, id uuid.UUID) (*domain.Event, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1`, id)
	ev, err := scanEvent(row)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return ev, err
}

// ListEventsFilter controls event listing.
type ListEventsFilter struct {
	Region     string
	Category   string
	Status     string
	Language   string
	Source     string
	Query      string
	Since      *time.Time
	MinSources int
	TrendLabel string
	// RadarOnly keeps events that pass the hotspot-radar quality gate:
	// multiple items, multiple sources, a rising/peak trend, or a hot score
	// at or above RadarMinHot.
	RadarOnly   bool
	RadarMinHot float64
	Sort        string
	Limit       int
	Cursor      string
}

// ListEvents returns a page of events and the next cursor (empty at the end).
func (s *Store) ListEvents(ctx context.Context, f ListEventsFilter) ([]domain.Event, string, error) {
	if f.Limit <= 0 {
		f.Limit = 20
	}
	if f.Limit > 100 {
		f.Limit = 100
	}
	sort := f.Sort
	if sort != "hot" && sort != "trend" {
		sort = "recent"
	}
	args := []any{}
	var where []string
	add := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if f.Region != "" {
		where = append(where, "e.region = "+add(f.Region))
	}
	if f.Category != "" {
		where = append(where, "e.category = "+add(f.Category))
	}
	if f.Status != "" {
		where = append(where, "e.status = "+add(f.Status))
	} else {
		where = append(where, "e.status <> 'archived'")
	}
	if f.Language != "" {
		where = append(where, "e.language_group = "+add(f.Language))
	}
	if f.Query != "" {
		p := add("%" + f.Query + "%")
		where = append(where, `(e.title ILIKE `+p+` OR COALESCE(e.summary,'') ILIKE `+p+` OR EXISTS (
		  SELECT 1 FROM event_items ei JOIN source_items si ON si.id=ei.source_item_id
		  JOIN sources s ON s.id=si.source_id
		  WHERE ei.event_id=e.id AND (s.name ILIKE `+p+` OR s.code ILIKE `+p+`)))`)
	}
	if f.Since != nil {
		where = append(where, "e.last_seen_at >= "+add(*f.Since))
	}
	if f.MinSources > 0 {
		where = append(where, "e.source_count >= "+add(f.MinSources))
	}
	if f.TrendLabel != "" {
		where = append(where, "e.trend_label = "+add(f.TrendLabel))
	}
	if f.RadarOnly {
		where = append(where, `(e.item_count >= 2
		  OR e.source_count >= 2
		  OR e.trend_label IN ('rising', 'peak')
		  OR COALESCE(e.hot_score, 0) >= `+add(f.RadarMinHot)+`)`)
		// Encyclopedia-only single-source entries (Wikipedia Pageviews without
		// corroboration from news or hot-list sources) stay in Latest, not Radar.
		where = append(where, `NOT (e.source_count <= 1 AND EXISTS (
		  SELECT 1 FROM event_items ei JOIN source_items si ON si.id=ei.source_item_id
		  JOIN sources s ON s.id=si.source_id WHERE ei.event_id=e.id AND s.code='wikipedia'))`)
	}
	if f.Source != "" {
		rawCodes := strings.Split(f.Source, ",")
		codes := make([]string, 0, len(rawCodes))
		for _, c := range rawCodes {
			if c = strings.TrimSpace(c); c != "" {
				codes = append(codes, c)
			}
		}
		if len(codes) == 1 {
			where = append(where, `EXISTS (
			  SELECT 1 FROM event_items ei JOIN source_items si ON si.id=ei.source_item_id
			  JOIN sources s ON s.id=si.source_id WHERE ei.event_id=e.id AND s.code=`+add(codes[0])+`)`)
		} else if len(codes) > 1 {
			where = append(where, `EXISTS (
			  SELECT 1 FROM event_items ei JOIN source_items si ON si.id=ei.source_item_id
			  JOIN sources s ON s.id=si.source_id WHERE ei.event_id=e.id AND s.code = ANY(`+add(codes)+`::text[]))`)
		}
	}

	var order, cursorCond string
	switch sort {
	case "hot":
		order = "COALESCE(e.hot_score, -1) DESC, e.id DESC"
		if f.Cursor != "" {
			parts, err := decodeCursor(f.Cursor)
			if err != nil || len(parts) != 2 {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			score, err := strconv.ParseFloat(parts[0], 64)
			if err != nil {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			id, err := uuid.Parse(parts[1])
			if err != nil {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			sp := add(score)
			ip := add(id)
			cursorCond = "(COALESCE(e.hot_score, -1), e.id) < (" + sp + "," + ip + ")"
		}
	case "trend":
		order = "COALESCE(e.trend_score, -1) DESC, e.id DESC"
		if f.Cursor != "" {
			parts, err := decodeCursor(f.Cursor)
			if err != nil || len(parts) != 2 {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			score, err := strconv.ParseFloat(parts[0], 64)
			if err != nil {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			id, err := uuid.Parse(parts[1])
			if err != nil {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			sp := add(score)
			ip := add(id)
			cursorCond = "(COALESCE(e.trend_score, -1), e.id) < (" + sp + "," + ip + ")"
		}
	default:
		order = "e.last_seen_at DESC, e.id DESC"
		if f.Cursor != "" {
			parts, err := decodeCursor(f.Cursor)
			if err != nil || len(parts) != 2 {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			ts, err := time.Parse(time.RFC3339Nano, parts[0])
			if err != nil {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			id, err := uuid.Parse(parts[1])
			if err != nil {
				return nil, "", fmt.Errorf("invalid cursor")
			}
			tp := add(ts)
			ip := add(id)
			cursorCond = "(e.last_seen_at, e.id) < (" + tp + "," + ip + ")"
		}
	}
	if cursorCond != "" {
		where = append(where, cursorCond)
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}
	limitP := add(f.Limit + 1)
	q := `SELECT ` + eventCols + ` FROM events e ` + whereSQL + ` ORDER BY ` + order + ` LIMIT ` + limitP
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []domain.Event
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *ev)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > f.Limit {
		out = out[:f.Limit]
		last := out[len(out)-1]
		switch sort {
		case "hot":
			next = encodeCursor(strconv.FormatFloat(coalesceF(last.HotScore), 'f', -1, 64), last.ID.String())
		case "trend":
			next = encodeCursor(strconv.FormatFloat(coalesceF(last.TrendScore), 'f', -1, 64), last.ID.String())
		default:
			next = encodeCursor(last.LastSeenAt.UTC().Format(time.RFC3339Nano), last.ID.String())
		}
	}
	if len(out) > 0 {
		if err := s.hydrateEventSources(ctx, out); err != nil {
			return nil, "", err
		}
	}
	return out, next, nil
}

// hydrateEventSources attaches source attributions and a primary link to a
// batch of events in a single query so event cards and dashboards can display
// where each hotspot came from without N+1 queries.
func (s *Store) hydrateEventSources(ctx context.Context, events []domain.Event) error {
	ids := make([]uuid.UUID, len(events))
	idx := make(map[uuid.UUID]int, len(events))
	for i := range events {
		ids[i] = events[i].ID
		idx[events[i].ID] = i
		events[i].Sources = []domain.EventSource{}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT ei.event_id, s.code, s.name, count(*)::int AS cnt,
		       (array_agg(si.url ORDER BY COALESCE(si.published_at, si.collected_at) DESC)
		         FILTER (WHERE si.url IS NOT NULL AND si.url <> ''))[1] AS primary_url
		FROM event_items ei
		JOIN source_items si ON si.id = ei.source_item_id
		JOIN sources s ON s.id = si.source_id
		WHERE ei.event_id = ANY($1)
		GROUP BY ei.event_id, s.code, s.name
		ORDER BY cnt DESC, s.code ASC`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var eventID uuid.UUID
		var code, name string
		var cnt int
		var primaryURL *string
		if err := rows.Scan(&eventID, &code, &name, &cnt, &primaryURL); err != nil {
			return err
		}
		if pos, ok := idx[eventID]; ok {
			events[pos].Sources = append(events[pos].Sources, domain.EventSource{
				Code:  code,
				Name:  name,
				Count: cnt,
			})
			if events[pos].PrimaryURL == nil && primaryURL != nil && *primaryURL != "" {
				events[pos].PrimaryURL = primaryURL
			}
		}
	}
	return rows.Err()
}

func coalesceF(v *float64) float64 {
	if v == nil {
		return -1
	}
	return *v
}

// Timeline returns snapshots in ascending time order.
func (s *Store) Timeline(ctx context.Context, eventID uuid.UUID, limit int) ([]domain.EventSnapshot, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, event_id, captured_at, hot_score, trend_score, growth, acceleration,
		       anomaly_score, source_count, item_count, coverage, data_quality
		FROM event_snapshots WHERE event_id=$1
		ORDER BY captured_at ASC LIMIT $2`, eventID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.EventSnapshot
	for rows.Next() {
		var snap domain.EventSnapshot
		var cov []byte
		if err := rows.Scan(&snap.ID, &snap.EventID, &snap.CapturedAt, &snap.HotScore,
			&snap.TrendScore, &snap.Growth, &snap.Acceleration, &snap.AnomalyScore,
			&snap.SourceCount, &snap.ItemCount, &cov, &snap.DataQuality); err != nil {
			return nil, err
		}
		snap.Coverage = json.RawMessage(cov)
		out = append(out, snap)
	}
	return out, rows.Err()
}

// SaveSnapshot upserts a snapshot and updates the event's current trend state.
func (s *Store) SaveSnapshot(ctx context.Context, snap domain.EventSnapshot) error {
	return s.withTx(ctx, func(tx pgxTxAlias) error {
		coverage := snap.Coverage
		if len(coverage) == 0 {
			coverage = []byte("{}")
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO event_snapshots(event_id, captured_at, hot_score, trend_score,
			  growth, acceleration, anomaly_score, source_count, item_count, coverage, data_quality)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (event_id, captured_at) DO UPDATE SET
			  hot_score=EXCLUDED.hot_score, trend_score=EXCLUDED.trend_score,
			  growth=EXCLUDED.growth, acceleration=EXCLUDED.acceleration,
			  anomaly_score=EXCLUDED.anomaly_score, source_count=EXCLUDED.source_count,
			  item_count=EXCLUDED.item_count, coverage=EXCLUDED.coverage,
			  data_quality=EXCLUDED.data_quality`,
			snap.EventID, snap.CapturedAt, snap.HotScore, snap.TrendScore, snap.Growth,
			snap.Acceleration, snap.AnomalyScore, snap.SourceCount, snap.ItemCount,
			string(coverage), snap.DataQuality)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE events SET
			  status=CASE WHEN status='archived' THEN status ELSE $2 END,
			  hot_score=$3, trend_score=$4, trend_label=$5,
			  growth=$6, acceleration=$7, anomaly_score=$8,
			  updated_at=now()
			WHERE id=$1`, snap.EventID, snap.Status, snap.HotScore, snap.TrendScore,
			snap.TrendLabel, snap.Growth, snap.Acceleration, snap.AnomalyScore)
		return err
	})
}

func nullIfEmpty(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

// pgxTxAlias is an alias so this file and sources.go share one transaction type.
type pgxTxAlias = pgx.Tx
