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

// EnsureEvidenceForEvent creates one support evidence row per linked item,
// using the item's own title as the claim. It never fabricates evidence and is
// idempotent.
func (s *Store) EnsureEvidenceForEvent(ctx context.Context, eventID uuid.UUID) (int, error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO event_evidence(event_id, source_item_id, claim, evidence_type,
		                           source_independence_group, confidence)
		SELECT ei.event_id, ei.source_item_id, si.title, 'support', s.code, 0.6
		FROM event_items ei
		JOIN source_items si ON si.id=ei.source_item_id
		JOIN sources s ON s.id=si.source_id
		WHERE ei.event_id=$1
		  AND NOT EXISTS (
		    SELECT 1 FROM event_evidence ev
		    WHERE ev.event_id=ei.event_id AND ev.source_item_id=ei.source_item_id
		      AND ev.evidence_type='support'
		  )`, eventID)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// ListEvidence returns evidence rows with their source items.
func (s *Store) ListEvidence(ctx context.Context, eventID uuid.UUID) ([]domain.Evidence, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ev.id, ev.event_id, ev.source_item_id, ev.claim, ev.evidence_type,
		       ev.source_independence_group, ev.confidence, ev.created_at,
		       si.id, si.source_id, s.code, s.name, si.external_id, si.platform, si.title,
		       si.url, si.canonical_url_hash, si.summary, si.content_text, si.language,
		       si.published_at, si.collected_at, si.content_fingerprint, si.license_profile,
		       si.metadata, si.created_at, si.updated_at
		FROM event_evidence ev
		LEFT JOIN source_items si ON si.id=ev.source_item_id
		LEFT JOIN sources s ON s.id=si.source_id
		WHERE ev.event_id=$1 ORDER BY ev.created_at ASC`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Evidence
	for rows.Next() {
		var ev domain.Evidence
		var itemID, itemSourceID *uuid.UUID
		var code, name, externalID, platform, title, fingerprint, license *string
		var url, hash, summary, content, language *string
		var published, collected, itemCreated, itemUpdated *time.Time
		var meta []byte
		if err := rows.Scan(&ev.ID, &ev.EventID, &ev.SourceItemID, &ev.Claim,
			&ev.EvidenceType, &ev.SourceIndependenceGroup, &ev.Confidence, &ev.CreatedAt,
			&itemID, &itemSourceID, &code, &name, &externalID, &platform, &title,
			&url, &hash, &summary, &content, &language, &published, &collected,
			&fingerprint, &license, &meta, &itemCreated, &itemUpdated); err != nil {
			return nil, err
		}
		if itemID != nil {
			item := &domain.SourceItem{
				ID: *itemID, SourceID: derefUUID(itemSourceID),
				SourceCode: derefString(code), SourceName: derefString(name),
				ExternalID: derefString(externalID), Platform: derefString(platform),
				Title: derefString(title), URL: url, CanonicalURLHash: hash,
				Summary: summary, ContentText: content, Language: language,
				PublishedAt: published, CollectedAt: derefTime(collected),
				ContentFingerprint: derefString(fingerprint), LicenseProfile: derefString(license),
				Metadata: json.RawMessage(meta),
			}
			if itemCreated != nil {
				item.CreatedAt = *itemCreated
			}
			if itemUpdated != nil {
				item.UpdatedAt = *itemUpdated
			}
			ev.Item = item
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// SentimentRecord is one analysis row (per item or the event aggregate).
type SentimentRecord struct {
	ItemID        *uuid.UUID
	Label         string
	Confidence    float64
	Aspects       []string
	SampleCount   int
	SourceMix     map[string]int
	ModelName     string
	ModelVersion  string
	PromptVersion string
}

// SaveEventSentiment replaces the sentiment analysis for an event and marks it
// analyzed. Per-item rows retain traceability; the aggregate row has a NULL
// source_item_id.
func (s *Store) SaveEventSentiment(ctx context.Context, eventID uuid.UUID, items, aggregate []SentimentRecord) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sentiment_results WHERE event_id=$1`, eventID); err != nil {
			return err
		}
		insert := func(r SentimentRecord) error {
			sample := r.SampleCount
			if sample <= 0 {
				sample = 1
			}
			_, err := tx.Exec(ctx, `
				INSERT INTO sentiment_results(event_id, source_item_id, label, confidence,
				  aspects, sample_count, source_mix, model_name, model_version, prompt_version)
				VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),NULLIF($9,''),NULLIF($10,''))`,
				eventID, r.ItemID, r.Label, r.Confidence, string(jsonBytes(r.Aspects)),
				sample, string(jsonBytes(r.SourceMix)), r.ModelName, r.ModelVersion, r.PromptVersion)
			return err
		}
		for _, r := range items {
			if err := insert(r); err != nil {
				return err
			}
		}
		for _, r := range aggregate {
			if err := insert(r); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE events SET sentiment_updated_at=now() WHERE id=$1`, eventID)
		return err
	})
}

// GetEventSentiment returns the latest event-level aggregate.
func (s *Store) GetEventSentiment(ctx context.Context, eventID uuid.UUID) (*domain.Sentiment, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, event_id, source_item_id, label, confidence, aspects, sample_count,
		       source_mix, model_name, model_version, prompt_version, analyzed_at
		FROM sentiment_results
		WHERE event_id=$1 AND source_item_id IS NULL
		ORDER BY analyzed_at DESC LIMIT 1`, eventID)
	var out domain.Sentiment
	var aspects, mix []byte
	err := row.Scan(&out.ID, &out.EventID, &out.SourceItemID, &out.Label, &out.Confidence,
		&aspects, &out.SampleCount, &mix, &out.ModelName, &out.ModelVersion,
		&out.PromptVersion, &out.AnalyzedAt)
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out.Aspects = json.RawMessage(aspects)
	out.SourceMix = json.RawMessage(mix)
	return &out, nil
}

// EventsNeedingSentiment returns recent events without analysis newer than the
// last event update.
func (s *Store) EventsNeedingSentiment(ctx context.Context, since time.Time, limit int) ([]domain.Event, error) {
	return s.eventsNeeding(ctx, "sentiment_updated_at", since, limit)
}

// EventsNeedingOpportunities returns recent events without opportunity
// analysis newer than the last event update.
func (s *Store) EventsNeedingOpportunities(ctx context.Context, since time.Time, limit int) ([]domain.Event, error) {
	return s.eventsNeeding(ctx, "opportunity_updated_at", since, limit)
}

func (s *Store) eventsNeeding(ctx context.Context, column string, since time.Time, limit int) ([]domain.Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if column != "sentiment_updated_at" && column != "opportunity_updated_at" {
		return nil, fmt.Errorf("invalid analysis column")
	}
	q := `SELECT ` + eventCols + ` FROM events e
		WHERE e.last_seen_at >= $1 AND e.status <> 'archived'
		  AND (e.` + column + ` IS NULL OR e.` + column + ` < e.last_seen_at)
		ORDER BY e.last_seen_at DESC LIMIT $2`
	rows, err := s.pool.Query(ctx, q, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Event
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

// OpportunityRecord pairs a generated opportunity with supporting evidence.
type OpportunityRecord struct {
	Opportunity domain.Opportunity
	EvidenceIDs []uuid.UUID
}

// ReplaceHypotheses replaces generated (still hypothesis) opportunities for an
// event while preserving opportunities a human moved to validating/validated.
func (s *Store) ReplaceHypotheses(ctx context.Context, eventID uuid.UUID, records []OpportunityRecord) error {
	return s.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			DELETE FROM opportunities WHERE event_id=$1 AND status='hypothesis'`, eventID); err != nil {
			return err
		}
		for _, rec := range records {
			o := rec.Opportunity
			var id uuid.UUID
			err := tx.QueryRow(ctx, `
				INSERT INTO opportunities(event_id, title, target_segment, pain_point,
				  proposed_solution, feasibility_score, demand_score, growth_score,
				  competition_score, total_score, confidence, assumptions, validation_plan,
				  facts, inferences, suggestions, status, evidence_count)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
				RETURNING id`,
				eventID, o.Title, o.TargetSegment, o.PainPoint, o.ProposedSolution,
				o.FeasibilityScore, o.DemandScore, o.GrowthScore, o.CompetitionScore,
				o.TotalScore, o.Confidence, string(jsonBytes(o.Assumptions)),
				string(jsonBytes(o.ValidationPlan)), string(jsonBytes(o.Facts)),
				string(jsonBytes(o.Inferences)), string(jsonBytes(o.Suggestions)),
				o.Status, len(rec.EvidenceIDs)).Scan(&id)
			if err != nil {
				return err
			}
			for _, evidenceID := range rec.EvidenceIDs {
				if _, err := tx.Exec(ctx, `
					INSERT INTO opportunity_evidence(opportunity_id, evidence_id)
					VALUES($1,$2) ON CONFLICT DO NOTHING`, id, evidenceID); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(ctx, `
			UPDATE events SET opportunity_updated_at=now() WHERE id=$1`, eventID)
		return err
	})
}

// ListOpportunities returns ranked opportunities.
func (s *Store) ListOpportunities(ctx context.Context, limit int, minScore float64) ([]domain.Opportunity, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+opportunityCols+` FROM opportunities o
		WHERE o.total_score IS NULL OR o.total_score >= $1
		ORDER BY o.total_score DESC NULLS LAST, o.created_at DESC LIMIT $2`, minScore, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOpportunities(rows)
}

// ListOpportunitiesForEvent returns opportunities for one event.
func (s *Store) ListOpportunitiesForEvent(ctx context.Context, eventID uuid.UUID) ([]domain.Opportunity, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+opportunityCols+` FROM opportunities o
		WHERE o.event_id=$1 ORDER BY o.total_score DESC NULLS LAST`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanOpportunities(rows)
}

// GetOpportunity loads one opportunity with evidence.
func (s *Store) GetOpportunity(ctx context.Context, id uuid.UUID) (*domain.Opportunity, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+opportunityCols+` FROM opportunities o WHERE o.id=$1`, id)
	var o domain.Opportunity
	if err := scanOpportunity(row, &o); err != nil {
		if isNoRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &o, nil
}

// ListOpportunityEvidence returns evidence IDs and details for an opportunity.
func (s *Store) ListOpportunityEvidence(ctx context.Context, opportunityID uuid.UUID) ([]domain.Evidence, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT ev.id, ev.event_id, ev.source_item_id, ev.claim, ev.evidence_type,
		       ev.source_independence_group, ev.confidence, ev.created_at
		FROM opportunity_evidence oe JOIN event_evidence ev ON ev.id=oe.evidence_id
		WHERE oe.opportunity_id=$1`, opportunityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Evidence
	for rows.Next() {
		var ev domain.Evidence
		if err := rows.Scan(&ev.ID, &ev.EventID, &ev.SourceItemID, &ev.Claim,
			&ev.EvidenceType, &ev.SourceIndependenceGroup, &ev.Confidence, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

const opportunityCols = `o.id, o.event_id, o.title, o.target_segment, o.pain_point,
	o.proposed_solution, o.feasibility_score, o.demand_score, o.growth_score,
	o.competition_score, o.total_score, o.confidence, o.assumptions,
	o.validation_plan, o.facts, o.inferences, o.suggestions, o.status,
	o.evidence_count, o.created_at, o.updated_at`

func scanOpportunity(row interface{ Scan(...any) error }, o *domain.Opportunity) error {
	var assumptions, validation, facts, inferences, suggestions []byte
	err := row.Scan(&o.ID, &o.EventID, &o.Title, &o.TargetSegment, &o.PainPoint,
		&o.ProposedSolution, &o.FeasibilityScore, &o.DemandScore, &o.GrowthScore,
		&o.CompetitionScore, &o.TotalScore, &o.Confidence, &assumptions, &validation,
		&facts, &inferences, &suggestions, &o.Status, &o.EvidenceCount,
		&o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return err
	}
	o.Assumptions = json.RawMessage(assumptions)
	o.ValidationPlan = json.RawMessage(validation)
	o.Facts = json.RawMessage(facts)
	o.Inferences = json.RawMessage(inferences)
	o.Suggestions = json.RawMessage(suggestions)
	return nil
}

func scanOpportunities(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]domain.Opportunity, error) {
	var out []domain.Opportunity
	for rows.Next() {
		var o domain.Opportunity
		if err := scanOpportunity(rows, &o); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func derefUUID(v *uuid.UUID) uuid.UUID {
	if v == nil {
		return uuid.Nil
	}
	return *v
}

func derefTime(v *time.Time) time.Time {
	if v == nil {
		return time.Time{}
	}
	return *v
}
