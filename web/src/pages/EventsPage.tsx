import { useEffect, useMemo, useState } from 'react'
import { api } from '../lib/api'
import { useApi } from '../lib/useApi'
import type { RadarEvent } from '../lib/types'
import { EmptyState, ErrorState, Icon, Loading, PageHeader } from '../components/common'
import { EventCard } from '../components/EventCard'
import { getPreferences } from '../lib/prefs'

const REGIONS = [
  ['', '全部区域'],
  ['CN', '中国'],
  ['US', '美国'],
  ['GB', '英国'],
  ['JP', '日本'],
  ['EU', '欧洲'],
  ['global', '全球'],
]

const CATEGORIES = [
  ['', '全部分类'],
  ['tech', '科技'],
  ['finance', '财经'],
  ['policy', '政策'],
  ['society', '社会'],
  ['world', '国际'],
  ['health', '健康'],
  ['sports', '体育'],
  ['entertainment', '娱乐'],
  ['gaming', '游戏'],
  ['pets', '宠物'],
  ['lifestyle', '生活'],
  ['education', '教育'],
  ['science', '科学'],
  ['general', '综合'],
]

type Channel = 'radar' | 'latest'

export function EventsPage() {
  const prefs = getPreferences()
  const [channel, setChannel] = useState<Channel>('radar')
  const [q, setQ] = useState('')
  const [debouncedQ, setDebouncedQ] = useState('')
  const [region, setRegion] = useState(prefs.region)
  const [language, setLanguage] = useState(prefs.language)
  const [category, setCategory] = useState('')
  const [status, setStatus] = useState('')
  const [timeRange, setTimeRange] = useState('24')
  const [sort, setSort] = useState('hot')
  const [crossOnly, setCrossOnly] = useState(false)

  const switchChannel = (next: Channel) => {
    setChannel(next)
    setTimeRange(next === 'radar' ? '24' : '')
    setSort(next === 'radar' ? 'hot' : 'recent')
  }

  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQ(q.trim()), 350)
    return () => window.clearTimeout(timer)
  }, [q])

  const since = useMemo(() => {
    if (!timeRange) return undefined
    const hours = Number(timeRange)
    return new Date(Date.now() - hours * 3600 * 1000).toISOString()
  }, [timeRange])

  const query = useMemo(
    () => ({
      channel,
      q: debouncedQ || undefined,
      region: region || undefined,
      language: language || undefined,
      category: category || undefined,
      status: status || undefined,
      since,
      sort,
      min_sources: crossOnly ? 2 : undefined,
      limit: 20,
    }),
    [channel, debouncedQ, region, language, category, status, since, sort, crossOnly],
  )

  const first = useApi((signal) => api.events(query, signal), [JSON.stringify(query)])
  const [extra, setExtra] = useState<RadarEvent[]>([])
  const [nextCursor, setNextCursor] = useState('')
  const [loadingMore, setLoadingMore] = useState(false)
  const [moreError, setMoreError] = useState<Error | null>(null)

  useEffect(() => {
    setExtra([])
    setNextCursor(first.data?.next_cursor || '')
  }, [first.data])

  const events = [...(first.data?.data || []), ...extra]

  const loadMore = async () => {
    if (!nextCursor || loadingMore) return
    setLoadingMore(true)
    setMoreError(null)
    try {
      const response = await api.events({ ...query, cursor: nextCursor })
      setExtra((current) => [...current, ...response.data])
      setNextCursor(response.next_cursor || '')
    } catch (err) {
      setMoreError(err as Error)
    } finally {
      setLoadingMore(false)
    }
  }

  return (
    <div className="page">
      <PageHeader
        eyebrow="Hot Radar"
        title={channel === 'radar' ? '热点雷达' : '最新收录'}
        sub={
          channel === 'radar'
            ? '只显示多内容、多来源、上升/峰值或高分事件。缺少基线数据的事件会明确标记「数据不足」，不伪造趋势。'
            : '按更新时间展示全部事件，保留完整来源与证据。雷达只收录其中通过质量门槛的部分。'
        }
        actions={
          <button className="btn" onClick={first.reload} disabled={first.loading}>
            <Icon name="refresh" size={14} /> 刷新
          </button>
        }
      />

      <div className="channel-row">
        <div className="channel-tabs" role="tablist" aria-label="事件通道">
          <button
            type="button"
            role="tab"
            aria-selected={channel === 'radar'}
            className={channel === 'radar' ? 'active' : ''}
            onClick={() => switchChannel('radar')}
          >
            热点雷达
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={channel === 'latest'}
            className={channel === 'latest' ? 'active' : ''}
            onClick={() => switchChannel('latest')}
          >
            最新收录
          </button>
        </div>
        <span className="inline-note">
          {channel === 'radar'
            ? '门槛：≥2 条内容、≥2 个来源、上升/峰值，或热度达到阈值'
            : '全部未归档事件，按更新时间倒序'}
        </span>
      </div>

      <div className="card filter-bar">
        <div className="field search">
          <label htmlFor="event-search">关键词</label>
          <input
            id="event-search"
            className="input"
            placeholder="搜索事件标题或摘要…"
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
        <div className="field compact">
          <label htmlFor="event-region">区域</label>
          <select
            id="event-region"
            className="select"
            value={region}
            onChange={(e) => setRegion(e.target.value)}
          >
            {REGIONS.map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
        </div>
        <div className="field compact">
          <label htmlFor="event-category">分类</label>
          <select
            id="event-category"
            className="select"
            value={category}
            onChange={(e) => setCategory(e.target.value)}
          >
            {CATEGORIES.map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
        </div>
        <div className="field compact">
          <label htmlFor="event-language">语言</label>
          <select
            id="event-language"
            className="select"
            value={language}
            onChange={(e) => setLanguage(e.target.value)}
          >
            <option value="">全部语言</option>
            <option value="zh">中文</option>
            <option value="en">英文</option>
            <option value="ja">日文</option>
            <option value="ko">韩文</option>
            <option value="ru">俄文</option>
            <option value="ar">阿拉伯文</option>
            <option value="es">西班牙文</option>
            <option value="fr">法文</option>
            <option value="de">德文</option>
            <option value="und">未识别</option>
          </select>
        </div>
        <div className="field compact">
          <label htmlFor="event-time">时间范围</label>
          <select
            id="event-time"
            className="select"
            value={timeRange}
            onChange={(e) => setTimeRange(e.target.value)}
          >
            <option value="">全部时间</option>
            <option value="24">近 24 小时</option>
            <option value="72">近 3 天</option>
            <option value="168">近 7 天</option>
            <option value="720">近 30 天</option>
          </select>
        </div>
        <div className="field compact">
          <label htmlFor="event-status">状态</label>
          <select
            id="event-status"
            className="select"
            value={status}
            onChange={(e) => setStatus(e.target.value)}
          >
            <option value="">全部状态</option>
            <option value="discovered">新发现</option>
            <option value="rising">上升</option>
            <option value="peak">峰值</option>
            <option value="declining">下降</option>
            <option value="archived">已归档</option>
          </select>
        </div>
        <div className="field compact">
          <label htmlFor="event-sort">排序</label>
          <select
            id="event-sort"
            className="select"
            value={sort}
            onChange={(e) => setSort(e.target.value)}
          >
            <option value="hot">综合热度</option>
            <option value="trend">趋势</option>
            <option value="recent">最新更新</option>
          </select>
        </div>
        <div className="filter-actions">
          <label className="checkbox">
            <input
              type="checkbox"
              checked={crossOnly}
              onChange={(e) => setCrossOnly(e.target.checked)}
            />
            仅跨来源
          </label>
        </div>
      </div>

      {first.error && <ErrorState error={first.error} onRetry={first.reload} />}
      {first.loading && !first.data && <Loading label="读取事件列表…" />}

      {!first.loading && !first.error && events.length === 0 && (
        <div className="card">
          <EmptyState
            title={channel === 'radar' ? '雷达内没有达标事件' : '没有匹配的事件'}
            desc={
              channel === 'radar'
                ? '当前时间范围内没有满足质量门槛的事件。可以切换到「最新收录」查看全部内容，或放宽时间范围。'
                : '尝试放宽筛选条件，或等待采集 Worker 运行。无数据时不会展示伪造结果。'
            }
          />
        </div>
      )}

      {events.length > 0 && (
        <>
          <div className="meta-row" style={{ marginBottom: 10 }}>
            <span>共显示 {events.length} 个事件</span>
            {first.data?.notes && <span className="inline-note">{first.data.notes}</span>}
          </div>
          <div className="event-list">
            {events.map((event, index) => (
              <EventCard key={event.id} event={event} rank={index + 1} />
            ))}
          </div>
          {moreError && (
            <div style={{ marginTop: 12 }}>
              <ErrorState error={moreError} />
            </div>
          )}
          {nextCursor && (
            <div className="pagination">
              <button className="btn" onClick={loadMore} disabled={loadingMore}>
                {loadingMore ? '加载中…' : '加载更多'}
              </button>
            </div>
          )}
        </>
      )}
    </div>
  )
}
