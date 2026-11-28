import { Link } from 'react-router-dom'
import type { EventSource, RadarEvent } from '../lib/types'
import {
  categoryLabel,
  formatPercent,
  regionLabel,
  relativeTime,
  statusLabel,
  trendLabel,
} from '../lib/format'
import { Badge, Icon } from './common'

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

/**
 * Picks a single non-redundant momentum badge so cards never show overlapping
 * pills like both "峰值" and "高位" or both "新发现" and "平稳".
 */
function momentumSignal(event: RadarEvent): { label: string; tone: 'teal' | 'amber' | 'red' } | null {
  if (event.trend_label === 'rising' || event.status === 'rising') {
    return { label: '升温', tone: 'teal' }
  }
  if (event.trend_label === 'peak' || event.status === 'peak') {
    return { label: '高位', tone: 'amber' }
  }
  if (event.trend_label === 'declining' || event.status === 'declining') {
    return { label: '回落', tone: 'red' }
  }
  return null
}

function growthDisplay(growth: number | null): { text: string; cls: string } {
  if (growth === null || Number.isNaN(growth)) {
    return { text: '新收录', cls: '' }
  }
  if (Math.abs(growth) < 0.02) {
    return { text: '热度平稳', cls: '' }
  }
  return {
    text: `${growth > 0 ? '+' : ''}${formatPercent(growth, 0)}`,
    cls: growth > 0 ? 'up' : 'down',
  }
}

export function SourceChips({
  sources,
  onSelectSource,
  max = 4,
}: {
  sources?: EventSource[]
  onSelectSource?: (code: string) => void
  max?: number
}) {
  if (!sources || sources.length === 0) return null
  const shown = sources.slice(0, max)
  const rest = sources.length - shown.length
  return (
    <span className="source-chip-group">
      {shown.map((src) =>
        onSelectSource ? (
          <button
            key={src.code}
            type="button"
            className="source-chip"
            title={`按来源筛选：${src.name}`}
            onClick={(e) => {
              e.preventDefault()
              e.stopPropagation()
              onSelectSource(src.code)
            }}
          >
            {src.name}
            {src.count > 1 ? ` ×${src.count}` : ''}
          </button>
        ) : (
          <Link
            key={src.code}
            to={`/events?source=${encodeURIComponent(src.code)}&channel=latest`}
            className="source-chip"
            title={`查看来自「${src.name}」的事件`}
            onClick={(e) => e.stopPropagation()}
          >
            {src.name}
            {src.count > 1 ? ` ×${src.count}` : ''}
          </Link>
        ),
      )}
      {rest > 0 && <span className="source-chip more">+{rest}</span>}
    </span>
  )
}

export function EventCard({
  event,
  rank,
  onSelectSource,
}: {
  event: RadarEvent
  rank?: number
  onSelectSource?: (code: string) => void
}) {
  const sources = event.sources || []
  const signal = momentumSignal(event)
  const growth = growthDisplay(event.growth)
  const hotPct = event.hot_score === null ? 0 : Math.max(4, Math.min(100, Math.round(event.hot_score * 100)))
  const hotDisplay = event.hot_score === null ? '—' : Math.round(event.hot_score * 100)
  const rankClass =
    rank === 1 ? 'top-1' : rank === 2 ? 'top-2' : rank === 3 ? 'top-3' : ''

  return (
    <article className="event-card">
      {rank !== undefined && (
        <div className="event-rank">
          <span className={`rank-num ${rankClass}`}>{String(rank).padStart(2, '0')}</span>
        </div>
      )}
      <div className="event-body">
        <div className="event-kicker">
          {sources.length > 0 && <SourceChips sources={sources} onSelectSource={onSelectSource} />}
          {event.source_count >= 2 && (
            <span className="consensus-pill">{event.source_count} 源共振</span>
          )}
          {signal && <Badge tone={signal.tone}>{signal.label}</Badge>}
        </div>

        <Link to={`/events/${event.id}`} className="event-title">
          {event.title}
        </Link>

        {event.summary && <p className="event-summary">{event.summary}</p>}

        <div className="meta-row event-meta">
          <span>{categoryLabel(event.category)}</span>
          <span className="dot" />
          <span>{regionLabel(event.region)}</span>
          {event.item_count > 1 && (
            <>
              <span className="dot" />
              <span>{event.item_count} 篇报道</span>
            </>
          )}
          <span className="dot" />
          <span>{relativeTime(event.last_seen_at)}</span>
          {event.primary_url && (
            <>
              <span className="dot" />
              <a
                href={event.primary_url}
                target="_blank"
                rel="noreferrer"
                className="source-link-ext"
              >
                阅读原文 <Icon name="external" size={11} />
              </a>
            </>
          )}
        </div>
      </div>

      <div className="event-side">
        <div className="heat-readout">
          <div className="heat-top">
            <span className="heat-label">热度</span>
            <span className={`heat-num ${hotPct >= 70 ? 'hot' : ''}`}>{hotDisplay}</span>
          </div>
          <div className="heat-meter" aria-hidden="true">
            <div className="heat-meter-fill" style={{ width: `${hotPct}%` }} />
          </div>
        </div>
        <div className={`heat-sub ${growth.cls}`}>{growth.text}</div>
      </div>
    </article>
  )
}
