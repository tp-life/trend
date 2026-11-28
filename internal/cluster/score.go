// Package cluster scores a new item against candidate events. The formula is
// the documented initial hypothesis (semantic 35%, entity 25%, time 20%,
// location 10%, action 10%) and must be calibrated against a labelled pair
// set. Conservative thresholds and hard negative features protect against
// merging merely similar headlines.
package cluster

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/normalize"
)

// AlgorithmVersion is stored with every event_items decision.
const AlgorithmVersion = "cluster-v2"

// Thresholds balance precision against cross-outlet recall for Chinese and
// bilingual news titles while preserving hard location/action conflict guards.
const (
	HighThreshold = 0.66
	GrayThreshold = 0.52
)

// Decision is the clustering outcome.
type Decision string

const (
	DecisionAuto   Decision = "auto"
	DecisionReview Decision = "review"
	DecisionNew    Decision = "new"
)

// ItemFeatures is the item side of the comparison.
type ItemFeatures struct {
	Title       string
	Tokens      []string
	Keywords    []string
	Entities    []normalize.Entity
	Locations   []string
	Actions     []string
	PublishedAt *time.Time
	CollectedAt time.Time
}

// EventFeatures is the candidate side of the comparison.
type EventFeatures struct {
	Title          string
	Keywords       []string
	Entities       []string
	LastSeenAt     time.Time
	TextSimilarity float64
	KeywordOverlap int
}

// Breakdown explains a score.
type Breakdown struct {
	Semantic     float64  `json:"semantic"`
	Entity       float64  `json:"entity"`
	Time         float64  `json:"time"`
	Location     float64  `json:"location"`
	Action       float64  `json:"action"`
	Score        float64  `json:"score"`
	HardConflict bool     `json:"hard_conflict"`
	Reason       string   `json:"reason,omitempty"`
	Decision     Decision `json:"decision"`
}

// Score compares an item to an event.
func Score(item ItemFeatures, event EventFeatures) Breakdown {
	eventTokens := normalize.Tokenize(event.Title + " " + strings.Join(event.Keywords, " "))
	itemTitleTokens := normalize.Tokenize(item.Title)
	eventTitleTokens := normalize.Tokenize(event.Title)
	allJaccard := jaccardSet(item.Tokens, eventTokens)
	titleJaccard := jaccardSet(itemTitleTokens, eventTitleTokens)
	// Containment (overlap coefficient) catches short hot-search tags matching
	// full-sentence news headlines from another outlet without over-penalizing
	// headline length differences.
	titleOverlap := overlapCoeff(itemTitleTokens, eventTitleTokens)
	titleLex := math.Max(titleJaccard, 0.85*titleOverlap)
	kwDenom := math.Max(1, math.Min(float64(len(item.Keywords)), 5))
	kwScore := clamp01(float64(event.KeywordOverlap) / kwDenom)
	semantic := clamp01(0.20*allJaccard + 0.35*titleLex + 0.25*clamp01(event.TextSimilarity) + 0.20*kwScore)
	// An identical normalized title is a strong, auditable signal. It still
	// cannot override location/action hard conflicts, and time proximity remains
	// part of the formula, so generic recurring titles are not blindly merged.
	if normalizedTitle(item.Title) == normalizedTitle(event.Title) && normalizedTitle(item.Title) != "" {
		semantic = 1
	}

	itemEntityNames := make([]string, 0, len(item.Entities))
	for _, e := range item.Entities {
		itemEntityNames = append(itemEntityNames, e.Name)
	}
	entity := overlapScore(itemEntityNames, event.Entities)

	itemLocations := append([]string(nil), item.Locations...)
	for _, e := range item.Entities {
		if e.Type == "location" {
			itemLocations = append(itemLocations, e.Name)
		}
	}
	eventLocations := normalize.ExtractLocations(event.Title)
	for _, name := range event.Entities {
		for _, loc := range normalize.ExtractLocations(name) {
			eventLocations = append(eventLocations, loc)
		}
	}
	location, locationConflict := categoricalScore(itemLocations, eventLocations)

	eventActions := normalize.ExtractActions(strings.ToLower(event.Title))
	action, actionConflict := categoricalScore(item.Actions, eventActions)

	var published time.Time
	if item.PublishedAt != nil {
		published = *item.PublishedAt
	} else {
		published = item.CollectedAt
	}
	timeScore := 0.5
	if !published.IsZero() && !event.LastSeenAt.IsZero() {
		hours := math.Abs(published.Sub(event.LastSeenAt).Hours())
		timeScore = clamp01(math.Exp(-hours / 48.0))
	}

	score := clamp01(0.35*semantic + 0.25*entity + 0.20*timeScore + 0.10*location + 0.10*action)
	hard := false
	var reasons []string
	if locationConflict {
		hard = true
		reasons = append(reasons, "different locations")
	}
	if actionConflict {
		hard = true
		reasons = append(reasons, "different actions")
	}
	if hard {
		score = math.Min(score, GrayThreshold-0.01)
	}
	b := Breakdown{
		Semantic: semantic, Entity: entity, Time: timeScore, Location: location,
		Action: action, Score: score, HardConflict: hard, Reason: strings.Join(reasons, "; "),
	}
	b.Decision = Decide(b.Score, b.HardConflict)
	return b
}

// Decide applies the conservative threshold policy.
func Decide(score float64, hardConflict bool) Decision {
	if hardConflict {
		return DecisionNew
	}
	if score >= HighThreshold {
		return DecisionAuto
	}
	if score >= GrayThreshold {
		return DecisionReview
	}
	return DecisionNew
}

// Explain is a human-readable summary stored in review rows.
func (b Breakdown) Explain() string {
	if b.Reason != "" {
		return fmt.Sprintf("semantic=%.2f entity=%.2f time=%.2f location=%.2f action=%.2f score=%.2f (%s)",
			b.Semantic, b.Entity, b.Time, b.Location, b.Action, b.Score, b.Reason)
	}
	return fmt.Sprintf("semantic=%.2f entity=%.2f time=%.2f location=%.2f action=%.2f score=%.2f",
		b.Semantic, b.Entity, b.Time, b.Location, b.Action, b.Score)
}

// overlapScore compares entity sets. If either side has no reliable entities,
// the signal is unknown for that pair and returns neutral (0.5). Only two
// non-empty, disjoint sets count as negative evidence.
func overlapScore(a, b []string) float64 {
	as := setLower(a)
	bs := setLower(b)
	if len(as) == 0 || len(bs) == 0 {
		return 0.5
	}
	inter := 0
	for k := range as {
		if bs[k] {
			inter++
		}
	}
	union := len(as) + len(bs) - inter
	if union == 0 {
		return 0.5
	}
	if inter == 0 {
		return 0
	}
	minLen := len(as)
	if len(bs) < minLen {
		minLen = len(bs)
	}
	jaccard := float64(inter) / float64(union)
	contain := float64(inter) / float64(minLen)
	return 0.5*jaccard + 0.5*contain
}

func normalizedTitle(v string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(v) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			(r >= 0x4e00 && r <= 0x9fff) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// categoricalScore returns an agreement score and whether two non-empty,
// disjoint sets represent a hard conflict.
func categoricalScore(a, b []string) (float64, bool) {
	as := setLower(a)
	bs := setLower(b)
	if len(as) == 0 || len(bs) == 0 {
		return 0.5, false
	}
	for k := range as {
		if bs[k] {
			return 1, false
		}
	}
	return 0, true
}

func overlapCoeff(a, b []string) float64 {
	as := setLower(a)
	bs := setLower(b)
	if len(as) == 0 || len(bs) == 0 {
		return 0
	}
	inter := 0
	for k := range as {
		if bs[k] {
			inter++
		}
	}
	denom := len(as)
	if len(bs) < denom {
		denom = len(bs)
	}
	if denom == 0 {
		return 0
	}
	return float64(inter) / float64(denom)
}

func jaccardSet(a, b []string) float64 {
	as := setLower(a)
	bs := setLower(b)
	if len(as) == 0 || len(bs) == 0 {
		return 0
	}
	inter := 0
	for k := range as {
		if bs[k] {
			inter++
		}
	}
	union := len(as) + len(bs) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func setLower(vals []string) map[string]bool {
	out := make(map[string]bool, len(vals))
	for _, v := range vals {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" {
			out[v] = true
		}
	}
	return out
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
