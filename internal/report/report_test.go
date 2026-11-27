package report

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
)

func TestGenerateKeepsFactsAndInferencesSeparate(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	withEvidence := domain.Event{
		ID: uuid.New(), Title: "Verified event", Status: "rising", SourceCount: 2,
		ItemCount: 3, LastSeenAt: start.Add(12 * time.Hour), HotScore: floatPtr(0.8),
		TrendLabel: strPtr("rising"),
	}
	withoutEvidence := domain.Event{
		ID: uuid.New(), Title: "Unverified event", Status: "discovered", SourceCount: 1,
		ItemCount: 1, LastSeenAt: start.Add(10 * time.Hour),
	}
	url := "https://example.com/item"
	evidence := domain.Evidence{
		ID: uuid.New(), EventID: withEvidence.ID, Claim: "Original report",
		EvidenceType: "support",
		Item:         &domain.SourceItem{SourceCode: "rss", URL: &url, Title: "item"},
	}
	opp := domain.Opportunity{
		ID: uuid.New(), Title: "Opportunity hypothesis", Status: "hypothesis",
		EvidenceCount: 1, TotalScore: floatPtr(0.6),
		Facts:       raw([]string{"fact one"}),
		Inferences:  raw([]string{"inference one"}),
		Suggestions: raw([]string{"suggestion one"}),
		Assumptions: raw([]string{"assumption"}),
		ValidationPlan: raw([]map[string]any{
			{"step": 1, "method": "interviews", "success_metric": "3 users"},
		}),
	}
	out := Generate(Dataset{
		ReportType: "daily", PeriodStart: start, PeriodEnd: end,
		GeneratedAt: start.Add(25 * time.Hour),
		Events: []EventData{
			{Event: withEvidence, Evidence: []domain.Evidence{evidence}},
			{Event: withoutEvidence},
		},
		Opportunities:  []domain.Opportunity{opp},
		Sources:        []domain.SourceHealth{{Code: "rss", Name: "RSS", Enabled: true, LastHealthStatus: "healthy"}},
		ItemsBySource:  map[string]int{"rss": 3},
		MissingSources: []string{"gdelt"},
	})
	if !strings.Contains(out.Markdown, "## 一、事实") || !strings.Contains(out.Markdown, "## 二、推断") || !strings.Contains(out.Markdown, "## 三、建议") {
		t.Fatal("expected fact/inference/suggestion sections")
	}
	factsSection := section(out.Markdown, "## 一、事实", "## 二、推断")
	if !strings.Contains(factsSection, withEvidence.Title) {
		t.Fatal("fact section must contain evidence-backed event")
	}
	if !strings.Contains(factsSection, "[E1]") || !strings.Contains(factsSection, url) {
		t.Fatal("fact bullet must cite evidence and source link")
	}
	if strings.Contains(factsSection, withoutEvidence.Title) {
		t.Fatal("event without evidence must not be presented as fact")
	}
	if !strings.Contains(out.Markdown, withoutEvidence.Title) {
		t.Fatal("unverified event should be listed in the unverified section")
	}
	if !strings.Contains(out.Markdown, "gdelt") || !strings.Contains(out.Markdown, "本期缺失") {
		t.Fatal("report must state missing sources")
	}
	if !strings.Contains(out.Markdown, "inference one") || !strings.Contains(out.Markdown, "suggestion one") {
		t.Fatal("inferences and suggestions must appear in their sections")
	}
	var coverage map[string]any
	if err := json.Unmarshal(out.Coverage, &coverage); err != nil {
		t.Fatalf("invalid coverage JSON: %v", err)
	}
	if coverage["event_count"].(float64) != 2 {
		t.Fatalf("unexpected coverage: %#v", coverage)
	}
}

func TestWeeklyTitle(t *testing.T) {
	end := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)
	out := Generate(Dataset{ReportType: "weekly", PeriodStart: end.Add(-7 * 24 * time.Hour), PeriodEnd: end})
	if !strings.Contains(out.Title, "每周趋势摘要") {
		t.Fatalf("unexpected title %q", out.Title)
	}
}

func TestIndustryReportStatesTopicScope(t *testing.T) {
	end := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)
	out := Generate(Dataset{
		ReportType: "industry", Topic: "AI",
		PeriodStart: end.Add(-7 * 24 * time.Hour), PeriodEnd: end,
	})
	if !strings.Contains(out.Title, "行业专题报告") || !strings.Contains(out.Title, "AI") {
		t.Fatalf("unexpected title %q", out.Title)
	}
	if !strings.Contains(out.Markdown, "专题口径") || !strings.Contains(out.Markdown, "启发式筛选") {
		t.Fatal("industry report must state its topic filter and limitation")
	}
	var coverage map[string]any
	if err := json.Unmarshal(out.Coverage, &coverage); err != nil {
		t.Fatal(err)
	}
	if coverage["topic"] != "AI" {
		t.Fatalf("unexpected coverage topic: %#v", coverage["topic"])
	}
}

func TestOpportunityBriefTitleAndScope(t *testing.T) {
	end := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)
	linked := domain.Event{ID: uuid.New(), Title: "Linked demand event", SourceCount: 2, LastSeenAt: end.Add(-time.Hour)}
	unlinked := domain.Event{ID: uuid.New(), Title: "Unrelated news event", SourceCount: 2, LastSeenAt: end.Add(-time.Hour)}
	opp := domain.Opportunity{
		ID: uuid.New(), EventID: &linked.ID, Title: "Linked hypothesis", EvidenceCount: 1,
	}
	out := Generate(Dataset{
		ReportType:  "opportunity",
		PeriodStart: end.Add(-7 * 24 * time.Hour), PeriodEnd: end,
		Events: []EventData{
			{Event: linked, Evidence: []domain.Evidence{{Claim: "linked evidence", EvidenceType: "support"}}},
			{Event: unlinked, Evidence: []domain.Evidence{{Claim: "unlinked evidence", EvidenceType: "support"}}},
		},
		Opportunities: []domain.Opportunity{opp},
	})
	if !strings.Contains(out.Title, "商业机会简报") {
		t.Fatalf("unexpected title %q", out.Title)
	}
	if !strings.Contains(out.Markdown, "简报口径") || !strings.Contains(out.Markdown, "不构成市场结论") {
		t.Fatal("opportunity brief must distinguish hypotheses from market conclusions")
	}
	facts := section(out.Markdown, "## 一、事实", "## 二、推断")
	if !strings.Contains(facts, linked.Title) {
		t.Fatal("hypothesis-linked event should be presented as a fact with evidence")
	}
	if strings.Contains(facts, unlinked.Title) {
		t.Fatal("event without a hypothesis must not enter the opportunity brief")
	}
}

func section(markdown, start, end string) string {
	i := strings.Index(markdown, start)
	if i < 0 {
		return ""
	}
	j := strings.Index(markdown[i:], end)
	if j < 0 {
		return markdown[i:]
	}
	return markdown[i : i+j]
}

func strPtr(s string) *string     { return &s }
func floatPtr(v float64) *float64 { return &v }
func raw(v any) json.RawMessage   { b, _ := json.Marshal(v); return b }
