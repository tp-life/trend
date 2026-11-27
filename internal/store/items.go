package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/normalize"
)

// UpsertItem stores a normalized item idempotently. It first reuses a row with
// the same content fingerprint (same source), then falls back to the
// (source_id, external_id) unique key. Missing publication times remain NULL.
func (s *Store) UpsertItem(ctx context.Context, sourceID uuid.UUID, it normalize.Item) (uuid.UUID, bool, error) {
	var existing uuid.UUID
	err := s.pool.QueryRow(ctx, `
		SELECT id FROM source_items
		WHERE source_id=$1 AND content_fingerprint=$2
		ORDER BY created_at ASC LIMIT 1`, sourceID, it.Fingerprint).Scan(&existing)
	if err == nil {
		_, err = s.pool.Exec(ctx, `
			UPDATE source_items SET
			  title=$2, url=COALESCE($3,url), canonical_url_hash=COALESCE($4,canonical_url_hash),
			  summary=COALESCE($5,summary), content_text=COALESCE($6,content_text),
			  language=COALESCE(NULLIF($7,''),language), published_at=COALESCE($8,published_at),
			  collected_at=GREATEST(collected_at,$9), license_profile=$10, metadata=$11,
			  updated_at=now()
			WHERE id=$1`,
			existing, it.Title, nullableString(it.URL), nullableString(it.CanonicalURLHash),
			nullableString(it.Summary), nullableString(it.ContentText), it.Language,
			it.PublishedAt, it.CollectedAt, it.LicenseProfile, string(jsonBytes(it.Metadata)))
		return existing, false, err
	}
	if !isNoRows(err) {
		return uuid.Nil, false, err
	}

	var id uuid.UUID
	var inserted bool
	err = s.pool.QueryRow(ctx, `
		INSERT INTO source_items
		  (source_id, external_id, platform, title, url, canonical_url_hash, summary,
		   content_text, language, published_at, collected_at, content_fingerprint,
		   license_profile, metadata)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (source_id, external_id) DO UPDATE SET
		  title=EXCLUDED.title,
		  url=COALESCE(EXCLUDED.url, source_items.url),
		  canonical_url_hash=COALESCE(EXCLUDED.canonical_url_hash, source_items.canonical_url_hash),
		  summary=COALESCE(EXCLUDED.summary, source_items.summary),
		  content_text=COALESCE(EXCLUDED.content_text, source_items.content_text),
		  language=COALESCE(NULLIF(EXCLUDED.language,''), source_items.language),
		  published_at=COALESCE(EXCLUDED.published_at, source_items.published_at),
		  collected_at=GREATEST(source_items.collected_at, EXCLUDED.collected_at),
		  content_fingerprint=EXCLUDED.content_fingerprint,
		  license_profile=EXCLUDED.license_profile,
		  metadata=EXCLUDED.metadata,
		  updated_at=now()
		RETURNING id, (xmax = 0) AS inserted`,
		sourceID, it.ExternalID, it.Platform, it.Title, nullableString(it.URL),
		nullableString(it.CanonicalURLHash), nullableString(it.Summary),
		nullableString(it.ContentText), it.Language, it.PublishedAt, it.CollectedAt,
		it.Fingerprint, it.LicenseProfile, string(jsonBytes(it.Metadata))).Scan(&id, &inserted)
	return id, inserted, err
}

// InsertMetrics records a metric snapshot for an item. CapturedAt is truncated
// by the caller so retries address the same row.
func (s *Store) InsertMetrics(ctx context.Context, itemID uuid.UUID, capturedAt time.Time, metrics map[string]float64) error {
	if len(metrics) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO item_metrics(source_item_id, captured_at, metrics)
		VALUES($1,$2,$3)
		ON CONFLICT (source_item_id, captured_at) DO UPDATE SET metrics=EXCLUDED.metrics`,
		itemID, capturedAt, string(jsonBytes(metrics)))
	return err
}

// RefreshSourceNormalization recomputes within-source percentiles for all
// recent metrics of a source. Raw platform numbers are never compared across
// sources; only this percentile leaves the source boundary.
func (s *Store) RefreshSourceNormalization(ctx context.Context, sourceID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		WITH vals AS (
		  SELECT im.id,
		         COALESCE((im.metrics->>'score')::float8,
		                  (im.metrics->>'stars')::float8,
		                  (im.metrics->>'forks')::float8,
		                  (im.metrics->>'pageviews')::float8,
		                  (im.metrics->>'views')::float8,
		                  (im.metrics->>'favourites')::float8) AS metric
		  FROM item_metrics im
		  JOIN source_items si ON si.id=im.source_item_id
		  WHERE si.source_id=$1 AND im.captured_at > now() - interval '30 days'
		), ranked AS (
		  SELECT id, percent_rank() OVER (ORDER BY metric) AS p
		  FROM vals WHERE metric IS NOT NULL
		)
		UPDATE item_metrics im SET normalized_score=ranked.p
		FROM ranked WHERE im.id=ranked.id`, sourceID)
	return err
}

func nullableString(v *string) any {
	if v == nil || *v == "" {
		return nil
	}
	return *v
}

// GetItem loads one source item with its source code.
func (s *Store) GetItem(ctx context.Context, id uuid.UUID) (*domain.SourceItem, error) {
	item, err := scanItem(s.pool.QueryRow(ctx, `
		SELECT si.id, si.source_id, s.code, s.name, si.external_id, si.platform, si.title,
		       si.url, si.canonical_url_hash, si.summary, si.content_text, si.language,
		       si.published_at, si.collected_at, si.content_fingerprint, si.license_profile,
		       si.metadata, si.created_at, si.updated_at
		FROM source_items si JOIN sources s ON s.id=si.source_id WHERE si.id=$1`, id))
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return item, err
}

const itemCols = `si.id, si.source_id, s.code, s.name, si.external_id, si.platform, si.title,
	si.url, si.canonical_url_hash, si.summary, si.content_text, si.language,
	si.published_at, si.collected_at, si.content_fingerprint, si.license_profile,
	si.metadata, si.created_at, si.updated_at`

func scanItem(row interface{ Scan(...any) error }) (*domain.SourceItem, error) {
	var it domain.SourceItem
	var meta []byte
	err := row.Scan(&it.ID, &it.SourceID, &it.SourceCode, &it.SourceName, &it.ExternalID,
		&it.Platform, &it.Title, &it.URL, &it.CanonicalURLHash, &it.Summary,
		&it.ContentText, &it.Language, &it.PublishedAt, &it.CollectedAt,
		&it.ContentFingerprint, &it.LicenseProfile, &meta, &it.CreatedAt, &it.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if len(meta) == 0 {
		meta = []byte("{}")
	}
	it.Metadata = json.RawMessage(meta)
	return &it, nil
}

// ListEventItems lists items linked to an event, newest publication first.
func (s *Store) ListEventItems(ctx context.Context, eventID uuid.UUID, limit int) ([]domain.SourceItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+itemCols+`
		FROM event_items ei
		JOIN source_items si ON si.id=ei.source_item_id
		JOIN sources s ON s.id=si.source_id
		WHERE ei.event_id=$1
		ORDER BY COALESCE(si.published_at, si.collected_at) DESC
		LIMIT $2`, eventID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SourceItem
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, rows.Err()
}

// LatestItemMetrics returns the most recent metric snapshot per item for a set
// of event items.
func (s *Store) LatestItemMetrics(ctx context.Context, eventID uuid.UUID) (map[uuid.UUID]map[string]float64, map[uuid.UUID]float64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT ON (im.source_item_id) im.source_item_id, im.metrics, im.normalized_score
		FROM item_metrics im
		JOIN event_items ei ON ei.source_item_id=im.source_item_id
		WHERE ei.event_id=$1
		ORDER BY im.source_item_id, im.captured_at DESC`, eventID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	metrics := map[uuid.UUID]map[string]float64{}
	normalized := map[uuid.UUID]float64{}
	for rows.Next() {
		var id uuid.UUID
		var raw []byte
		var norm *float64
		if err := rows.Scan(&id, &raw, &norm); err != nil {
			return nil, nil, err
		}
		var m map[string]float64
		_ = json.Unmarshal(raw, &m)
		metrics[id] = m
		if norm != nil {
			normalized[id] = *norm
		}
	}
	return metrics, normalized, rows.Err()
}
