import { Link } from 'react-router-dom'
import { api } from '../lib/api'
import { useApi } from '../lib/useApi'
import type { RadarEvent, SourceHealth } from '../lib/types'
import {
  formatPercent,
  formatScore,
  healthLabel,
  relativeTime,
  statusLabel,
  trendLabel,
} from '../lib/format'
import { Badge, EmptyState, ErrorState, Icon, Loading, PageHeader } from '../components/common'
import { EventCard } from '../components/EventCard'
import { getPreferences } from '../lib/prefs'

function MiniEvent({ event }: { event: RadarEvent }) {
  return (
    <Link
      to={`/events/${event.id}`}
      style={{
        display: 'block',
        padding: '9px 0',
        borderBottom: '1px solid var(--line)',
      }}
    >
      <div style={{ fontSize: 12.5, fontWeight: 600, lineHeight: 1.45 }}>{event.title}</div>
      <div className="meta-row" style={{ marginTop: 4 }}>
        <Badge tone={event.trend_label === 'rising' ? 'teal' : 'neutral'}>
          {trendLabel(event.trend_label)}
        </Badge>
        <span>{event.source_count} 来源</span>
        <span>热度 {formatScore(event.hot_score)}</span>
        {event.growth !== null && <span>增长 {formatPercent(event.growth)}</span>}
      </div>
    </Link>
  )
}

function healthTone(status: string): 'teal' | 'amber' | 'red' | 'neutral' {
  if (status === 'healthy') return 'teal'
  if (status === 'rate_limited' || status === 'delayed') return 'amber'
  if (status === 'auth_required' || status === 'parser_error') return 'red'
  return 'neutral'
}

function HealthRow({ source }: { source: SourceHealth }) {
  return (
    <tr>
      <td>
        <div style={{ fontWeight: 600 }}>{source.name}</div>
        <div className="mono" style={{ color: 'var(--ink-faint)' }}>
          {source.code}
        </div>
      </td>
      <td>
        <Badge tone={healthTone(source.last_health_status)}>
          {healthLabel(source.last_health_status)}
        </Badge>
      </td>
      <td className="num">{source.success_rate_24h === null ? '—' : formatPercent(source.success_rate_24h, 0)}</td>
      <td>{source.last_success_at ? relativeTime(source.last_success_at) : '尚未成功'}</td>
      <td className="num">{source.items_per_run === null ? '—' : source.items_per_run.toFixed(0)}</td>
    </tr>
  )
}

export function DashboardPage() {
  const { data, error, loading, reload } = useApi((signal) => api.dashboard(signal))

  if (loading && !data) {
    return (
      <div className="page">
        <PageHeader eyebrow="Overview" title="总览" sub="正在读取今日热点与来源健康状态…" />
        <Loading />
      </div>
    )
  }
  if (error && !data) {
    return (
      <div className="page">
        <PageHeader eyebrow="Overview" title="总览" />
        <ErrorState error={error} onRetry={reload} />
      </div>
    )
  }
  if (!data) return null

  const healthy = data.sources.filter(
    (s) => s.enabled && s.last_health_status === 'healthy',
  ).length
  const watchKeywords = getPreferences().watchKeywords
  const watchMatches = (() => {
    if (watchKeywords.length === 0) return []
    const seen = new Set<string>()
    const matches: RadarEvent[] = []
    for (const event of [...data.today, ...data.rising, ...data.cross_source]) {
      if (seen.has(event.id)) continue
      const haystack = [event.title, event.summary || '', ...event.keywords].join(' ').toLowerCase()
      if (watchKeywords.some((keyword) => haystack.includes(keyword.toLowerCase()))) {
        seen.add(event.id)
        matches.push(event)
      }
    }
    return matches.slice(0, 6)
  })()

  return (
    <div className="page">
      <PageHeader
        eyebrow="Overview"
        title="今日热点雷达"
        sub="把分散的公开信息聚合成事件，保留来源与证据。热度只做来源内归一化，不跨平台相加。"
        actions={
          <button className="btn" onClick={reload} disabled={loading}>
            <Icon name="refresh" size={14} /> 刷新
          </button>
        }
      />

      <div className="stat-grid">
        <div className="card stat accent">
          <div className="label">近 24 小时事件</div>
          <div className="value">{data.event_count_24h}</div>
          <div className="foot">聚合后的独立事件</div>
        </div>
        <div className="card stat">
          <div className="label">近 24 小时来源内容</div>
          <div className="value">{data.item_count_24h}</div>
          <div className="foot">去重后的来源条目</div>
        </div>
        <div className="card stat">
          <div className="label">商业机会假设</div>
          <div className="value">{data.opportunity_count}</div>
          <div className="foot">均为待验证假设，不是市场结论</div>
        </div>
        <div className="card stat">
          <div className="label">数据源</div>
          <div className="value">
            {data.enabled_sources}
            <span style={{ fontSize: 14, color: 'var(--ink-faint)', fontWeight: 500 }}>
              {' '}
              / {data.source_count}
            </span>
          </div>
          <div className="foot">{healthy} 个来源健康</div>
        </div>
      </div>

      <div className="grid grid-main-side" style={{ marginBottom: 16 }}>
        <section className="card">
          <div className="card-head">
            <div>
              <h2>今日热点</h2>
              <div className="hint">按归一化热度排序，点击进入事件详情</div>
            </div>
            <Link to="/events" className="btn small ghost">
              查看全部 <Icon name="arrow" size={13} />
            </Link>
          </div>
          <div style={{ padding: '6px 14px 10px' }}>
            {data.today.length === 0 ? (
              <EmptyState
                title="还没有事件"
                desc="采集 Worker 运行后，这里会显示第一批事件。可以检查数据源页面中的健康状态。"
                action={
                  <Link to="/sources" className="btn small">
                    查看数据源
                  </Link>
                }
              />
            ) : (
              <div className="event-list" style={{ paddingTop: 10 }}>
                {data.today.map((event, index) => (
                  <EventCard key={event.id} event={event} rank={index + 1} />
                ))}
              </div>
            )}
          </div>
        </section>

        <div className="stack">
          <section className="card">
            <div className="card-head">
              <h2>快速上升</h2>
              <span className="hint">趋势信号</span>
            </div>
            <div style={{ padding: '4px 18px 10px' }}>
              {data.rising.length === 0 ? (
                <EmptyState title="暂无趋势数据" desc="至少两个完整快照后才会计算增长。" />
              ) : (
                data.rising.slice(0, 6).map((event) => <MiniEvent key={event.id} event={event} />)
              )}
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <h2>跨来源事件</h2>
              <span className="hint">≥ 2 个来源</span>
            </div>
            <div style={{ padding: '4px 18px 10px' }}>
              {data.cross_source.length === 0 ? (
                <EmptyState
                  title="暂无跨来源事件"
                  desc="同一事件被多个来源报道时，会在这里出现。"
                />
              ) : (
                data.cross_source
                  .slice(0, 6)
                  .map((event) => <MiniEvent key={event.id} event={event} />)
              )}
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <h2>关注词命中</h2>
              <span className="hint">{watchKeywords.length} 个关键词</span>
            </div>
            <div style={{ padding: '4px 18px 10px' }}>
              {watchKeywords.length === 0 ? (
                <EmptyState
                  title="尚未设置关注关键词"
                  desc="在设置中填写关注词，总览会高亮相关事件。"
                  action={
                    <Link to="/settings" className="btn small">
                      前往设置
                    </Link>
                  }
                />
              ) : watchMatches.length === 0 ? (
                <EmptyState
                  title="今日暂无命中"
                  desc={`关注词：${watchKeywords.join('、')}`}
                />
              ) : (
                watchMatches.map((event) => <MiniEvent key={event.id} event={event} />)
              )}
            </div>
          </section>
        </div>
      </div>

      <section className="card">
        <div className="card-head">
          <h2>数据源健康</h2>
          <div className="hint">采集失败会标记为缺失，不会被解释为热度下降</div>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>来源</th>
                <th>状态</th>
                <th>24h 成功率</th>
                <th>最近成功</th>
                <th>每次条目</th>
              </tr>
            </thead>
            <tbody>
              {data.sources.map((source) => (
                <HealthRow key={source.source_id} source={source} />
              ))}
            </tbody>
          </table>
        </div>
        <div className="card-pad" style={{ paddingTop: 10, paddingBottom: 12 }}>
          <div className="inline-note">
            事件状态：{statusLabel('discovered')} → {statusLabel('rising')} →{' '}
            {statusLabel('peak')} → {statusLabel('declining')} → {statusLabel('archived')}。
            采集配额、条款与署名要求见{' '}
            <Link to="/sources" style={{ color: 'var(--brand)' }}>
              数据源
            </Link>
            。
          </div>
        </div>
      </section>
    </div>
  )
}
