package opportunity

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
)

func evidenceSet(n int) []domain.Evidence {
	out := make([]domain.Evidence, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, domain.Evidence{
			ID: uuid.New(), EventID: uuid.New(), Claim: "source claim", EvidenceType: "support",
		})
	}
	return out
}

func TestGenerateRequiresDemandAndEvidence(t *testing.T) {
	engine := New()
	now := time.Now().UTC()
	event := domain.Event{
		ID: uuid.New(), Title: "Ask HN: Looking for an affordable alternative to spreadsheets?",
		SourceCount: 2, ItemCount: 3, LastSeenAt: now, Category: strPtr("tech"),
	}
	items := []domain.SourceItem{
		{ID: uuid.New(), SourceCode: "hackernews", Title: "Ask HN: Looking for an affordable alternative to spreadsheets?", Summary: strPtr("I need a recommendation for a simpler workflow")},
	}

	if got := engine.Generate(Input{Event: event, Items: items}); len(got) != 0 {
		t.Fatal("opportunity must not be created without evidence")
	}

	noDemand := event
	noDemand.Title = "Routine quarterly report published"
	noDemandItems := []domain.SourceItem{{ID: uuid.New(), SourceCode: "rss", Title: noDemand.Title}}
	if got := engine.Generate(Input{Event: noDemand, Items: noDemandItems, Evidence: evidenceSet(2)}); len(got) != 0 {
		t.Fatal("opportunity must not be created without demand signals")
	}

	records := engine.Generate(Input{Event: event, Items: items, Evidence: evidenceSet(2)})
	if len(records) != 1 {
		t.Fatalf("expected one opportunity, got %d", len(records))
	}
	record := records[0]
	if record.Opportunity.Status != "hypothesis" {
		t.Fatalf("expected hypothesis status, got %s", record.Opportunity.Status)
	}
	if len(record.EvidenceIDs) == 0 {
		t.Fatal("opportunity must link evidence")
	}
	if len(record.Opportunity.Facts) == 0 || len(record.Opportunity.Inferences) == 0 || len(record.Opportunity.Suggestions) == 0 {
		t.Fatal("facts, inferences and suggestions must be separated")
	}
	var facts []string
	if err := json.Unmarshal(record.Opportunity.Facts, &facts); err != nil || len(facts) == 0 {
		t.Fatalf("invalid facts JSON: %v", err)
	}
	if record.Opportunity.TotalScore == nil || record.Opportunity.Confidence == nil {
		t.Fatal("expected scores")
	}
}

func TestAcademicRecommendationTitleIsNotDemand(t *testing.T) {
	hits, _, weight := DetectDemand([]string{
		"Benchmarking LLM Next-Step Recommendations with Knowledge Space Theory. " +
			"Abstract: we evaluate recommendation models and their needs.",
	})
	if weight >= 4 {
		t.Fatalf("academic recommendation usage must not pass threshold: hits=%v weight=%d", hits, weight)
	}
}

func TestResearchPaperOnlyYieldsNoOpportunity(t *testing.T) {
	engine := New()
	now := time.Now().UTC()
	paperURL := "https://arxiv.org/abs/2601.00001"
	meta, _ := json.Marshal(map[string]any{"feed_title": "cs.AI updates on arXiv.org"})
	paper := domain.SourceItem{
		ID: uuid.New(), SourceCode: "rss", Title: "A method that needs an alternative for expensive tools",
		URL: &paperURL, Metadata: meta,
	}
	event := domain.Event{
		ID: uuid.New(), Title: paper.Title, SourceCount: 1, ItemCount: 1,
		LastSeenAt: now, Category: strPtr("tech"),
	}
	evidence := []domain.Evidence{{
		ID: uuid.New(), EventID: event.ID, Claim: paper.Title, EvidenceType: "support", Item: &paper,
	}}
	if got := engine.Generate(Input{Event: event, Items: []domain.SourceItem{paper}, Evidence: evidence}); len(got) != 0 {
		t.Fatalf("research paper abstracts must not become opportunities, got %d", len(got))
	}
}

func TestSoftwareDoesNotTriggerWarOrGenericNeed(t *testing.T) {
	hits, _, weight := DetectDemand([]string{"The software needs an alternative deployment model"})
	if weight >= 4 {
		t.Fatalf("generic technical phrasing must stay below threshold: hits=%v weight=%d", hits, weight)
	}
}

func TestDetectDemandThresholdHelpers(t *testing.T) {
	hits, question, weight := DetectDemand([]string{"I need a better tool for this"})
	if len(hits) == 0 || weight >= 3 || question {
		t.Fatalf("generic single signal should not pass threshold: hits=%v weight=%d question=%v", hits, weight, question)
	}
	hits, question, weight = DetectDemand([]string{"Looking for an alternative, any recommendations for a cheaper tool?"})
	if len(hits) < 2 || weight < 4 || !question {
		t.Fatalf("strong demand should pass: hits=%v weight=%d question=%v", hits, weight, question)
	}
}
