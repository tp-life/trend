package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/tping/trendradar/internal/domain"
)

// MergeEvents moves all items from source into target, records an event version
// and an audit entry, and deletes the now-empty source event.
func (s *Store) MergeEvents(ctx context.Context, sourceID, targetID uuid.UUID, actor, reason string) (*domain.Event, error) {
	if sourceID == targetID {
		return nil, fmt.Errorf("%w: cannot merge an event into itself", ErrConflict)
	}
	var out *domain.Event
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		target, err := mergeEventsTx(ctx, tx, sourceID, targetID, actor, reason)
		if err != nil {
			return err
		}
		out = target
		return s.auditTx(ctx, tx, actor, "event.merge", "event", targetID.String(), reason, map[string]any{
			"merged_event_id": sourceID, "into_event_id": targetID,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func mergeEventsTx(ctx context.Context, tx pgx.Tx, sourceID, targetID uuid.UUID, actor, reason string) (*domain.Event, error) {
	source, err := scanEvent(tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1 FOR UPDATE`, sourceID))
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	target, err := scanEvent(tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1 FOR UPDATE`, targetID))
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	// Move links in place: the unique source_item_id index forbids inserting a
	// second link before the source link is removed.
	_, err = tx.Exec(ctx, `
		UPDATE event_items ei SET event_id=$1, relation_type='merged', assigned_at=now()
		WHERE ei.event_id=$2
		  AND NOT EXISTS (
		    SELECT 1 FROM event_items t
		    WHERE t.event_id=$1 AND t.source_item_id=ei.source_item_id
		  )`, targetID, sourceID)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `
		UPDATE event_items t SET
		  cluster_confidence=GREATEST(COALESCE(t.cluster_confidence,0), COALESCE(s.cluster_confidence,0))
		FROM event_items s
		WHERE s.event_id=$2 AND t.event_id=$1 AND t.source_item_id=s.source_item_id`,
		targetID, sourceID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM event_items WHERE event_id=$1`, sourceID); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO event_entities(event_id, entity_type, canonical_name, confidence)
		SELECT $1, entity_type, canonical_name, confidence FROM event_entities WHERE event_id=$2
		ON CONFLICT DO NOTHING`, targetID, sourceID)
	if err != nil {
		return nil, err
	}
	// Preserve evidence and human-triaged opportunities from the merged event
	// before deleting it (otherwise ON DELETE CASCADE / SET NULL would drop them).
	_, err = tx.Exec(ctx, `
		UPDATE event_evidence ev SET event_id=$1
		WHERE ev.event_id=$2
		  AND (ev.source_item_id IS NULL OR NOT EXISTS (
		    SELECT 1 FROM event_evidence t
		    WHERE t.event_id=$1 AND t.source_item_id=ev.source_item_id AND t.evidence_type=ev.evidence_type
		  ))`, targetID, sourceID)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `
		UPDATE opportunities SET event_id=$1, updated_at=now()
		WHERE event_id=$2 AND status <> 'hypothesis'`, targetID, sourceID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM events WHERE id=$1`, sourceID); err != nil {
		return nil, err
	}
	keywords := mergeKeywords(source.Keywords, target.Keywords)
	_, err = tx.Exec(ctx, `
		UPDATE events SET
		  keywords=$2,
		  summary=COALESCE(summary,$3),
		  confidence=GREATEST(COALESCE(confidence,0), COALESCE($4,0)),
		  first_seen_at=LEAST(first_seen_at,$6),
		  last_seen_at=GREATEST(last_seen_at,$5),
		  current_version=current_version+1,
		  updated_at=now()
		WHERE id=$1`, targetID, string(jsonBytes(keywords)), source.Summary, source.Confidence, source.LastSeenAt, source.FirstSeenAt)
	if err != nil {
		return nil, err
	}
	if err := refreshEventStatsTx(ctx, tx, targetID, nil); err != nil {
		return nil, err
	}
	out, err := scanEvent(tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1`, targetID))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO event_versions(event_id, version, title, summary, status, change_type, details)
		VALUES($1,$2,$3,$4,$5,'merge',$6)`,
		out.ID, out.CurrentVersion, out.Title, out.Summary, out.Status, string(jsonBytes(map[string]any{
			"merged_event_id": source.ID, "merged_title": source.Title, "actor": actor, "reason": reason,
		}))); err != nil {
		return nil, err
	}
	return out, nil
}

// SplitEvent moves selected source items into a new event.
func (s *Store) SplitEvent(ctx context.Context, eventID uuid.UUID, itemIDs []uuid.UUID, newTitle, actor, reason string) (*domain.Event, error) {
	if len(itemIDs) == 0 {
		return nil, fmt.Errorf("%w: item_ids must not be empty", ErrConflict)
	}
	var out *domain.Event
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		source, err := scanEvent(tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1 FOR UPDATE`, eventID))
		if isNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var owned int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM event_items WHERE event_id=$1 AND source_item_id=ANY($2)`, eventID, itemIDs).Scan(&owned); err != nil {
			return err
		}
		if owned != len(itemIDs) {
			return fmt.Errorf("%w: some items do not belong to event", ErrConflict)
		}
		title := strings.TrimSpace(newTitle)
		if title == "" {
			title = "拆分：" + source.Title
		}
		newEvent, err := scanEvent(tx.QueryRow(ctx, `
			INSERT INTO events AS e(title, summary, category, language_group, region, keywords, status, confidence, first_seen_at, last_seen_at)
			VALUES($1,$2,$3,$4,$5,$6,'discovered',$7,now(),now())
			RETURNING `+eventCols,
			title, source.Summary, source.Category, source.LanguageGroup, source.Region,
			string(jsonBytes(source.Keywords)), 0.7))
		if err != nil {
			return err
		}
		// Reassign links in place; source_item_id is unique across events.
		_, err = tx.Exec(ctx, `
			UPDATE event_items SET event_id=$1, cluster_confidence=1.0,
			  algorithm_version='manual-split', relation_type='split', assigned_at=now()
			WHERE event_id=$2 AND source_item_id=ANY($3)`, newEvent.ID, eventID, itemIDs)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO event_entities(event_id, entity_type, canonical_name, confidence)
			SELECT $1, entity_type, canonical_name, confidence FROM event_entities WHERE event_id=$2
			ON CONFLICT DO NOTHING`, newEvent.ID, eventID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE events SET current_version=current_version+1, updated_at=now() WHERE id=$1`, eventID)
		if err != nil {
			return err
		}
		if err := refreshEventStatsTx(ctx, tx, eventID, nil); err != nil {
			return err
		}
		if err := refreshEventStatsTx(ctx, tx, newEvent.ID, nil); err != nil {
			return err
		}
		sourceUpdated, err := scanEvent(tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1`, eventID))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_versions(event_id, version, title, summary, status, change_type, details)
			VALUES($1,$2,$3,$4,$5,'split',$6)`,
			eventID, sourceUpdated.CurrentVersion, sourceUpdated.Title, sourceUpdated.Summary,
			sourceUpdated.Status, string(jsonBytes(map[string]any{
				"new_event_id": newEvent.ID, "item_ids": itemIDs, "actor": actor, "reason": reason,
			}))); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_versions(event_id, version, title, summary, status, change_type, details)
			VALUES($1,1,$2,$3,'discovered','split_create',$4)`,
			newEvent.ID, newEvent.Title, newEvent.Summary, string(jsonBytes(map[string]any{
				"source_event_id": eventID, "item_ids": itemIDs, "actor": actor,
			}))); err != nil {
			return err
		}
		out, err = scanEvent(tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1`, newEvent.ID))
		if err != nil {
			return err
		}
		return s.auditTx(ctx, tx, actor, "event.split", "event", eventID.String(), reason, map[string]any{
			"new_event_id": out.ID, "item_ids": itemIDs,
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ArchiveEvent marks an event as ignored/archived with an audit trail.
func (s *Store) ArchiveEvent(ctx context.Context, eventID uuid.UUID, actor, reason string) (*domain.Event, error) {
	var out *domain.Event
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `
			UPDATE events AS e SET status='archived', archived_at=now(),
			  current_version=current_version+1, updated_at=now()
			WHERE id=$1 RETURNING `+eventCols, eventID)
		ev, err := scanEvent(row)
		if isNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		out = ev
		if _, err := tx.Exec(ctx, `
			INSERT INTO event_versions(event_id, version, title, summary, status, change_type, details)
			VALUES($1,$2,$3,$4,$5,'archive',$6)`,
			ev.ID, ev.CurrentVersion, ev.Title, ev.Summary, ev.Status,
			string(jsonBytes(map[string]any{"actor": actor, "reason": reason}))); err != nil {
			return err
		}
		return s.auditTx(ctx, tx, actor, "event.archive", "event", eventID.String(), reason, nil)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetReview loads a single cluster review.
func (s *Store) GetReview(ctx context.Context, id uuid.UUID) (*domain.Review, error) {
	rows, err := s.queryReviews(ctx, `r.id=$1`, "", []any{id}, 1, false)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// ListReviews lists cluster reviews by status (empty means all).
func (s *Store) ListReviews(ctx context.Context, status string, limit int) ([]domain.Review, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := ""
	var args []any
	if status != "" {
		where = "r.status=$1"
		args = append(args, status)
	}
	return s.queryReviews(ctx, where, "", args, limit, false)
}

// queryReviews joins the item and candidate event title for display.
func (s *Store) queryReviews(ctx context.Context, where, _ string, args []any, limit int, forUpdate bool) ([]domain.Review, error) {
	q := `
		SELECT r.id, r.source_item_id, r.candidate_event_id, r.event_id, r.score,
		       r.components, r.status, r.reason, r.created_at, r.resolved_at,
		       r.resolved_by, r.resolution_note,
		       si.id, si.source_id, s.code, s.name, si.external_id, si.platform, si.title,
		       si.url, si.canonical_url_hash, si.summary, si.content_text, si.language,
		       si.published_at, si.collected_at, si.content_fingerprint, si.license_profile,
		       si.metadata, si.created_at, si.updated_at,
		       ce.title
		FROM cluster_reviews r
		JOIN source_items si ON si.id=r.source_item_id
		JOIN sources s ON s.id=si.source_id
		LEFT JOIN events ce ON ce.id=r.candidate_event_id`
	if where != "" {
		q += " WHERE " + where
	}
	q += fmt.Sprintf(" ORDER BY r.created_at DESC LIMIT %d", limit)
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Review
	for rows.Next() {
		var r domain.Review
		var comps, meta []byte
		var item domain.SourceItem
		var candidateTitle *string
		if err := rows.Scan(&r.ID, &r.SourceItemID, &r.CandidateEventID, &r.EventID,
			&r.Score, &comps, &r.Status, &r.Reason, &r.CreatedAt, &r.ResolvedAt,
			&r.ResolvedBy, &r.ResolutionNote,
			&item.ID, &item.SourceID, &item.SourceCode, &item.SourceName, &item.ExternalID,
			&item.Platform, &item.Title, &item.URL, &item.CanonicalURLHash, &item.Summary,
			&item.ContentText, &item.Language, &item.PublishedAt, &item.CollectedAt,
			&item.ContentFingerprint, &item.LicenseProfile, &meta, &item.CreatedAt,
			&item.UpdatedAt, &candidateTitle); err != nil {
			return nil, err
		}
		r.Components = json.RawMessage(comps)
		item.Metadata = json.RawMessage(meta)
		r.Item = &item
		r.CandidateTitle = candidateTitle
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateReview records a gray-zone clustering decision.
func (s *Store) CreateReview(ctx context.Context, itemID uuid.UUID, candidateEventID, autoEventID *uuid.UUID, score float64, components any, reason string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO cluster_reviews(source_item_id, candidate_event_id, event_id, score, components, reason)
		VALUES($1,$2,$3,$4,$5,$6)`,
		itemID, candidateEventID, autoEventID, score, string(jsonBytes(components)), nullIfEmpty(reason))
	return err
}

// ApproveReview links the item to the suggested event. If the collector created
// a conservative new event, that event is merged into the candidate.
func (s *Store) ApproveReview(ctx context.Context, reviewID uuid.UUID, actor, note string) (*domain.Event, error) {
	if actor == "" {
		actor = "reviewer"
	}
	var out *domain.Event
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var itemID, eventID uuid.UUID
		var candidateID *uuid.UUID
		var status string
		var score float64
		err := tx.QueryRow(ctx, `
			SELECT source_item_id, candidate_event_id, event_id, status, score
			FROM cluster_reviews WHERE id=$1 FOR UPDATE`, reviewID).
			Scan(&itemID, &candidateID, &eventID, &status, &score)
		if isNoRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return fmt.Errorf("%w: review already resolved", ErrConflict)
		}
		if candidateID == nil {
			return fmt.Errorf("%w: review has no candidate event", ErrConflict)
		}
		if eventID != uuid.Nil && eventID != *candidateID {
			if _, err := mergeEventsTx(ctx, tx, eventID, *candidateID, actor, "approved cluster review"); err != nil {
				return err
			}
		} else if eventID == uuid.Nil {
			if _, err := tx.Exec(ctx, `
				INSERT INTO event_items(event_id, source_item_id, cluster_confidence, algorithm_version, relation_type)
				VALUES($1,$2,$3,'manual-review','reviewed')
				ON CONFLICT (event_id, source_item_id) DO UPDATE SET
				  cluster_confidence=EXCLUDED.cluster_confidence,
				  algorithm_version=EXCLUDED.algorithm_version, relation_type='reviewed'`,
				*candidateID, itemID, score); err != nil {
				return err
			}
			if err := refreshEventStatsTx(ctx, tx, *candidateID, nil); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `
			UPDATE cluster_reviews SET status='approved', resolved_at=now(), resolved_by=$2,
			  resolution_note=NULLIF($3,'') WHERE id=$1`, reviewID, actor, note)
		if err != nil {
			return err
		}
		out, err = scanEvent(tx.QueryRow(ctx, `SELECT `+eventCols+` FROM events e WHERE e.id=$1`, *candidateID))
		if err != nil {
			return err
		}
		return s.auditTx(ctx, tx, actor, "cluster_review.approve", "cluster_review", reviewID.String(), note,
			map[string]any{"event_id": *candidateID, "source_item_id": itemID})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RejectReview records that the conservative new event was correct.
func (s *Store) RejectReview(ctx context.Context, reviewID uuid.UUID, actor, note string) error {
	if actor == "" {
		actor = "reviewer"
	}
	return s.withTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE cluster_reviews SET status='rejected', resolved_at=now(), resolved_by=$2,
			  resolution_note=NULLIF($3,'') WHERE id=$1 AND status='pending'`, reviewID, actor, note)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("%w: review not found or already resolved", ErrConflict)
		}
		return s.auditTx(ctx, tx, actor, "cluster_review.reject", "cluster_review", reviewID.String(), note, nil)
	})
}

func (s *Store) auditTx(ctx context.Context, tx pgx.Tx, actor, action, targetType, targetID, reason string, details any) error {
	if actor == "" {
		actor = "system"
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_logs(actor, action, target_type, target_id, reason, details)
		VALUES($1,$2,$3,$4,NULLIF($5,''),$6)`,
		actor, action, targetType, targetID, reason, string(jsonBytes(details)))
	return err
}
