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
