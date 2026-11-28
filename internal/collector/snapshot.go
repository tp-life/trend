package collector

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/store"
	"github.com/tping/trendradar/internal/trend"
)

// Snapshotter computes and stores event heat snapshots.
type Snapshotter struct {
	store *store.Store
	log   *slog.Logger
	mu    sync.Mutex
	last  time.Time
}

// NewSnapshotter creates a snapshotter.
func NewSnapshotter(st *store.Store, log *slog.Logger) *Snapshotter {
	return &Snapshotter{store: st, log: log}
}

// RunDue runs at most once per interval unless force is true.
func (s *Snapshotter) RunDue(ctx context.Context, interval time.Duration, force bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !force && !s.last.IsZero() && time.Since(s.last) < interval {
		return 0, nil
	}
	n, err := s.run(ctx)
	if err == nil {
		s.last = time.Now()
	}
	return n, err
}

func (s *Snapshotter) run(ctx context.Context) (int, error) {
	now := time.Now().UTC()
	inputs, err := s.store.LoadTrendInputs(ctx, now.Add(-7*24*time.Hour), 2000)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, in := range inputs {
		history := make([]trend.Snapshot, 0, len(in.Snapshots))
		for _, h := range in.Snapshots {
			history = append(history, trend.Snapshot{
				CapturedAt: h.CapturedAt, HotScore: h.HotScore, RawHeat: h.RawHeat,
				Growth: h.Growth, ItemCount: h.ItemCount, SourceCount: h.SourceCount,
				DataQuality: h.DataQuality,
			})
		}
		items := make([]trend.Item, 0, len(in.Items))
		for _, it := range in.Items {
			items = append(items, trend.Item{
				SourceCode: it.SourceCode, PublishedAt: it.PublishedAt,
				CollectedAt: it.CollectedAt, Normalized: it.Normalized, Metrics: it.Metrics,
			})
		}
		result := trend.Compute(trend.Input{
			EventID: in.Event.ID, Title: in.Event.Title, EventStatus: in.Event.Status,
			FirstSeenAt: in.Event.FirstSeenAt, LastSeenAt: in.Event.LastSeenAt,
			Now: now, Items: items, History: history,
			EnabledSources: in.EnabledSources, HealthySources: in.HealthySources,
		})
		coverage, _ := json.Marshal(result.Coverage)
		snap := domain.EventSnapshot{
			EventID: in.Event.ID, CapturedAt: result.CapturedAt,
			HotScore: result.HotScore, TrendScore: result.TrendScore,
			Growth: result.Growth, Acceleration: result.Acceleration,
			AnomalyScore: result.AnomalyScore, SourceCount: result.SourceCount,
			ItemCount: result.ItemCount, Coverage: coverage, DataQuality: result.DataQuality,
			Status: result.Status, TrendLabel: result.TrendLabel,
		}
		if err := s.store.SaveSnapshot(ctx, snap); err != nil {
			s.log.Warn("save snapshot failed", "event_id", in.Event.ID, "error", err)
			continue
		}
		count++
	}
	if archived, err := s.store.ArchiveStaleEvents(ctx, now.Add(-7*24*time.Hour)); err == nil && archived > 0 {
		s.log.Info("archived stale events", "count", archived)
	}
	return count, nil
}

// SnapshotEvent computes and stores one event's snapshot immediately.
func (s *Snapshotter) SnapshotEvent(ctx context.Context, eventID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	inputs, err := s.store.LoadTrendInputsForEvent(ctx, eventID, now.Add(-7*24*time.Hour))
	if err != nil {
		return err
	}
	if len(inputs) == 0 {
		return nil
	}
	in := inputs[0]
	history := make([]trend.Snapshot, 0, len(in.Snapshots))
	for _, h := range in.Snapshots {
		history = append(history, trend.Snapshot{
			CapturedAt: h.CapturedAt, HotScore: h.HotScore, RawHeat: h.RawHeat,
			Growth: h.Growth, ItemCount: h.ItemCount, SourceCount: h.SourceCount,
			DataQuality: h.DataQuality,
		})
	}
	items := make([]trend.Item, 0, len(in.Items))
	for _, it := range in.Items {
		items = append(items, trend.Item{
			SourceCode: it.SourceCode, PublishedAt: it.PublishedAt,
			CollectedAt: it.CollectedAt, Normalized: it.Normalized, Metrics: it.Metrics,
		})
	}
	result := trend.Compute(trend.Input{
		EventID: in.Event.ID, Title: in.Event.Title, EventStatus: in.Event.Status,
		FirstSeenAt: in.Event.FirstSeenAt, LastSeenAt: in.Event.LastSeenAt,
		Now: now, Items: items, History: history,
		EnabledSources: in.EnabledSources, HealthySources: in.HealthySources,
	})
	coverage, _ := json.Marshal(result.Coverage)
	return s.store.SaveSnapshot(ctx, domain.EventSnapshot{
		EventID: eventID, CapturedAt: result.CapturedAt, HotScore: result.HotScore,
		TrendScore: result.TrendScore, Growth: result.Growth,
		Acceleration: result.Acceleration, AnomalyScore: result.AnomalyScore,
		SourceCount: result.SourceCount, ItemCount: result.ItemCount,
		Coverage: coverage, DataQuality: result.DataQuality,
		Status: result.Status, TrendLabel: result.TrendLabel,
	})
}
