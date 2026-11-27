// Package report renders deterministic daily/weekly digests. Every factual
// bullet cites at least one evidence row; events without evidence move to a
// clearly labelled "unverified" section. Inferences and suggestions are kept in
// separate sections. No external model is used, so the output cannot invent
// facts.
package report

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/tping/trendradar/internal/domain"
)

// EventData pairs an event with its support evidence.
type EventData struct {
	Event    domain.Event
	Evidence []domain.Evidence
}

// Dataset is the complete input for a report.
type Dataset struct {
	ReportType     string
	Topic          string
	PeriodStart    time.Time
	PeriodEnd      time.Time
	GeneratedAt    time.Time
	TotalEvents    int
	Events         []EventData
	Opportunities  []domain.Opportunity
	Sources        []domain.SourceHealth
	ItemsBySource  map[string]int
	MissingSources []string
}

// Output is ready to persist in reports.
type Output struct {
	Title         string
	Markdown      string
	Coverage      json.RawMessage
	ModelName     string
	ModelVersion  string
	PromptVersion string
}

// Generate renders the report. reportType is "daily", "weekly", "industry"
// or "opportunity".
func Generate(d Dataset) Output {
	if d.GeneratedAt.IsZero() {
		d.GeneratedAt = time.Now().UTC()
	}
	kind := "每日热点摘要"
	switch d.ReportType {
	case "weekly":
		kind = "每周趋势摘要"
	case "industry":
		kind = "行业专题报告"
	case "opportunity":
		kind = "商业机会简报"
	}
	// The period is half-open [start, end); use the last covered day for the
	// title so a Nov 10 daily report is not labelled Nov 11.
	titleDate := d.PeriodEnd.Add(-time.Second).UTC().Format("2006-01-02")
	title := fmt.Sprintf("TrendRadar %s %s", kind, titleDate)
	if d.ReportType == "industry" && strings.TrimSpace(d.Topic) != "" {
		title = fmt.Sprintf("TrendRadar %s：%s %s", kind, strings.TrimSpace(d.Topic), titleDate)
	}
	// A commercial-opportunity brief only presents events that are actually
	// attached to a hypothesis. Without this filter it would read like a
	// general daily digest and overstate the evidence base.
	if d.ReportType == "opportunity" {
		allowed := map[uuid.UUID]bool{}
		for _, o := range d.Opportunities {
			if o.EventID != nil {
				allowed[*o.EventID] = true
			}
		}
		filtered := make([]EventData, 0, len(d.Events))
		for _, ed := range d.Events {
			if allowed[ed.Event.ID] {
				filtered = append(filtered, ed)
			}
		}
		d.Events = filtered
	}
	totalEvents := d.TotalEvents
	if totalEvents < len(d.Events) {
		totalEvents = len(d.Events)
	}
	if d.ReportType == "opportunity" {
		totalEvents = len(d.Events)
	}
	var b strings.Builder

	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "- 生成时间（UTC）：%s\n", d.GeneratedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- 数据时间范围（UTC）：%s 至 %s\n", d.PeriodStart.UTC().Format(time.RFC3339), d.PeriodEnd.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- 本期事件：%d；报告展示：%d（按热度取前 %d 条）；商业机会假设：%d；数据源：%d\n",
		totalEvents, len(d.Events), len(d.Events), len(d.Opportunities), len(d.Sources))
	b.WriteString("- 说明：本报告由确定性模板生成；事实、推断、建议分区展示。趋势与机会分数是内部启发式指标，不是客观事实或投资建议。\n")
	if d.ReportType == "industry" {
		fmt.Fprintf(&b, "- 专题口径：%q；按事件标题、摘要、关键词、分类和区域包含该主题进行启发式筛选，可能遗漏未使用该词的报道。\n", strings.TrimSpace(d.Topic))
	}
	if d.ReportType == "opportunity" {
		b.WriteString("- 简报口径：仅汇总与来源证据绑定的机会假设；未满足证据条件的需求信号不进入本简报，也不构成市场结论。\n")
	}
	b.WriteString("\n")

	// Data coverage.
	b.WriteString("## 数据覆盖\n\n")
	b.WriteString("| 来源 | 状态 | 本期采集条目 | 最近成功（UTC） | 标签/再分发 |\n")
	b.WriteString("|---|---|---|---|---|\n")
	for _, s := range d.Sources {
		status := "禁用"
		if s.Enabled {
			status = s.LastHealthStatus
		}
		last := "—"
		if s.LastSuccessAt != nil {
			last = s.LastSuccessAt.UTC().Format("2006-01-02 15:04")
		}
		lic := "仅元数据"
		if s.RedistributionAllowed != nil && *s.RedistributionAllowed {
			lic = "允许再分发"
		}
		fmt.Fprintf(&b, "| %s (%s) | %s | %d | %s | %s |\n",
			s.Name, s.Code, status, d.ItemsBySource[s.Code], last, lic)
	}
	if len(d.MissingSources) > 0 {
		fmt.Fprintf(&b, "\n**本期缺失或无数据的已启用来源：** %s。缺失来源可能导致事件热度低估；报告不将缺失视为热度下降。\n",
			strings.Join(d.MissingSources, ", "))
	} else {
		b.WriteString("\n本期所有已启用来源均有采集数据。\n")
	}
	b.WriteString("\n")

	// Facts with evidence.
	b.WriteString("## 一、事实（每条均绑定证据）\n\n")
	factCount := 0
	refIndex := 0
	unverified := make([]EventData, 0)
	refs := map[string]string{}       // event ID -> footnote block
	refByEvent := map[string]string{} // event ID -> E number
	for _, ed := range d.Events {
		if len(ed.Evidence) == 0 {
			unverified = append(unverified, ed)
			continue
		}
		factCount++
		refIndex++
		ref := fmt.Sprintf("E%d", refIndex)
		hot := "—"
		if ed.Event.HotScore != nil {
			hot = fmt.Sprintf("%.2f", *ed.Event.HotScore)
		}
		trend := "数据不足"
		if ed.Event.TrendLabel != nil {
			trend = *ed.Event.TrendLabel
		}
		fmt.Fprintf(&b, "- [%s] **%s** — 状态：%s；趋势：%s；来源：%d；条目：%d；热度：%s；最近更新：%s。\n",
			ref, ed.Event.Title, ed.Event.Status, trend, ed.Event.SourceCount,
			ed.Event.ItemCount, hot, ed.Event.LastSeenAt.UTC().Format("2006-01-02 15:04"))
		var lines []string
		for _, ev := range ed.Evidence {
			if len(lines) >= 3 {
				break
			}
			label := string(ev.EvidenceType)
			if ev.Item != nil && ev.Item.URL != nil && *ev.Item.URL != "" {
				src := ev.Item.SourceCode
				if src == "" {
					src = "source"
				}
				lines = append(lines, fmt.Sprintf("  - %s（%s）：[%s](%s)", truncate(ev.Claim, 120), label, src, *ev.Item.URL))
			} else {
				lines = append(lines, fmt.Sprintf("  - %s（%s）", truncate(ev.Claim, 120), label))
			}
		}
		if ed.Event.SourceCount < 2 {
			lines = append(lines, "  - ⚠ 单一来源，尚未交叉验证")
		}
		refs[ed.Event.ID.String()] = strings.Join(lines, "\n")
		refByEvent[ed.Event.ID.String()] = ref
	}
	if factCount == 0 {
		b.WriteString("本期没有满足证据要求的事件。\n")
	} else {
		b.WriteString("\n### 证据明细\n\n")
		keys := make([]string, 0, len(refs))
		for k := range refs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		i := 0
		for _, ed := range d.Events {
			block, ok := refs[ed.Event.ID.String()]
			if !ok {
				continue
			}
			i++
			fmt.Fprintf(&b, "**E%d — %s**\n%s\n\n", i, ed.Event.Title, block)
		}
	}
	b.WriteString("\n")

	// Inferences.
	b.WriteString("## 二、推断（非事实，需验证）\n\n")
	inferenceCount := 0
	for _, o := range d.Opportunities {
		var list []string
		_ = json.Unmarshal(o.Inferences, &list)
		if len(list) == 0 {
			continue
		}
		inferenceCount++
		fmt.Fprintf(&b, "- 机会「%s」：\n", o.Title)
		for _, s := range list {
			fmt.Fprintf(&b, "  - %s\n", truncate(s, 220))
		}
	}
	if inferenceCount == 0 {
		b.WriteString("- 本期没有可展示的推断；未检测到足够的需求信号。\n")
	}
	b.WriteString("\n")

	// Suggestions.
	b.WriteString("## 三、建议（可执行的验证动作）\n\n")
	suggestionCount := 0
	for _, o := range d.Opportunities {
		var list []string
		_ = json.Unmarshal(o.Suggestions, &list)
		if len(list) == 0 {
			continue
		}
		suggestionCount++
		fmt.Fprintf(&b, "- 机会「%s」：\n", o.Title)
		for _, s := range list {
			fmt.Fprintf(&b, "  - %s\n", truncate(s, 220))
		}
		var plan []map[string]any
		_ = json.Unmarshal(o.ValidationPlan, &plan)
		for _, step := range plan {
			fmt.Fprintf(&b, "  - 验证步骤 %v：%v（成功标准：%v）\n", step["step"], step["method"], step["success_metric"])
		}
	}
	if suggestionCount == 0 {
		b.WriteString("- 本期没有满足条件的商业机会建议。\n")
	}
	b.WriteString("\n")

	// Opportunities with score and evidence count.
	b.WriteString("## 商业机会假设\n\n")
	if len(d.Opportunities) == 0 {
		b.WriteString("本期未生成机会假设（需要同时存在需求信号与来源证据）。\n\n")
	} else {
		for _, o := range d.Opportunities {
			score := "—"
			if o.TotalScore != nil {
				score = fmt.Sprintf("%.2f", *o.TotalScore)
			}
			target := "—"
			if o.TargetSegment != nil {
				target = *o.TargetSegment
			}
			sourceRef := ""
			if o.EventID != nil {
				if ref, ok := refByEvent[o.EventID.String()]; ok {
					sourceRef = fmt.Sprintf("｜来源证据：[%s]", ref)
				}
			}
			fmt.Fprintf(&b, "- **%s**｜目标人群：%s｜综合分：%s｜证据数：%d｜状态：%s%s\n",
				o.Title, target, score, o.EvidenceCount, o.Status, sourceRef)
			if o.PainPoint != nil {
				fmt.Fprintf(&b, "  - 需求/痛点（推断）：%s\n", truncate(*o.PainPoint, 200))
			}
		}
		b.WriteString("\n> 机会评分是排序辅助，不是市场规模或盈利预测。所有机会均为假设，需按验证计划检验。\n\n")
	}

	// Unverified and limitations.
	b.WriteString("## 待核实与局限\n\n")
	if len(unverified) > 0 {
		b.WriteString("以下事件缺少可绑定的证据，未作为事实陈述：\n\n")
		for _, ed := range unverified {
			fmt.Fprintf(&b, "- %s（来源数：%d）\n", ed.Event.Title, ed.Event.SourceCount)
		}
		b.WriteString("\n")
	}
	b.WriteString("- 数据覆盖受来源配额、采集中断和语言范围限制；缺失来源不会被解释为热度下降。\n")
	b.WriteString("- 聚类与趋势为启发式结果，可能包含错误合并；详情页支持人工纠正。\n")
	b.WriteString("- 新闻标题的情感与需求信号不能代表公众整体态度或真实市场需求。\n")
	b.WriteString("- 所有第三方内容仅以标题、摘要和原链接呈现，未复制全文；请遵守来源条款。\n")
	b.WriteString("- 报告中的事实陈述仅指可追溯到来源的观察，不包含对本报告之外事实的断言。\n")

	coverage, _ := json.Marshal(map[string]any{
		"period_start":      d.PeriodStart,
		"period_end":        d.PeriodEnd,
		"generated_at":      d.GeneratedAt,
		"topic":             strings.TrimSpace(d.Topic),
		"total_events":      totalEvents,
		"event_count":       len(d.Events),
		"opportunity_count": len(d.Opportunities),
		"items_by_source":   d.ItemsBySource,
		"missing_sources":   d.MissingSources,
		"source_count":      len(d.Sources),
		"unverified_events": len(unverified),
		"limitations":       "heuristic clustering/trend/opportunity; missing sources are not heat declines",
	})

	return Output{
		Title:         title,
		Markdown:      b.String(),
		Coverage:      coverage,
		ModelName:     "deterministic-template",
		ModelVersion:  "report-v2",
		PromptVersion: "none",
	}
}

func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
