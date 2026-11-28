// Package trend computes event heat and trend signals. It is deliberately
// pure: callers supply items, health and history, which makes the data-quality
// rules testable. A failed collection is treated as missing data, never as a
// decline in popularity.
package trend

import (
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

// Item is one event-linked source item signal.
type Item struct {
	SourceCode  string
	PublishedAt *time.Time
	CollectedAt time.Time
	Normalized  *float64 // within-source percentile, 0..1
	Metrics     map[string]float64
}

// Snapshot is the historical state needed for growth and anomaly detection.
// RawHeat excludes the growth component so successive values are comparable.
type Snapshot struct {
	CapturedAt  time.Time
	HotScore    *float64
	RawHeat     *float64
	Growth      *float64
	ItemCount   int
	SourceCount int
	DataQuality string
}

// Input is one event's computation input.
type Input struct {
	EventID        uuid.UUID
	Title          string
	EventStatus    string
	FirstSeenAt    time.Time
	LastSeenAt     time.Time
	Now            time.Time
	Items          []Item
	History        []Snapshot
	EnabledSources []string
	// HealthySources maps source code to whether its last collection run
	// succeeded recently. A missing entry is treated as unhealthy for safety.
	HealthySources map[string]bool
}

// Result is the computed snapshot and derived event state.
type Result struct {
	CapturedAt   time.Time
	HotScore     *float64
	RawHeat      *float64
	TrendScore   *float64
	Growth       *float64
	Acceleration *float64
	AnomalyScore *float64
	SourceCount  int
	ItemCount    int
	DataQuality  string
	Status       string
	TrendLabel   string
	Coverage     map[string]any
}

const (
	weightCrossSource = 0.32
	weightAttention   = 0.30
	weightFreshness   = 0.23
	weightGrowth      = 0.15
)

// Compute evaluates one event. It never returns a negative growth when source
// health is unknown or failing: in that case growth/trend values are nil and
// the label is "data_insufficient".
func Compute(in Input) Result {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	capturedAt := now.UTC().Truncate(5 * time.Minute)
	res := Result{
		CapturedAt:  capturedAt,
		Status:      in.EventStatus,
		TrendLabel:  "discovered",
		DataQuality: "complete",
	}
	if res.Status == "" {
		res.Status = "discovered"
	}

	// Normalize history: only complete snapshots before this bucket are usable.
	history := make([]Snapshot, 0, len(in.History))
	for _, h := range in.History {
		if h.CapturedAt.Before(capturedAt) {
			history = append(history, h)
		}
	}
	sort.Slice(history, func(i, j int) bool { return history[i].CapturedAt.Before(history[j].CapturedAt) })

	sourceCounts := map[string]int{}
	latestCollected := time.Time{}
	for _, it := range in.Items {
		sourceCounts[it.SourceCode]++
		c := it.CollectedAt
		if it.PublishedAt != nil && it.PublishedAt.After(c) {
			c = *it.PublishedAt
		}
		if c.After(latestCollected) {
			latestCollected = c
		}
	}
	res.ItemCount = len(in.Items)
	res.SourceCount = len(sourceCounts)

	// Data quality is about collection coverage. A source with an unknown or
	// failed health state makes this snapshot partial.
	unhealthy := []string{}
	for code := range sourceCounts {
		healthy, ok := in.HealthySources[code]
		if !ok || !healthy {
			unhealthy = append(unhealthy, code)
		}
	}
	sort.Strings(unhealthy)
	if res.ItemCount == 0 {
		res.DataQuality = "insufficient_data"
	} else if len(unhealthy) > 0 {
		res.DataQuality = "partial"
	}

	// Cross-source consensus is the strongest platform-neutral hotspot signal:
	// an event covered by 2+ independent news/hotlist sources outranks single-
	// source items regardless of platform-specific metrics.
	crossSourceScore := crossSourceStrength(res.SourceCount, res.ItemCount)

	// Within-source normalized attention (percentile within each source's own
	// rank/score distribution). No platform-specific interaction bonus is added
	// so social/community sources with comment counts cannot systematically drown
	// out mainstream news outlets or hot-search boards.
	attention, attentionOK := avgNormalized(in.Items, func(it Item) bool { return it.Normalized != nil })

	// Recency / freshness rewards breaking news instead of penalizing it:
	// fresh events (0-2h) score near 1.0 and naturally decay over 24-48h.
	refTime := in.LastSeenAt
	if latestCollected.After(refTime) {
		refTime = latestCollected
	}
	if refTime.IsZero() {
		refTime = now
	}
	ageHours := now.Sub(refTime).Hours()
	if ageHours < 0 {
		ageHours = 0
	}
	freshnessScore := clamp01(math.Exp(-ageHours / 24.0))

	// Growth is only computed from a previous complete snapshot.
	var previous *Snapshot
	if n := len(history); n > 0 {
		previous = &history[n-1]
	}
	growthOK := false
	if res.DataQuality == "complete" && previous != nil && previous.HotScore != nil && previous.DataQuality == "complete" {
		growthOK = true
	}

	components := []struct {
		weight float64
		value  float64
		ok     bool
	}{
		{weightCrossSource, crossSourceScore, true},
		{weightAttention, attention, attentionOK},
		{weightFreshness, freshnessScore, true},
	}
	if growthOK {
		components = append(components, struct {
			weight float64
			value  float64
			ok     bool
		}{weightGrowth, 0, false})
	}

	hot := func(growthVal *float64) *float64 {
		comps := make([]struct {
			weight float64
			value  float64
			ok     bool
		}, 0, 5)
		sumW, sum := 0.0, 0.0
		for _, c := range components {
			if c.weight == weightGrowth {
				if growthVal == nil {
					continue
				}
				comps = append(comps, struct {
					weight float64
					value  float64
					ok     bool
				}{weightGrowth, clamp01(0.5 + *growthVal/2), true})
				continue
			}
			if !c.ok {
				continue
			}
			comps = append(comps, c)
		}
		for _, c := range comps {
			sumW += c.weight
			sum += c.weight * c.value
		}
		if sumW == 0 {
			return nil
		}
		v := sum / sumW
		return &v
	}

	var growth, acceleration *float64
	applyQuality := func(raw *float64) *float64 {
		if raw == nil {
			return nil
		}
		v := *raw
		// Standalone encyclopedia traffic (Wikipedia Pageviews without
		// corroboration from any news or hot-list source) is a reference signal,
		// not a standalone breaking hotspot.
		if res.SourceCount == 1 && sourceCounts["wikipedia"] > 0 {
			if v > 0.34 {
				v = 0.34
			}
		} else if res.SourceCount == 1 && res.ItemCount == 1 && !isHotlistSourceMap(sourceCounts) && isBareEntityTitle(in.Title) {
			// Dampen bare 2-4 CJK character person/term headwords from non-hotlist
			// sources when there is no cross-source corroboration.
			v *= 0.55
		}
		if !in.LastSeenAt.IsZero() {
			if ageHours := now.Sub(in.LastSeenAt).Hours(); ageHours > 36 {
				v *= math.Exp(-(ageHours - 36) / 48.0)
			}
		}
		v = clamp01(v)
		return &v
	}

	baseHot := applyQuality(hot(nil))
	res.RawHeat = baseHot
	if growthOK && baseHot != nil {
		prevRaw := previous.HotScore
		if previous.RawHeat != nil {
			prevRaw = previous.RawHeat
		}
		g := (*baseHot - *prevRaw) / math.Max(*prevRaw, 0.05)
		growth = &g
		if previous.Growth != nil {
			a := g - *previous.Growth
			acceleration = &a
		}
	}
	res.Growth = growth
	res.Acceleration = acceleration
	res.HotScore = applyQuality(hot(growth))

	// Anomaly detection uses item counts; robust z requires enough history.
	res.AnomalyScore = robustZ(historyValues(history), res.ItemCount)

	if res.DataQuality != "complete" {
		// Missing source data: do not assert growth, acceleration or decline.
		res.Growth = nil
		res.Acceleration = nil
		res.TrendScore = nil
		res.TrendLabel = "data_insufficient"
		res.Status = in.EventStatus
		if res.Status == "" {
			res.Status = "discovered"
		}
		res.Coverage = coverageMap(in, sourceCounts, unhealthy, res, nil)
		return res
	}

	// Trend score needs growth and at least two historical points.
	if len(history) >= 1 && growth != nil {
		trendScore := 0.65*clamp01(0.5+(*growth)/2) + 0.15*crossSourceScore
		if res.AnomalyScore != nil {
			trendScore += 0.20 * clamp01(math.Max(*res.AnomalyScore, 0)/3)
		} else {
			trendScore = (trendScore) / 0.8
		}
		trendScore = clamp01(trendScore)
		res.TrendScore = &trendScore

		prevGrowth := 0.0
		if previous != nil && previous.Growth != nil {
			prevGrowth = *previous.Growth
		}
		switch {
		case *growth > 0.15 || (res.AnomalyScore != nil && *res.AnomalyScore >= 2.5):
			res.TrendLabel = "rising"
			res.Status = "rising"
		case *growth < -0.10:
			res.TrendLabel = "declining"
			res.Status = "declining"
		case prevGrowth > 0.15 && *growth <= 0.05:
			res.TrendLabel = "peak"
			res.Status = "peak"
		default:
			res.TrendLabel = "steady"
		}
	} else if len(history) == 0 {
		res.TrendLabel = "new"
	} else {
		res.TrendLabel = "insufficient_history"
	}

	if !in.LastSeenAt.IsZero() && now.Sub(in.LastSeenAt) > 7*24*time.Hour {
		res.Status = "archived"
	}
	res.Coverage = coverageMap(in, sourceCounts, unhealthy, res, map[string]bool{
		"attention": attentionOK, "freshness": true, "cross_source": true,
	})
	return res
}

func crossSourceStrength(sourceCount, itemCount int) float64 {
	var base float64
	switch {
	case sourceCount <= 0:
		base = 0
	case sourceCount == 1:
		base = 0.22
	case sourceCount == 2:
		base = 0.68
	case sourceCount == 3:
		base = 0.86
	default:
		base = 1.0
	}
	if itemCount >= 2 {
		base += 0.06
	}
	return clamp01(base)
}

func avgNormalized(items []Item, filter func(Item) bool) (float64, bool) {
	sum, n := 0.0, 0
	for _, it := range items {
		if !filter(it) {
			continue
		}
		sum += clamp01(*it.Normalized)
		n++
	}
	if n == 0 {
		return 0, false
	}
	return sum / float64(n), true
}

func historyValues(history []Snapshot) []float64 {
	vals := make([]float64, 0, len(history))
	for _, h := range history {
		vals = append(vals, float64(h.ItemCount))
	}
	return vals
}

// robustZ returns (x - median) / (1.4826 * MAD). Fewer than five historical
// points yield nil ("data insufficient").
func robustZ(values []float64, x int) *float64 {
	if len(values) < 5 {
		return nil
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	median := percentile(sorted, 0.5)
	devs := make([]float64, len(sorted))
	for i, v := range sorted {
		devs[i] = math.Abs(v - median)
	}
	sort.Float64s(devs)
	mad := percentile(devs, 0.5)
	z := 0.0
	if mad > 0 {
		z = (float64(x) - median) / (1.4826 * mad)
	} else if float64(x) > median {
		z = 3
	}
	z = math.Max(-5, math.Min(10, z))
	return &z
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := p * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func clamp01(v float64) float64 {
	return math.Max(0, math.Min(1, v))
}

func isHotlistSourceMap(counts map[string]int) bool {
	for code := range counts {
		switch code {
		case "weibo", "baidu_hot", "zhihu", "douyin", "xiaohongshu",
			"weibo_socialtoai", "zhihu_socialtoai", "douyin_socialtoai", "xiaohongshu_socialtoai":
			return true
		}
	}
	return false
}

// isBareEntityTitle detects short standalone encyclopedia/person-name entries
// (e.g. "陈吉宁", "明宣宗", "蔡英文", "黎曼猜想") that lack event context.
func isBareEntityTitle(title string) bool {
	t := strings.TrimSpace(title)
	if t == "" {
		return false
	}
	runes := []rune(t)
	if len(runes) < 2 || len(runes) > 4 {
		return false
	}
	for _, r := range runes {
		if !unicode.Is(unicode.Han, r) && r != '·' && r != '・' {
			return false
		}
	}
	return true
}

func coverageMap(in Input, counts map[string]int, unhealthy []string, res Result, available map[string]bool) map[string]any {
	sourceCounts := make(map[string]int, len(counts))
	for k, v := range counts {
		sourceCounts[k] = v
	}
	missing := make([]string, 0)
	for _, code := range in.EnabledSources {
		if counts[code] == 0 {
			missing = append(missing, code)
		}
	}
	sort.Strings(missing)
	out := map[string]any{
		"source_items":      sourceCounts,
		"enabled_sources":   in.EnabledSources,
		"missing_sources":   missing,
		"unhealthy_sources": unhealthy,
		"data_quality":      res.DataQuality,
	}
	if res.RawHeat != nil {
		out["raw_heat"] = *res.RawHeat
	}
	if available != nil {
		out["available_components"] = available
	}
	return out
}
