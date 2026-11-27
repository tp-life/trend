// Package opportunity extracts evidence-bound commercial hypotheses from
// events. It is deterministic and deliberately conservative: it only creates an
// opportunity when demand/question signals exist and at least one evidence item
// is available. Facts, inferences and suggestions are stored separately and the
// result is always a hypothesis, never a market conclusion.
package opportunity

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
	"github.com/tping/trendradar/internal/normalize"
)

// Input is one event with its linked items and support evidence.
type Input struct {
	Event    domain.Event
	Items    []domain.SourceItem
	Evidence []domain.Evidence
}

// Record is an opportunity plus the evidence rows it cites.
type Record struct {
	Opportunity domain.Opportunity
	EvidenceIDs []uuid.UUID
}

// Engine generates heuristic hypotheses.
type Engine struct{}

// New returns an Engine.
func New() *Engine { return &Engine{} }

type demandSignal struct {
	term   string
	weight int
}

var demandTerms = []demandSignal{
	{"need", 1}, {"needs", 1}, {"needed", 1}, {"wish", 2}, {"wishes", 2},
	{"looking for", 3}, {"alternative", 2}, {"alternatives", 2},
	{"replacement", 2}, {"replacements", 2},
	{"recommend me", 3}, {"any recommendation", 3}, {"any recommendations", 3},
	{"recommendation for", 2}, {"recommendations for", 2},
	{"how to", 2}, {"pain point", 3}, {"painful", 2},
	{"expensive", 2}, {"too slow", 2}, {"broken", 2},
	{"frustrated", 3}, {"frustrating", 3}, {"frustration", 3},
	{"ask hn", 3}, {"automate", 2}, {"automated", 2}, {"need help", 3},
	{"需求", 2}, {"痛点", 3}, {"取代", 2}, {"替代", 2}, {"求推荐", 3}, {"有没有", 3},
	{"如何", 1}, {"怎么做", 2}, {"太难用", 3}, {"太贵", 2}, {"太慢", 2}, {"求", 1},
	{"自动化", 2}, {"手动", 2}, {"低效", 2}, {"缺少", 2}, {"想要", 2},
}

// DetectDemand returns matched demand terms, whether an explicit question is
// present, and the total signal weight. A single generic hit is not enough to
// generate an opportunity; callers apply a weight threshold.
func DetectDemand(texts []string) ([]string, bool, int) {
	lower := strings.ToLower(strings.Join(texts, "\n"))
	seen := map[string]bool{}
	var hits []string
	total := 0
	for _, d := range demandTerms {
		if normalize.ContainsTerm(lower, d.term) && !seen[d.term] {
			seen[d.term] = true
			hits = append(hits, d.term)
			total += d.weight
		}
	}
	question := strings.Contains(lower, "?") || strings.Contains(lower, "？") ||
		strings.Contains(lower, "how to") || strings.Contains(lower, "有没有") ||
		strings.Contains(lower, "如何") || strings.Contains(lower, "ask hn")
	sort.Strings(hits)
	if len(hits) == 0 && question {
		return []string{"explicit_question"}, question, 0
	}
	return hits, question, total
}

// Generate produces zero or one opportunity per event. Zero is returned when
// the evidence does not support a demand hypothesis.
func (e *Engine) Generate(in Input) []Record {
	if len(in.Evidence) == 0 || len(in.Items) == 0 {
		return nil
	}
	// Research preprints describe methods, not user pain. Demand inference from
	// abstracts is not evidence of a commercial need, so paper items are
	// excluded; an event consisting only of papers yields no opportunity.
	discussionItems := make([]domain.SourceItem, 0, len(in.Items))
	for _, it := range in.Items {
		if !isResearchPaper(it) {
			discussionItems = append(discussionItems, it)
		}
	}
	if len(discussionItems) == 0 {
		return nil
	}
	texts := make([]string, 0, len(discussionItems))
	for _, it := range discussionItems {
		s := it.Title
		if it.Summary != nil {
			s += " " + *it.Summary
		}
		texts = append(texts, s)
	}
	hits, question, weight := DetectDemand(texts)
	// Require a meaningful signal: at least two strong terms (weight >= 4), or
	// several weak ones. A generic "need"/"tool" in a paper abstract must not
	// become a market hypothesis.
	if len(hits) == 0 || weight < 4 {
		return nil
	}

	target := targetSegment(in.Event.Category)
	painTitle, painSummary := strongestPain(discussionItems, hits)
	pain := truncate(painTitle, 160)
	if painSummary != "" {
		pain += "。" + truncate(painSummary, 160)
	}

	evidenceIDs := make([]uuid.UUID, 0, len(in.Evidence))
	for _, ev := range in.Evidence {
		if ev.Item != nil && isResearchPaper(*ev.Item) {
			continue
		}
		if len(evidenceIDs) >= 5 {
			break
		}
		evidenceIDs = append(evidenceIDs, ev.ID)
	}
	evidenceCount := len(evidenceIDs)
	if evidenceCount == 0 {
		return nil
	}

	sourceMix := map[string]int{}
	for _, it := range discussionItems {
		sourceMix[it.SourceCode]++
	}
	demand := clamp01(0.25 + 0.12*float64(len(hits)) + 0.12*float64(evidenceCount))
	if question {
		demand = clamp01(demand + 0.12)
	}
	growth := 0.45
	growthNote := "缺少至少两个完整快照，增长评分使用中性默认值（推断）"
	if in.Event.Growth != nil {
		growth = clamp01(0.5 + *in.Event.Growth/2)
		growthNote = fmt.Sprintf("事件近期热度增长为 %.1f%%，据此换算增长评分（推断）", *in.Event.Growth*100)
	}
	feasibility := 0.7
	if in.Event.Category == nil || *in.Event.Category == "general" {
		feasibility = 0.6
	}
	competition := 0.5 // unknown; neutral prior, explicitly an assumption
	total := 0.35*demand + 0.25*growth + 0.25*feasibility + 0.15*(1-competition)
	confidence := 0.25 + 0.08*float64(evidenceCount) + 0.03*float64(len(hits))
	if evidenceCount < 2 {
		confidence = min(confidence, 0.5)
	}
	confidence = clamp01(min(confidence, 0.75))

	title := "机会假设：" + truncate(in.Event.Title, 80)
	if target != "" {
		title = truncate(title+"（"+target+"）", 120)
	}

	facts := []string{
		fmt.Sprintf("事件「%s」关联 %d 个来源、%d 条内容，最近更新于 %s",
			in.Event.Title, in.Event.SourceCount, in.Event.ItemCount,
			in.Event.LastSeenAt.UTC().Format(time.RFC3339)),
		fmt.Sprintf("在标题/摘要中检测到需求或问题信号：%s", strings.Join(hits, ", ")),
	}
	for _, ev := range in.Evidence {
		if len(facts) >= 5 {
			break
		}
		facts = append(facts, "证据："+truncate(ev.Claim, 140))
	}
	inferences := []string{
		fmt.Sprintf("目标人群可能为「%s」，该划分来自类别与事件文本，尚未经用户访谈验证", target),
		"痛点描述来自新闻标题/摘要，可能放大或误解真实需求强度",
		"现有替代方案未系统调研；竞争评分使用中性假设 0.5",
		growthNote,
	}
	suggestions := []string{
		"先进行 5 次目标用户问题访谈，确认痛点频率与现有替代方案",
		"用一页落地页 + 候补名单验证转化率，再决定是否开发",
		"设计一个可在 2 周内交付的最小手工服务，验证付费意愿",
	}
	assumptions := []string{
		"标题中的需求信号代表至少部分用户的真实问题（未验证）",
		"该人群可触达且愿意为解决方案付费（未验证）",
		"竞争格局中性，无重大现有产品垄断（未验证）",
		"事件热度不能直接等同于购买需求",
	}
	validation := []map[string]any{
		{"step": 1, "method": "5 次半结构化访谈", "success_metric": "至少 3 人描述同一痛点", "effort": "3 天"},
		{"step": 2, "method": "落地页 + 候补名单", "success_metric": "目标访客转化率 >= 5%", "effort": "2 天"},
		{"step": 3, "method": "手工交付最小服务", "success_metric": "至少 1 位用户付费或明确承诺", "effort": "2 周"},
	}

	opp := domain.Opportunity{
		EventID:          &in.Event.ID,
		Title:            title,
		TargetSegment:    &target,
		PainPoint:        &pain,
		ProposedSolution: strPtr(fmt.Sprintf("围绕「%s」为%s提供低成本工具或内容服务；先验证需求，再决定产品形态", truncate(painTitle, 80), target)),
		FeasibilityScore: &feasibility,
		DemandScore:      &demand,
		GrowthScore:      &growth,
		CompetitionScore: &competition,
		TotalScore:       &total,
		Confidence:       &confidence,
		Assumptions:      jsonRaw(assumptions),
		ValidationPlan:   jsonRaw(validation),
		Facts:            jsonRaw(facts),
		Inferences:       jsonRaw(inferences),
		Suggestions:      jsonRaw(suggestions),
		Status:           "hypothesis",
		EvidenceCount:    evidenceCount,
	}
	return []Record{{Opportunity: opp, EvidenceIDs: evidenceIDs}}
}

// isResearchPaper identifies preprint/DOI-style items. Such content is useful
// as context but is not a user discussion from which demand can be inferred.
func isResearchPaper(it domain.SourceItem) bool {
	if it.URL != nil {
		if u, err := url.Parse(*it.URL); err == nil {
			host := strings.ToLower(u.Hostname())
			for _, suffix := range []string{"arxiv.org", "doi.org", "aclanthology.org", "biorxiv.org", "medrxiv.org", "ssrn.com"} {
				if host == suffix || strings.HasSuffix(host, "."+suffix) {
					return true
				}
			}
		}
	}
	if len(it.Metadata) > 0 {
		var meta map[string]any
		if json.Unmarshal(it.Metadata, &meta) == nil {
			if title, ok := meta["feed_title"].(string); ok {
				lower := strings.ToLower(title)
				for _, marker := range []string{"arxiv", "biorxiv", "medrxiv"} {
					if strings.Contains(lower, marker) {
						return true
					}
				}
			}
		}
	}
	return false
}

func strongestPain(items []domain.SourceItem, hits []string) (string, string) {
	best := items[0]
	bestScore := -1
	for _, it := range items {
		text := strings.ToLower(it.Title)
		if it.Summary != nil {
			text += " " + strings.ToLower(*it.Summary)
		}
		score := 0
		for _, h := range hits {
			if strings.Contains(text, h) {
				score++
			}
		}
		if score > bestScore {
			best = it
			bestScore = score
		}
	}
	summary := ""
	if best.Summary != nil {
		summary = strings.TrimSpace(*best.Summary)
	}
	return best.Title, summary
}

func targetSegment(category *string) string {
	cat := "general"
	if category != nil {
		cat = *category
	}
	switch cat {
	case "tech":
		return "独立开发者与小型技术团队"
	case "finance":
		return "个人投资者与小型研究团队"
	case "policy":
		return "关注政策变化的从业者与研究者"
	case "health":
		return "有相关健康信息需求的个人"
	case "sports", "entertainment":
		return "内容创作者与相关兴趣社群"
	default:
		return "内容创作者与独立开发者"
	}
}

func jsonRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func strPtr(s string) *string { return &s }

func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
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

func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
