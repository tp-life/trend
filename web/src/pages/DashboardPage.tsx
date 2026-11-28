import { Link } from 'react-router-dom'
import { api } from '../lib/api'
import { useApi } from '../lib/useApi'
import type { RadarEvent, SourceHealth } from '../lib/types'
import {
  formatPercent,
  healthLabel,
  relativeTime,
} from '../lib/format'
import { EmptyState, ErrorState, Icon, Loading, PageHeader } from '../components/common'
import { EventCard, SourceChips } from '../components/EventCard'
import { getPreferences } from '../lib/prefs'

function MiniEvent({ event }: { event: RadarEvent }) {
  const hotDisplay = event.hot_score === null ? '—' : Math.round(event.hot_score * 100)
  return (
    <div className="mini-event">
      <Link to={`/events/${event.id}`} className="mini-event-title">
        {event.title}
      </Link>
      <div className="meta-row" style={{ marginTop: 6 }}>
        <SourceChips sources={event.sources} max={2} />
        <span className="mono" style={{ marginLeft: 'auto', color: 'var(--accent)', fontWeight: 650 }}>
          {hotDisplay}
        </span>
      </div>
    </div>
  )
}

function HealthRow({ source }: { source: SourceHealth }) {
  return (
    <tr>
      <td>
        <Link
          to={`/events?source=${encodeURIComponent(source.code)}&channel=latest`}
          style={{ fontWeight: 600, color: 'var(--ink)' }}
          title={`按来源查看「${source.name}」的事件`}
        >
          {source.name}
        </Link>
        <div className="mono" style={{ color: 'var(--ink-faint)', marginTop: 1 }}>
          {source.code}
        </div>
      </td>
      <td>
        <span className={`status-dot ${source.last_health_status}`}>
          {healthLabel(source.last_health_status)}
        </span>
      </td>
      <td className="num" style={{ fontWeight: 600 }}>
        {source.event_count ?? 0}
      </td>
      <td className="num">
        {source.success_rate_24h === null ? '—' : formatPercent(source.success_rate_24h, 0)}
      </td>
      <td style={{ color: 'var(--ink-soft)' }}>
        {source.last_success_at ? relativeTime(source.last_success_at) : '等待首次运行'}
      </td>
      <td className="num" style={{ color: 'var(--ink-soft)' }}>
        {source.items_per_run === null ? '—' : source.items_per_run.toFixed(0)}
      </td>
    </tr>
  )
}

export function DashboardPage() {
  const { data, error, loading, reload } = useApi((signal) => api.dashboard(signal))

  if (loading && !data) {
    return (
      <div className="page">
        <PageHeader eyebrow="Overview" title="今日热点雷达" sub="正在读取今日热点与新闻源状态…" />
        <Loading />
      </div>
    )
  }
  if (error && !data) {
    return (
      <div className="page">
        <PageHeader eyebrow="Overview" title="今日热点雷达" />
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
        sub="聚焦免认证国内外主流新闻与实时热榜，按跨源共振、时效新鲜度与多来源均衡排序。"
        actions={
          <>
            <Link to="/events" className="btn">
              <Icon name="radar" size={14} /> 浏览全部热点
            </Link>
            <button className="btn" onClick={reload} disabled={loading}>
              <Icon name="refresh" size={14} /> 刷新
            </button>
          </>
        }
      />

      <div className="stat-grid">
        <div className="card stat accent">
          <div className="label">
            <span>近 24 小时事件</span>
            <span className="stat-icon">
              <Icon name="flame" size={14} />
            </span>
          </div>
          <div className="value">{data.event_count_24h.toLocaleString()}</div>
          <div className="foot">跨源聚类后的独立事件</div>
        </div>
        <div className="card stat">
          <div className="label">
            <span>近 24 小时收录</span>
            <span className="stat-icon">
              <Icon name="layers" size={14} />
            </span>
          </div>
          <div className="value">{data.item_count_24h.toLocaleString()}</div>
          <div className="foot">去重并过滤广告后的报道</div>
        </div>
        <div className="card stat">
          <div className="label">
            <span>商业机会假设</span>
            <span className="stat-icon">
              <Icon name="target" size={14} />
            </span>
          </div>
          <div className="value">{data.opportunity_count}</div>
          <div className="foot">均绑定来源证据，待验证</div>
        </div>
        <div className="card stat">
          <div className="label">
            <span>主流新闻源</span>
            <span className="stat-icon">
              <Icon name="source" size={14} />
            </span>
          </div>
          <div className="value">
            {data.enabled_sources}
            <span style={{ fontSize: 15, color: 'var(--ink-faint)', fontWeight: 500 }}>
              {' '}
              / {data.source_count}
            </span>
          </div>
          <div className="foot">{healthy} 个运行健康 · 全部免认证</div>
        </div>
      </div>

      <div className="grid grid-main-side" style={{ marginBottom: 20 }}>
        <section className="card">
          <div className="card-head">
            <div>
              <h2>今日热点精选</h2>
              <div className="hint">跨源共识优先，单来源最多 2 条防刷屏 · 点击来源标签可一键筛选</div>
            </div>
            <Link to="/events" className="btn small ghost">
              全部热点 <Icon name="arrow" size={13} />
            </Link>
          </div>
          {data.today.length === 0 ? (
            <EmptyState
              title="还没有热点事件"
              desc="采集 Worker 正在运行，稍后刷新即可看到第一批主流新闻热点。"
              action={
                <Link to="/sources" className="btn small">
                  查看新闻源状态
                </Link>
              }
            />
          ) : (
            <div className="event-list editorial">
              {data.today.map((event, index) => (
                <EventCard key={event.id} event={event} rank={index + 1} />
              ))}
            </div>
          )}
        </section>

        <div className="stack">
          <section className="card">
            <div className="card-head">
              <h2>快速升温</h2>
              <span className="hint">趋势异动</span>
            </div>
            <div style={{ padding: '2px 20px 8px' }}>
              {data.rising.length === 0 ? (
                <EmptyState title="暂无升温趋势" desc="至少两个完整快照后才会计算增长。" />
              ) : (
                data.rising.slice(0, 5).map((event) => <MiniEvent key={event.id} event={event} />)
              )}
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <h2>跨源共识</h2>
              <span className="hint">≥ 2 媒体报道</span>
            </div>
            <div style={{ padding: '2px 20px 8px' }}>
              {data.cross_source.length === 0 ? (
                <EmptyState
                  title="暂无跨源共识"
                  desc="同一事件被多个独立媒体报道时，会优先汇总于此。"
                />
              ) : (
                data.cross_source
                  .slice(0, 5)
                  .map((event) => <MiniEvent key={event.id} event={event} />)
              )}
            </div>
          </section>

          <section className="card">
            <div className="card-head">
              <h2>关注词命中</h2>
              <span className="hint">{watchKeywords.length} 个词</span>
            </div>
            <div style={{ padding: '2px 20px 8px' }}>
              {watchKeywords.length === 0 ? (
                <EmptyState
                  title="未设置关注关键词"
                  desc="在偏好设置中填写关注领域，总览会自动追踪命中事件。"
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
          <div>
            <h2>主流新闻源健康</h2>
            <div className="hint">全部免登录 / 免 API Key · 点击来源名可直接筛选该来源事件</div>
          </div>
          <Link to="/sources" className="btn small ghost">
            管理新闻源 <Icon name="arrow" size={13} />
          </Link>
        </div>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>来源</th>
                <th>状态</th>
                <th>活跃事件</th>
                <th>24h 成功率</th>
                <th>最近同步</th>
                <th>每次抓取</th>
              </tr>
            </thead>
            <tbody>
              {data.sources.map((source) => (
                <HealthRow key={source.source_id} source={source} />
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  )
}
