import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, type ApiError } from '../lib/api'
import { useApi } from '../lib/useApi'
import type { Opportunity } from '../lib/types'
import {
  categoryLabel,
  evidenceLabel,
  formatFullDate,
  formatPercent,
  formatScore,
  regionLabel,
  relativeTime,
  sentimentLabel,
  trendLabel,
} from '../lib/format'
import { SourceChips, statusBadge, trendBadge } from '../components/EventCard'
import { HeatChart } from '../components/HeatChart'
import {
  Badge,
  EmptyState,
  ErrorState,
  Icon,
  Loading,
  ScoreBar,
  useToast,
} from '../components/common'

function opportunitySummary(opp: Opportunity) {
  return (
    <div key={opp.id} className="evidence-row">
      <div className="evidence-head">
        <Badge tone="violet">机会假设</Badge>
        <span className="mono">综合 {formatScore(opp.total_score)}</span>
        <span className="inline-note">证据 {opp.evidence_count} 条</span>
      </div>
      <div style={{ fontSize: 13, fontWeight: 600 }}>{opp.title}</div>
      {opp.target_segment && (
        <div className="inline-note" style={{ marginTop: 2 }}>
          目标人群：{opp.target_segment}
        </div>
      )}
      {opp.pain_point && (
        <div className="item-snippet" style={{ marginTop: 4 }}>
          {opp.pain_point}
        </div>
      )}
      <div className="score-bars" style={{ marginTop: 10 }}>
        <ScoreBar label="需求" value={opp.demand_score} />
        <ScoreBar label="增长" value={opp.growth_score} />
        <ScoreBar label="可行性" value={opp.feasibility_score} />
        <ScoreBar label="竞争" value={opp.competition_score} />
      </div>
    </div>
  )
}

export function EventDetailPage() {
  const { eventId } = useParams()
  const navigate = useNavigate()
  const toast = useToast()
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [busy, setBusy] = useState(false)

  const detail = useApi(
    (signal) => {
      if (!eventId) return Promise.reject(new Error('缺少事件 ID'))
      return api.event(eventId, signal)
    },
    [eventId],
  )
  const timeline = useApi(
    (signal) => {
      if (!eventId) return Promise.reject(new Error('缺少事件 ID'))
      return api.timeline(eventId, signal)
    },
    [eventId],
  )

  if (detail.loading && !detail.data) {
    return (
      <div className="page">
        <Loading label="读取事件详情…" />
      </div>
    )
  }
  if (detail.error && !detail.data) {
    return (
      <div className="page">
        <ErrorState error={detail.error} onRetry={detail.reload} />
        <div style={{ marginTop: 14 }}>
          <Link to="/events" className="btn">
            返回热点雷达
          </Link>
        </div>
      </div>
    )
  }
  if (!detail.data || !eventId) return null
  const event = detail.data
  const points = timeline.data?.points || []

  const reloadAll = () => {
    detail.reload()
    timeline.reload()
  }

  const runAction = async (action: () => Promise<unknown>, success: string) => {
    setBusy(true)
    try {
      await action()
      toast.push(success, 'success')
      reloadAll()
    } catch (err) {
      toast.push((err as ApiError).message || '操作失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const toggleItem = (id: string) => {
    setSelected((current) => {
      const next = new Set(current)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const merge = () => {
    const target = window.prompt('输入要合并到的目标事件 UUID（当前事件的内容会移入目标事件）')
    if (!target) return
    const reason = window.prompt('合并原因（写入审计日志）', '人工合并重复事件') ?? ''
    void runAction(
      () => api.mergeEvent(eventId, target.trim(), reason),
      '合并完成，已写入审计日志',
    )
  }

  const split = () => {
    if (selected.size === 0) {
      toast.push('请先在来源内容中勾选要拆分的条目', 'error')
      return
    }
    const title = window.prompt('新事件标题（留空自动生成）', '') ?? ''
    const reason = window.prompt('拆分原因（写入审计日志）', '人工拆分') ?? ''
    void runAction(
      () => api.splitEvent(eventId, Array.from(selected), title, reason),
      '拆分完成，已写入审计日志',
    )
  }

  const archive = () => {
    if (!window.confirm('确认归档这个事件？归档不会删除来源内容。')) return
    const reason = window.prompt('归档原因（写入审计日志）', '人工忽略') ?? ''
    void runAction(() => api.archiveEvent(eventId, reason), '事件已归档')
  }

  const sentiment = event.sentiment
  const missing = timeline.data?.missing_sources || []

  return (
    <div className="page">
      <div className="meta-row" style={{ marginBottom: 12 }}>
        <Link to="/events" className="btn small ghost">
          <Icon name="arrow-left" size={13} /> 返回列表
        </Link>
        <span>事件 ID：<span className="mono">{event.id}</span></span>
        <span className="dot" />
        <span>版本 v{event.current_version}</span>
      </div>

      <section className="card detail-hero">
        <div className="meta-row">
          {event.source_count >= 2 && <Badge tone="blue">{event.source_count} 源共振</Badge>}
          {trendBadge(event.trend_label) || statusBadge(event.status)}
          <Badge tone="neutral">{categoryLabel(event.category)}</Badge>
          <Badge tone="neutral">{regionLabel(event.region)}</Badge>
        </div>
        <h1 className="detail-title">{event.title}</h1>
        {event.summary && <p className="detail-summary">{event.summary}</p>}
        <div className="meta-row">
          {event.sources.length > 0 && <SourceChips sources={event.sources} max={8} />}
          <span>{event.source_count} 个来源</span>
          <span className="dot" />
          <span>{event.item_count} 条内容</span>
          <span className="dot" />
          <span>首次发现 {formatFullDate(event.first_seen_at)}</span>
          <span className="dot" />
          <span>最近更新 {relativeTime(event.last_seen_at)}</span>
        </div>
        {event.keywords.length > 0 && (
          <div className="pill-row" style={{ marginTop: 10 }}>
            {event.keywords.slice(0, 12).map((keyword) => (
              <span key={keyword} className="tag">
                {keyword}
              </span>
            ))}
          </div>
        )}
      </section>

      <div className="detail-grid">
        <div className="stack">
          <section className="card">
            <div className="card-head">
              <div>
                <h2>热度时间线</h2>
                <div className="hint">
                  {timeline.data?.note ||
                    '至少两个完整快照才计算增长；采集失败作为缺失值处理。'}
                </div>
              </div>
              <Badge
                tone={
                  timeline.data?.insufficient_data
                    ? 'neutral'
                    : timeline.data?.data_quality === 'complete'
                      ? 'teal'
                      : 'amber'
                }
              >
                {timeline.data?.insufficient_data
                  ? '数据不足'
                  : timeline.data?.data_quality === 'complete'
                    ? '完整'
                    : '部分缺失'}
              </Badge>
            </div>
            <div className="card-pad">
              {timeline.loading && !timeline.data ? (
                <Loading label="读取快照…" />
              ) : (
                <HeatChart points={points} />
              )}
              {missing.length > 0 && (
                <div className="inline-note" style={{ marginTop: 8 }}>
                  当前事件未覆盖的已启用来源：{missing.join('、')}。这不代表热度下降。
                </div>
              )}
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <div>
                <h2>来源内容</h2>
                <div className="hint">保留原始链接、发布时间和授权画像；勾选可人工拆分</div>
              </div>
              <span className="hint">共 {event.items.length} 条</span>
            </div>
            <div className="card-pad" style={{ paddingTop: 8, paddingBottom: 8 }}>
              {event.items.length === 0 ? (
                <EmptyState title="暂无来源内容" />
              ) : (
                event.items.map((item) => (
                  <div className="item-row" key={item.id}>
                    <div className="item-check">
                      <input
                        type="checkbox"
                        aria-label={`选择 ${item.title}`}
                        checked={selected.has(item.id)}
                        onChange={() => toggleItem(item.id)}
                      />
                    </div>
                    <div className="item-main">
                      <div className="item-title">
                        {item.url ? (
                          <a href={item.url} target="_blank" rel="noreferrer">
                            {item.title} <Icon name="external" size={12} />
                          </a>
                        ) : (
                          item.title
                        )}
                      </div>
                      {item.summary && <div className="item-snippet">{item.summary}</div>}
                      <div className="item-meta">
                        <Badge tone="neutral">{item.source_name || item.source_code}</Badge>
                        <span>{item.published_at ? formatFullDate(item.published_at) : '发布时间未知'}</span>
                        <span>采集于 {relativeTime(item.collected_at)}</span>
                        <span className="mono">{item.license_profile}</span>
                      </div>
                    </div>
                  </div>
                ))
              )}
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <div>
                <h2>证据与来源</h2>
                <div className="hint">支持、反证、背景和未核实说法分开标注</div>
              </div>
              <span className="hint">{event.evidence.length} 条</span>
            </div>
            <div className="card-pad" style={{ paddingTop: 6, paddingBottom: 8 }}>
              {event.evidence.length === 0 ? (
                <EmptyState
                  title="还没有证据记录"
                  desc="没有可追溯证据的结论不会作为事实展示。"
                />
              ) : (
                event.evidence.map((evidence) => (
                  <div className="evidence-row" key={evidence.id}>
                    <div className="evidence-head">
                      <Badge
                        tone={
                          evidence.evidence_type === 'support'
                            ? 'teal'
                            : evidence.evidence_type === 'contradict'
                              ? 'red'
                              : evidence.evidence_type === 'unverified'
                                ? 'amber'
                                : 'neutral'
                        }
                      >
                        {evidenceLabel(evidence.evidence_type)}
                      </Badge>
                      {evidence.item?.url && (
                        <a
                          href={evidence.item.url}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-note"
                          style={{ color: 'var(--brand)' }}
                        >
                          {evidence.item.source_name || evidence.item.source_code || '来源'}{' '}
                          <Icon name="external" size={11} />
                        </a>
                      )}
                    </div>
                    <div className="evidence-claim">{evidence.claim}</div>
                  </div>
                ))
              )}
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <div>
                <h2>情感与观点</h2>
                <div className="hint">样本不足时输出「未知」，不代表公众态度</div>
              </div>
              {sentiment && (
                <Badge
                  tone={
                    sentiment.label === 'positive'
                      ? 'teal'
                      : sentiment.label === 'negative'
                        ? 'red'
                        : sentiment.label === 'mixed'
                          ? 'violet'
                          : 'neutral'
                  }
                >
                  {sentimentLabel(sentiment.label)}
                </Badge>
              )}
            </div>
            <div className="card-pad">
              {!sentiment ? (
                <EmptyState title="尚未完成情感分析" desc="分析完成后会显示样本量和来源构成。" />
              ) : (
                <>
                  <div className="meta-row">
                    <span>样本数 {sentiment.sample_count}</span>
                    <span className="dot" />
                    <span>置信度 {formatScore(sentiment.confidence)}</span>
                    <span className="dot" />
                    <span>模型 {sentiment.model_name || '—'} {sentiment.model_version || ''}</span>
                  </div>
                  <div className="pill-row" style={{ marginTop: 10 }}>
                    {Object.entries(sentiment.source_mix).map(([code, count]) => {
                      const label = event.sources.find((s) => s.code === code)?.name || code
                      return (
                        <Link
                          key={code}
                          to={`/events?source=${encodeURIComponent(code)}&channel=latest`}
                          className="source-chip"
                        >
                          {label} × {count}
                        </Link>
                      )
                    })}
                  </div>
                  {sentiment.aspects.length > 0 && (
                    <div className="pill-row" style={{ marginTop: 8 }}>
                      {sentiment.aspects.map((aspect) => (
                        <span key={aspect} className="tag">
                          {aspect}
                        </span>
                      ))}
                    </div>
                  )}
                  <div className="inline-note" style={{ marginTop: 10 }}>
                    新闻标题语气不等于公众整体态度；结果可抽样人工复核。
                  </div>
                </>
              )}
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <div>
                <h2>商业机会假设</h2>
                <div className="hint">事实、推断、建议分区；所有机会都需要验证</div>
              </div>
              <Link to="/opportunities" className="btn small ghost">
                查看全部 <Icon name="arrow" size={13} />
              </Link>
            </div>
            <div className="card-pad" style={{ paddingTop: 6, paddingBottom: 8 }}>
              {event.opportunities.length === 0 ? (
                <EmptyState
                  title="没有满足条件的机会假设"
                  desc="只有在存在需求信号且至少有一条来源证据时才会生成；热度本身不等于购买需求。"
                />
              ) : (
                event.opportunities.map((opp) => opportunitySummary(opp))
              )}
            </div>
          </section>
        </div>

        <div className="stack detail-side-sticky">
          <section className="card card-pad">
            <h2 style={{ fontSize: 14, marginBottom: 12 }}>当前指标</h2>
            <div className="metric-grid">
              <div className="metric-box">
                <div className="label">综合热度</div>
                <div className="value amber">
                  {event.hot_score === null ? '—' : Math.round(event.hot_score * 100)}
                </div>
                <div className="note">0–100 综合分</div>
              </div>
              <div className="metric-box">
                <div className="label">趋势指数</div>
                <div className="value teal">
                  {event.trend_score === null ? '—' : Math.round(event.trend_score * 100)}
                </div>
                <div className="note">{trendLabel(event.trend_label)}</div>
              </div>
              <div className="metric-box">
                <div className="label">增长率</div>
                <div className="value">{event.growth === null ? '—' : formatPercent(event.growth)}</div>
                <div className="note">{event.growth === null ? '快照不足' : '相对上一快照'}</div>
              </div>
              <div className="metric-box">
                <div className="label">异常度</div>
                <div className="value">{formatScore(event.anomaly_score)}</div>
                <div className="note">{event.anomaly_score === null ? '历史不足' : '稳健 z-score'}</div>
              </div>
            </div>
            <div className="inline-note" style={{ marginTop: 10 }}>
              趋势与热度是启发式指标，不是未来预测。采集失败不会生成下降趋势。
            </div>
          </section>

          <section className="card card-pad">
            <h2 style={{ fontSize: 14, marginBottom: 12 }}>来源构成</h2>
            {event.sources.length === 0 ? (
              <EmptyState title="暂无来源" />
            ) : (
              <div className="source-mix">
                {event.sources.map((source) => {
                  const total = event.sources.reduce((sum, s) => sum + s.count, 0) || 1
                  return (
                    <div className="mix-row" key={source.code}>
                      <Link
                        to={`/events?source=${encodeURIComponent(source.code)}&channel=latest`}
                        style={{ flex: '0 0 96px', color: 'var(--brand-dark)', fontWeight: 500 }}
                      >
                        {source.name}
                      </Link>
                      <span className="mix-bar">
                        <span style={{ width: `${(source.count / total) * 100}%` }} />
                      </span>
                      <span className="mono">{source.count}</span>
                    </div>
                  )
                })}
              </div>
            )}
          </section>

          <section className="card card-pad">
            <h2 style={{ fontSize: 14, marginBottom: 8 }}>人工纠错</h2>
            <div className="inline-note" style={{ marginBottom: 12 }}>
              合并 / 拆分 / 归档会写入审计日志，不会删除原始来源内容。写操作需要管理员密钥。
            </div>
            <div className="btn-row">
              <button className="btn small" onClick={merge} disabled={busy}>
                合并到其他事件
              </button>
              <button className="btn small" onClick={split} disabled={busy || selected.size === 0}>
                拆分选中（{selected.size}）
              </button>
              <button className="btn small danger" onClick={archive} disabled={busy}>
                归档事件
              </button>
            </div>
            <div className="inline-note" style={{ marginTop: 10 }}>
              合并需要目标事件 UUID；可在目标事件详情页地址栏找到。
            </div>
          </section>

          <section className="card card-pad">
            <h2 style={{ fontSize: 14, marginBottom: 10 }}>事件信息</h2>
            <div className="meta-row" style={{ flexDirection: 'column', alignItems: 'flex-start', gap: 7 }}>
              <span>首次发现：{formatFullDate(event.first_seen_at)}</span>
              <span>最近更新：{formatFullDate(event.last_seen_at)}</span>
              <span>事件版本：v{event.current_version}</span>
              <span>语言组：{event.language_group || '—'}</span>
            </div>
            <div className="divider" />
            <button className="btn small" onClick={() => navigate('/reviews')}>
              <Icon name="review" size={13} /> 查看待审核聚类
            </button>
          </section>
        </div>
      </div>
    </div>
  )
}
