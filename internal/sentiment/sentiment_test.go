package sentiment

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		text  string
		label string
	}{
		{"short", "unknown"},
		{"The company reports record growth and strong success after launch", "positive"},
		{"The company faces a lawsuit after a massive failure and layoffs", "negative"},
		{"公司取得增长与成功，但面临失败与风险", "mixed"},
		{"A routine product update was published", "neutral"},
		{"The window was broken after the storm", "negative"},
	}
	for _, c := range cases {
		if got := Classify(c.text).Label; got != c.label {
			t.Errorf("Classify(%q) = %s, want %s", c.text, got, c.label)
		}
	}
}

func TestAnalyzeSmallSampleStaysUnknown(t *testing.T) {
	engine := New(nil)
	event := domain.Event{Title: "test"}
	items := []Item{
		{ID: uuid.New(), SourceCode: "a", Title: "Great success and growth"},
		{ID: uuid.New(), SourceCode: "b", Title: "Major failure and crisis"},
	}
	analysis := engine.Analyze(context.Background(), event, items)
	if analysis.Aggregate.Label != "unknown" {
		t.Fatalf("expected unknown for small sample, got %s", analysis.Aggregate.Label)
	}
	if analysis.Aggregate.SampleCount != 2 {
		t.Fatalf("expected sample count 2, got %d", analysis.Aggregate.SampleCount)
	}
	if analysis.Aggregate.SourceMix["a"] != 1 || analysis.Aggregate.Warning == "" {
		t.Fatalf("unexpected aggregate: %+v", analysis.Aggregate)
	}
}

func TestAnalyzeAggregate(t *testing.T) {
	engine := New(nil)
	event := domain.Event{Title: "test"}
	items := []Item{
		{ID: uuid.New(), SourceCode: "a", Title: "Record growth and success announced"},
		{ID: uuid.New(), SourceCode: "a", Title: "Improved results and strong progress"},
		{ID: uuid.New(), SourceCode: "b", Title: "Excellent launch and profitable growth"},
	}
	analysis := engine.Analyze(context.Background(), event, items)
	if analysis.Aggregate.Label != "positive" {
		t.Fatalf("expected positive aggregate, got %s", analysis.Aggregate.Label)
	}
	if analysis.Aggregate.ModelName != "lexicon" || analysis.Aggregate.ModelVersion != "v1" {
		t.Fatalf("model identity missing: %+v", analysis.Aggregate)
	}
	if len(analysis.Items) != 3 {
		t.Fatalf("expected per-item results, got %d", len(analysis.Items))
	}
}
