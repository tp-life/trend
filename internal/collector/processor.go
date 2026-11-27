// Package collector orchestrates collection runs, clustering, enrichment and
// snapshots. Connectors stay isolated; this package owns retries, health and
// event assignment.
package collector

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/cluster"
	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/normalize"
	"github.com/tping/trendradar/internal/opportunity"
	"github.com/tping/trendradar/internal/sentiment"
	"github.com/tping/trendradar/internal/store"
)

// Processor assigns items to events and runs evidence-bound enrichment.
type Processor struct {
	store *store.Store
	senti *sentiment.Engine
	opps  *opportunity.Engine
	log   *slog.Logger
}

// NewProcessor builds the event processor.
func NewProcessor(st *store.Store, senti *sentiment.Engine, opps *opportunity.Engine, log *slog.Logger) *Processor {
	return &Processor{store: st, senti: senti, opps: opps, log: log}
}

// AssignResult describes the clustering outcome for one item.
type AssignResult struct {
	EventID       uuid.UUID
	Created       bool
	ReviewCreated bool
	Score         float64
}

// AssignItem clusters one normalized item into an event. Gray-zone matches
// conservatively create a new event and enqueue a human review.
func (p *Processor) AssignItem(ctx context.Context, itemID uuid.UUID, n normalize.Item) (AssignResult, error) {
	// Reprocessing an already-linked item must be idempotent. Without this
	// guard, a re-collected item that lands in a gray zone could be linked to a
	// second event and pollute counts.
	if existing, ok, err := p.store.EventForItem(ctx, itemID); err != nil {
		return AssignResult{}, fmt.Errorf("lookup existing event: %w", err)
	} else if ok {
		return AssignResult{EventID: existing}, nil
	}
	entityNames := make([]string, 0, len(n.Entities))
	for _, e := range n.Entities {
		entityNames = append(entityNames, e.Name)
	}
	candidates, err := p.store.FindCandidates(ctx, n.Title, n.Keywords, entityNames)
	if err != nil {
		return AssignResult{}, fmt.Errorf("candidate recall: %w", err)
	}
	itemFeatures := cluster.ItemFeatures{
		Title: n.Title, Tokens: n.Tokens, Keywords: n.Keywords, Entities: n.Entities,
		Locations: n.Locations, Actions: n.Actions,
		PublishedAt: n.PublishedAt, CollectedAt: n.CollectedAt,
	}

	var best *store.EventCandidate
	var bestBreakdown cluster.Breakdown
	for i := range candidates {
		c := &candidates[i]
		contentSeen := c.ContentLastSeenAt
		if contentSeen.IsZero() {
			contentSeen = c.Event.LastSeenAt
		}
		b := cluster.Score(itemFeatures, cluster.EventFeatures{
			Title: c.Event.Title, Keywords: c.Event.Keywords, Entities: c.Entities,
			LastSeenAt: contentSeen, TextSimilarity: c.TextSimilarity,
			KeywordOverlap: c.KeywordOverlap,
		})
		if best == nil || b.Score > bestBreakdown.Score {
			best = c
			bestBreakdown = b
		}
	}

	newEvent := func(confidence float64) (*domain.Event, error) {
		return p.store.CreateEventWithItem(ctx, store.NewEvent{
			Title:         n.Title,
			Summary:       derefOr(n.Summary, ""),
			Category:      n.Category,
			LanguageGroup: n.Language,
			Region:        n.Region,
			Keywords:      n.Keywords,
			Status:        "discovered",
			Confidence:    confidence,
			Entities:      n.Entities,
		}, itemID, confidence, cluster.AlgorithmVersion)
	}

	if best != nil {
		switch bestBreakdown.Decision {
		case cluster.DecisionAuto:
			ev, err := p.store.AssignItem(ctx, best.Event.ID, itemID, bestBreakdown.Score,
				cluster.AlgorithmVersion, n.Keywords, n.Entities)
			if err != nil {
				return AssignResult{}, fmt.Errorf("assign event: %w", err)
			}
			return AssignResult{EventID: ev.ID, Score: bestBreakdown.Score}, nil
		case cluster.DecisionReview:
			ev, err := newEvent(bestBreakdown.Score)
			if err != nil {
				return AssignResult{}, fmt.Errorf("create event after gray-zone match: %w", err)
			}
			candidateID := best.Event.ID
			if err := p.store.CreateReview(ctx, itemID, &candidateID, &ev.ID, bestBreakdown.Score,
				bestBreakdown, bestBreakdown.Explain()); err != nil {
				p.log.Warn("failed to create cluster review", "error", err, "item_id", itemID)
			}
			return AssignResult{EventID: ev.ID, Created: true, ReviewCreated: true, Score: bestBreakdown.Score}, nil
		}
	}

	ev, err := newEvent(1.0)
	if err != nil {
		return AssignResult{}, fmt.Errorf("create event: %w", err)
	}
	return AssignResult{EventID: ev.ID, Created: true}, nil
}

// EnrichEvent refreshes evidence, sentiment and opportunity hypotheses for an
// event. Failures are returned for logging but do not delete source content.
func (p *Processor) EnrichEvent(ctx context.Context, eventID uuid.UUID) error {
	ev, err := p.store.GetEvent(ctx, eventID)
	if err != nil {
		return err
	}
	if _, err := p.store.EnsureEvidenceForEvent(ctx, eventID); err != nil {
		return fmt.Errorf("ensure evidence: %w", err)
	}
	evidence, err := p.store.ListEvidence(ctx, eventID)
	if err != nil {
		return fmt.Errorf("list evidence: %w", err)
	}
	items, err := p.store.ListEventItems(ctx, eventID, 100)
	if err != nil {
		return fmt.Errorf("list event items: %w", err)
	}
	if len(items) == 0 {
		return nil
	}

	sentiItems := make([]sentiment.Item, 0, len(items))
	for _, it := range items {
		summary := ""
		if it.Summary != nil {
			summary = *it.Summary
		}
		sentiItems = append(sentiItems, sentiment.Item{
			ID: it.ID, SourceCode: it.SourceCode, Title: it.Title, Summary: summary,
		})
	}
	analysis := p.senti.Analyze(ctx, *ev, sentiItems)
	itemRecords := make([]store.SentimentRecord, 0, len(analysis.Items))
	for i, r := range analysis.Items {
		id := r.ItemID
		modelName := "lexicon"
		if analysis.Aggregate.ModelName != "" {
			modelName = analysis.Aggregate.ModelName
		}
		itemRecords = append(itemRecords, store.SentimentRecord{
			ItemID: &id, Label: r.Label, Confidence: r.Confidence, Aspects: r.Aspects,
			SampleCount: 1, SourceMix: map[string]int{sentiItems[i].SourceCode: 1},
			ModelName: modelName, ModelVersion: analysis.Aggregate.ModelVersion,
			PromptVersion: analysis.Aggregate.PromptVersion,
		})
	}
	agg := analysis.Aggregate
	aggregate := store.SentimentRecord{
		Label: agg.Label, Confidence: agg.Confidence, Aspects: agg.Aspects,
		SampleCount: agg.SampleCount, SourceMix: agg.SourceMix,
		ModelName: agg.ModelName, ModelVersion: agg.ModelVersion,
		PromptVersion: agg.PromptVersion,
	}
	if err := p.store.SaveEventSentiment(ctx, eventID, itemRecords, []store.SentimentRecord{aggregate}); err != nil {
		return fmt.Errorf("save sentiment: %w", err)
	}

	records := p.opps.Generate(opportunity.Input{Event: *ev, Items: items, Evidence: evidence})
	storeRecords := make([]store.OpportunityRecord, 0, len(records))
	for _, r := range records {
		storeRecords = append(storeRecords, store.OpportunityRecord{
			Opportunity: r.Opportunity, EvidenceIDs: r.EvidenceIDs,
		})
	}
	if err := p.store.ReplaceHypotheses(ctx, eventID, storeRecords); err != nil {
		return fmt.Errorf("save opportunities: %w", err)
	}
	return nil
}

func derefOr(v *string, def string) string {
	if v == nil || strings.TrimSpace(*v) == "" {
		return def
	}
	return *v
}
