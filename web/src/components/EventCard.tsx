import { Link } from 'react-router-dom'
import type { RadarEvent } from '../lib/types'
import {
  categoryLabel,
  formatPercent,
  formatScore,
  regionLabel,
  relativeTime,
  statusLabel,
  trendLabel,
} from '../lib/format'
import { Badge } from './common'

function statusTone(status: string): 'neutral' | 'teal' | 'amber' | 'red' | 'blue' | 'violet' {
  switch (status) {
    case 'rising':
      return 'teal'
    case 'peak':
      return 'amber'
    case 'declining':
      return 'red'
    case 'archived':
      return 'neutral'
    default:
      return 'blue'
  }
}

export function statusBadge(status: string) {
  return <Badge tone={statusTone(status)}>{statusLabel(status)}</Badge>
}

export function trendBadge(label: string | null) {
  const tone =
    label === 'rising'
      ? 'teal'
      : label === 'peak'
        ? 'amber'
        : label === 'declining'
          ? 'red'
          : label === 'data_insufficient' || label === 'insufficient_history'
            ? 'neutral'
            : 'blue'
  return <Badge tone={tone}>{trendLabel(label)}</Badge>
}

export function EventCard({ event, rank }: { event: RadarEvent; rank?: number }) {
  const top = rank !== undefined && rank <= 3
  return (
    <article className="event-card">
      {rank !== undefined && (
        <div className="event-rank">
          <span className={`rank-num ${top ? 'top' : ''}`}>{String(rank).padStart(2, '0')}</span>
          <span className="rank-line" />
        </div>
      )}
      <div className="event-body">
        <Link to={`/events/${event.id}`} className="event-title">
          {event.title}
        </Link>
        {event.summary && <p className="event-summary">{event.summary}</p>}
        <div className="meta-row event-meta">
          {statusBadge(event.status)}
          {trendBadge(event.trend_label)}
          <Badge tone="neutral">{categoryLabel(event.category)}</Badge>
          <span>{regionLabel(event.region)}</span>
          <span className="dot" />
          <span>{event.source_count} 个来源</span>
          <span className="dot" />
          <span>{event.item_count} 条内容</span>
          <span className="dot" />
          <span>更新于 {relativeTime(event.last_seen_at)}</span>
        </div>
      </div>
      <div className="event-side">
        <div className="score-stack">
          <div className="score-item">
            <div className="label">热度</div>
            <div className="value hot">{formatScore(event.hot_score)}</div>
          </div>
          <div className="score-item">
            <div className="label">趋势</div>
            <div className="value trend">{formatScore(event.trend_score)}</div>
          </div>
        </div>
        <div className={`delta ${event.growth !== null && event.growth < 0 ? 'down' : 'up'}`}>
          {event.growth === null ? '增长数据不足' : `增长 ${formatPercent(event.growth)}`}
        </div>
        {event.source_count >= 2 && <Badge tone="blue">跨来源</Badge>}
      </div>
    </article>
  )
}
