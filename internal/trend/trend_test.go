package trend

import (
	"testing"
	"time"
)

func f(v float64) *float64 { return &v }

func baseInput(now time.Time) Input {
	return Input{
		EventStatus:    "discovered",
		FirstSeenAt:    now.Add(-2 * time.Hour),
		LastSeenAt:     now,
		Now:            now,
		EnabledSources: []string{"a", "b"},
		HealthySources: map[string]bool{"a": true, "b": true},
		Items: []Item{
			{SourceCode: "a", CollectedAt: now, Normalized: f(0.8)},
			{SourceCode: "a", CollectedAt: now, Normalized: f(0.6)},
		},
	}
}

func TestFirstSnapshotHasHeatButNoGrowth(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	res := Compute(baseInput(now))
	if res.DataQuality != "complete" {
		t.Fatalf("expected complete, got %s", res.DataQuality)
	}
	if res.HotScore == nil {
		t.Fatal("expected heat score on first snapshot")
	}
	if res.Growth != nil || res.TrendScore != nil {
		t.Fatal("growth and trend must be nil without a previous snapshot")
	}
	if res.TrendLabel != "new" {
		t.Fatalf("expected new label, got %s", res.TrendLabel)
	}
}

func TestGrowthAndRisingStatus(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	in := baseInput(now)
	in.History = []Snapshot{{
		CapturedAt: now.Add(-30 * time.Minute), HotScore: f(0.3), RawHeat: f(0.3),
		ItemCount: 1, SourceCount: 1, DataQuality: "complete",
	}}
	res := Compute(in)
	if res.Growth == nil {
		t.Fatalf("expected growth, coverage=%v", res.Coverage)
	}
	if *res.Growth <= 0.15 {
		t.Fatalf("expected strong growth, got %.2f", *res.Growth)
	}
	if res.Status != "rising" || res.TrendLabel != "rising" {
		t.Fatalf("expected rising, got status=%s label=%s", res.Status, res.TrendLabel)
	}
	if res.TrendScore == nil {
		t.Fatal("expected trend score")
	}
}

func TestUnhealthySourceIsMissingDataNotDecline(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	in := baseInput(now)
	in.HealthySources = map[string]bool{"a": false, "b": true}
	in.History = []Snapshot{{
		CapturedAt: now.Add(-30 * time.Minute), HotScore: f(0.9), RawHeat: f(0.9),
		ItemCount: 3, SourceCount: 2, DataQuality: "complete",
	}}
	res := Compute(in)
	if res.DataQuality != "partial" {
		t.Fatalf("expected partial data quality, got %s", res.DataQuality)
	}
	if res.Growth != nil || res.TrendScore != nil {
		t.Fatal("must not compute growth/decline from failed collection")
	}
	if res.TrendLabel != "data_insufficient" {
		t.Fatalf("expected data_insufficient, got %s", res.TrendLabel)
	}
	if res.Status != "discovered" {
		t.Fatalf("status must not become declining, got %s", res.Status)
	}
}

func TestInsufficientHistory(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	in := baseInput(now)
	in.History = []Snapshot{{
		CapturedAt: now.Add(-30 * time.Minute), HotScore: nil, ItemCount: 1,
		SourceCount: 1, DataQuality: "complete",
	}}
	res := Compute(in)
	if res.Growth != nil {
		t.Fatal("growth needs a previous heat value")
	}
	if res.TrendLabel != "insufficient_history" {
		t.Fatalf("expected insufficient_history, got %s", res.TrendLabel)
	}
}

func TestAnomalyWithRobustZ(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	in := baseInput(now)
	for i := 5; i > 0; i-- {
		in.History = append(in.History, Snapshot{
			CapturedAt: now.Add(-time.Duration(i) * 15 * time.Minute),
			HotScore:   f(0.2), RawHeat: f(0.2), ItemCount: 1, SourceCount: 1, DataQuality: "complete",
		})
	}
	in.Items = append(in.Items,
		Item{SourceCode: "a", CollectedAt: now, Normalized: f(0.9)},
		Item{SourceCode: "b", CollectedAt: now, Normalized: f(0.9)},
		Item{SourceCode: "b", CollectedAt: now, Normalized: f(0.9)},
	)
	res := Compute(in)
	if res.AnomalyScore == nil {
		t.Fatal("expected anomaly score with 5 history points")
	}
	if *res.AnomalyScore < 2.5 {
		t.Fatalf("expected anomaly spike, got %.2f", *res.AnomalyScore)
	}
	if res.Status != "rising" {
		t.Fatalf("expected rising via anomaly, got %s", res.Status)
	}
}

func TestNoMetricRenormalizesWeights(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	in := baseInput(now)
	for i := range in.Items {
		in.Items[i].Normalized = nil
	}
	res := Compute(in)
	if res.HotScore == nil {
		t.Fatal("heat should still be computed from coverage/persistence, with weights renormalized")
	}
	available, ok := res.Coverage["available_components"].(map[string]bool)
	if !ok {
		t.Fatalf("expected available_components in coverage, got %#v", res.Coverage)
	}
	if available["attention"] {
		t.Fatal("attention must be marked unavailable when no source metrics exist")
	}
}

func TestArchivedWhenStale(t *testing.T) {
	now := time.Date(2026, 1, 12, 12, 0, 0, 0, time.UTC)
	in := baseInput(now)
	in.LastSeenAt = now.Add(-8 * 24 * time.Hour)
	res := Compute(in)
	if res.Status != "archived" {
		t.Fatalf("expected archived, got %s", res.Status)
	}
}

func TestWikipediaStandaloneCappedBelowRadarThreshold(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	in := Input{
		Title:          "陈吉宁",
		EventStatus:    "discovered",
		FirstSeenAt:    now.Add(-1 * time.Hour),
		LastSeenAt:     now,
		Now:            now,
		EnabledSources: []string{"wikipedia", "hackernews", "github"},
		HealthySources: map[string]bool{"wikipedia": true, "hackernews": true, "github": true},
		Items: []Item{
			{SourceCode: "wikipedia", CollectedAt: now, Normalized: f(1.0)},
		},
	}
	res := Compute(in)
	if res.HotScore == nil {
		t.Fatal("expected hot score")
	}
	if *res.HotScore >= 0.45 {
		t.Fatalf("standalone wikipedia entry should stay below radar threshold 0.45, got %.3f", *res.HotScore)
	}
}

func TestBareEntityTitleDampenedForSingleNonHotlistSource(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	base := Input{
		Title:          "某人物词条",
		EventStatus:    "discovered",
		FirstSeenAt:    now.Add(-1 * time.Hour),
		LastSeenAt:     now,
		Now:            now,
		EnabledSources: []string{"rss", "github"},
		HealthySources: map[string]bool{"rss": true, "github": true},
		Items:          []Item{{SourceCode: "rss", CollectedAt: now, Normalized: f(1.0)}},
	}
	bare := base
	bare.Title = "明宣宗"
	resFull := Compute(base)
	resBare := Compute(bare)
	if resBare.HotScore == nil || resFull.HotScore == nil {
		t.Fatal("expected hot scores")
	}
	if *resBare.HotScore >= *resFull.HotScore {
		t.Fatalf("bare entity title (%.3f) should be dampened below full title (%.3f)", *resBare.HotScore, *resFull.HotScore)
	}
}

func TestMultiSourceConsensusOutranksSingleSource(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	single := Input{
		Title:          "某平台单来源热搜",
		EventStatus:    "discovered",
		FirstSeenAt:    now.Add(-30 * time.Minute),
		LastSeenAt:     now,
		Now:            now,
		EnabledSources: []string{"weibo", "baidu_hot", "36kr", "hackernews"},
		HealthySources: map[string]bool{"weibo": true, "baidu_hot": true, "36kr": true, "hackernews": true},
		Items:          []Item{{SourceCode: "hackernews", CollectedAt: now, Normalized: f(1.0), Metrics: map[string]float64{"score": 500, "comments": 300}}},
	}
	multi := single
	multi.Title = "央行调整大额存单起点"
	multi.Items = []Item{
		{SourceCode: "baidu_hot", CollectedAt: now, Normalized: f(0.8)},
		{SourceCode: "36kr", CollectedAt: now, Normalized: f(0.8)},
	}
	rSingle := Compute(single)
	rMulti := Compute(multi)
	if *rMulti.HotScore <= *rSingle.HotScore {
		t.Fatalf("2-source consensus (%.3f) must outrank 1-source item with comments (%.3f)", *rMulti.HotScore, *rSingle.HotScore)
	}
}

func TestBreakingNewsOutranksStaleNews(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	fresh := Input{
		Title:          "突发财经要闻",
		EventStatus:    "discovered",
		FirstSeenAt:    now.Add(-15 * time.Minute),
		LastSeenAt:     now.Add(-15 * time.Minute),
		Now:            now,
		EnabledSources: []string{"36kr", "cnbc"},
		HealthySources: map[string]bool{"36kr": true, "cnbc": true},
		Items:          []Item{{SourceCode: "36kr", CollectedAt: now.Add(-15 * time.Minute), Normalized: f(0.8)}},
	}
	stale := fresh
	stale.FirstSeenAt = now.Add(-24 * time.Hour)
	stale.LastSeenAt = now.Add(-24 * time.Hour)
	stale.Items = []Item{{SourceCode: "36kr", CollectedAt: now.Add(-24 * time.Hour), Normalized: f(0.8)}}

	rFresh := Compute(fresh)
	rStale := Compute(stale)
	if *rFresh.HotScore <= *rStale.HotScore {
		t.Fatalf("fresh news (%.3f) must outrank 24h-old news (%.3f)", *rFresh.HotScore, *rStale.HotScore)
	}
}
