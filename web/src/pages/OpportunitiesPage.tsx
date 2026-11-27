import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '../lib/api'
import { useApi } from '../lib/useApi'
import type { Opportunity } from '../lib/types'
import { formatScore, relativeTime } from '../lib/format'
import {
  Badge,
  EmptyState,
  ErrorState,
  Icon,
  Loading,
  PageHeader,
  ScoreBar,
} from '../components/common'

function ListSection({
  title,
  items,
  tone,
}: {
  title: string
  items: string[]
  tone: 'facts' | 'inferences' | 'suggestions'
}) {
  return (
    <div className={`opp-section ${tone}`}>
      <h4>{title}</h4>
      {items.length === 0 ? (
        <div className="inline-note">无</div>
      ) : (
        <ul>
          {items.map((item, index) => (
            <li key={`${index}-${item.slice(0, 12)}`}>{item}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

function OpportunityCard({ opp }: { opp: Opportunity }) {
  const plan = Array.isArray(opp.validation_plan) ? opp.validation_plan : []
  return (
    <article className="card opp-card">
      <div className="opp-head">
        <div style={{ minWidth: 0 }}>
          <div className="meta-row" style={{ marginBottom: 5 }}>
            <Badge tone="violet">{opp.status === 'hypothesis' ? '待验证假设' : opp.status}</Badge>
            <span>证据 {opp.evidence_count} 条</span>
            <span className="dot" />
            <span>创建于 {relativeTime(opp.created_at)}</span>
            {opp.event_id && (
              <>
                <span className="dot" />
                <Link to={`/events/${opp.event_id}`} style={{ color: 'var(--brand)' }}>
                  查看来源事件 <Icon name="arrow" size={11} />
                </Link>
              </>
            )}
          </div>
          <h3 className="opp-title">{opp.title}</h3>
          <div className="meta-row" style={{ marginTop: 6 }}>
            {opp.target_segment && <span>目标人群：{opp.target_segment}</span>}
            {opp.pain_point && <span className="truncate" style={{ maxWidth: 520 }}>痛点：{opp.pain_point}</span>}
          </div>
        </div>
        <div className="opp-total">
          <div className="value">{formatScore(opp.total_score)}</div>
          <div className="label">综合排序分</div>
        </div>
      </div>

      <div className="score-bars">
        <ScoreBar label="需求强度" value={opp.demand_score} />
        <ScoreBar label="增长趋势" value={opp.growth_score} />
        <ScoreBar label="可行性" value={opp.feasibility_score} />
        <ScoreBar label="竞争程度" value={opp.competition_score} />
      </div>

      {opp.proposed_solution && (
        <div className="alert info" style={{ marginTop: 14, marginBottom: 0 }}>
          <span className="icon">→</span>
          <span>{opp.proposed_solution}</span>
        </div>
      )}

      <div className="opp-sections">
        <ListSection title="事实（绑定证据）" items={opp.facts} tone="facts" />
        <ListSection title="推断（非事实）" items={opp.inferences} tone="inferences" />
        <ListSection title="建议（验证动作）" items={opp.suggestions} tone="suggestions" />
      </div>

      {plan.length > 0 && (
        <>
          <div className="divider" />
          <div className="section-title">
            <h2 style={{ fontSize: 12.5 }}>低成本验证计划</h2>
            <span className="hint">先验证，再投入</span>
          </div>
          <div className="plan-list">
            {plan.map((step, index) => (
              <div className="plan-step" key={index}>
                <span className="plan-num">{String(step.step ?? index + 1)}</span>
                <span>
                  <b>{String(step.method ?? '验证步骤')}</b>
                  {step.success_metric ? ` — 成功标准：${String(step.success_metric)}` : ''}
                  {step.effort ? `（${String(step.effort)}）` : ''}
                </span>
              </div>
            ))}
          </div>
        </>
      )}

      <details style={{ marginTop: 12 }}>
        <summary className="inline-note" style={{ cursor: 'pointer' }}>
          假设与不确定性（{opp.assumptions.length} 条）
        </summary>
        <ul style={{ margin: '8px 0 0', paddingLeft: 18, fontSize: 12, color: 'var(--ink-soft)' }}>
          {opp.assumptions.map((item, index) => (
            <li key={index}>{item}</li>
          ))}
        </ul>
      </details>
    </article>
  )
}

export function OpportunitiesPage() {
  const [minScore, setMinScore] = useState(0)
  const { data, error, loading, reload } = useApi(
    (signal) => api.opportunities(minScore, signal),
    [minScore],
  )

  return (
    <div className="page">
      <PageHeader
        eyebrow="Opportunity Finder"
        title="商业机会发现"
        sub="从事件与讨论中提取需求假设。只有存在需求信号和来源证据时才会生成；评分是排序辅助，不是市场规模或盈利预测。"
        actions={
          <>
            <div className="field" style={{ minWidth: 160 }}>
              <label htmlFor="min-score">最低综合分</label>
              <select
                id="min-score"
                className="select"
                value={minScore}
                onChange={(e) => setMinScore(Number(e.target.value))}
              >
                <option value={0}>全部</option>
                <option value={0.4}>≥ 0.40</option>
                <option value={0.5}>≥ 0.50</option>
                <option value={0.6}>≥ 0.60</option>
                <option value={0.7}>≥ 0.70</option>
              </select>
            </div>
            <button className="btn" onClick={reload} disabled={loading}>
              <Icon name="refresh" size={14} /> 刷新
            </button>
          </>
        }
      />

      {error && <ErrorState error={error} onRetry={reload} />}
      {loading && !data && <Loading label="读取机会假设…" />}
      {data && data.data.length === 0 && (
        <div className="card">
          <EmptyState
            title="还没有满足条件的机会假设"
            desc="机会需要同时具备需求信号与至少一条可追溯证据。点击事件详情可以查看原始讨论；热度本身不会被当作购买需求。"
            action={
              <Link to="/events" className="btn small">
                浏览热点事件
              </Link>
            }
          />
        </div>
      )}
      {data && data.data.length > 0 && (
        <>
          <div className="meta-row" style={{ marginBottom: 12 }}>
            <span>{data.data.length} 个机会假设</span>
            <span className="inline-note">{data.note}</span>
          </div>
          <div className="stack">
            {data.data.map((opp) => (
              <OpportunityCard key={opp.id} opp={opp} />
            ))}
          </div>
        </>
      )}
    </div>
  )
}
