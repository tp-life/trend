package cluster

import (
	"testing"
	"time"

	"github.com/tping/trendradar/internal/normalize"
)

func TestSameEventScoresAuto(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	published := now.Add(-2 * time.Hour)
	title := "OpenAI launches GPT-6 model"
	item := ItemFeatures{
		Title: title, Tokens: normalize.Tokenize(title),
		Entities: []normalize.Entity{{Type: "organization", Name: "OpenAI", Confidence: 0.7}},
		Actions:  []string{"launch"}, PublishedAt: &published, CollectedAt: now,
	}
	b := Score(item, EventFeatures{
		Title: title, Keywords: normalize.Keywords(title, normalize.Tokenize(title), 8),
		Entities: []string{"OpenAI"}, LastSeenAt: published.Add(time.Hour),
		TextSimilarity: 0.95, KeywordOverlap: 4,
	})
	if b.Decision != DecisionAuto {
		t.Fatalf("expected auto decision, got %s (%s)", b.Decision, b.Explain())
	}
	if b.Score < HighThreshold {
		t.Fatalf("expected score >= high threshold, got %.3f", b.Score)
	}
}

func TestParaphrasedTitleSameEvent(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	published := now.Add(-2 * time.Hour)
	item := ItemFeatures{
		Title:       "OpenAI unveils GPT-6, a new AI model",
		Tokens:      normalize.Tokenize("OpenAI unveils GPT-6, a new AI model"),
		Entities:    []normalize.Entity{{Type: "mention", Name: "OpenAI", Confidence: 0.6}},
		PublishedAt: &published, CollectedAt: now,
	}
	b := Score(item, EventFeatures{
		Title:    "OpenAI launches GPT-6 AI model",
		Keywords: normalize.Keywords("OpenAI launches GPT-6 AI model", normalize.Tokenize("OpenAI launches GPT-6 AI model"), 8),
		Entities: []string{"OpenAI"}, LastSeenAt: published.Add(time.Hour),
		TextSimilarity: 0.7, KeywordOverlap: 3,
	})
	if b.Decision == DecisionNew {
		t.Fatalf("paraphrased same event should be recalled, got new (%s)", b.Explain())
	}
}

func TestLocationConflictForcesNewEvent(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	published := now.Add(-1 * time.Hour)
	item := ItemFeatures{
		Title: "北京发布新的交通政策", Tokens: normalize.Tokenize("北京发布新的交通政策"),
		Locations: []string{"北京"}, Actions: []string{"launch"},
		PublishedAt: &published, CollectedAt: now,
	}
	b := Score(item, EventFeatures{
		Title: "上海发布新的交通政策", LastSeenAt: published,
		TextSimilarity: 0.95, KeywordOverlap: 5,
	})
	if !b.HardConflict {
		t.Fatalf("expected hard location conflict: %s", b.Explain())
	}
	if b.Decision != DecisionNew {
		t.Fatalf("expected new event decision, got %s", b.Decision)
	}
	if b.Score >= GrayThreshold {
		t.Fatalf("hard conflict score must be below gray threshold, got %.3f", b.Score)
	}
}

func TestDecideThresholds(t *testing.T) {
	cases := []struct {
		score  float64
		hard   bool
		expect Decision
	}{
		{0.9, false, DecisionAuto},
		{HighThreshold, false, DecisionAuto},
		{0.6, false, DecisionReview},
		{GrayThreshold, false, DecisionReview},
		{0.4, false, DecisionNew},
		{0.99, true, DecisionNew},
	}
	for _, c := range cases {
		if got := Decide(c.score, c.hard); got != c.expect {
			t.Errorf("Decide(%.2f,%v) = %s, want %s", c.score, c.hard, got, c.expect)
		}
	}
}

func TestUnknownFeaturesAreNeutralNotProof(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	item := ItemFeatures{Title: "one two three", Tokens: normalize.Tokenize("one two three"), CollectedAt: now}
	b := Score(item, EventFeatures{Title: "alpha beta gamma", LastSeenAt: now})
	if b.Entity != 0.5 || b.Location != 0.5 || b.Action != 0.5 {
		t.Fatalf("unknown categorical features should be neutral: %s", b.Explain())
	}
}

func TestChineseCrossOutletHeadlineClustersAuto(t *testing.T) {
	now := time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC)
	published := now.Add(-30 * time.Minute)
	titleA := "个人认购大额存单起点调整为10万元"
	titleB := "央行发布大额存单管理办法征求意见稿，个人认购大额存单起点调整为10万元"
	tokA := normalize.Tokenize(titleA)
	kwA := normalize.Keywords(titleA, tokA, 8)
	tokB := normalize.Tokenize(titleB)
	kwB := normalize.Keywords(titleB, tokB, 8)
	entsA := normalize.ExtractEntities(titleA)
	entsB := normalize.ExtractEntities(titleB)
	entNamesB := make([]string, 0, len(entsB))
	for _, e := range entsB {
		entNamesB = append(entNamesB, e.Name)
	}
	b := Score(ItemFeatures{
		Title: titleA, Tokens: tokA, Keywords: kwA, Entities: entsA,
		PublishedAt: &published, CollectedAt: now,
	}, EventFeatures{
		Title: titleB, Keywords: kwB, Entities: entNamesB,
		LastSeenAt: now, TextSimilarity: 0.45, KeywordOverlap: 4,
	})
	if b.Decision != DecisionAuto {
		t.Fatalf("expected Chinese cross-outlet headlines to auto-cluster, got %s (%s)", b.Decision, b.Explain())
	}
}
