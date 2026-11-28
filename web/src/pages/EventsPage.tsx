import { useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { api } from '../lib/api'
import { useApi } from '../lib/useApi'
import type { RadarEvent, SourceHealth } from '../lib/types'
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
  ['lifestyle', '生活'],
  ['education', '教育'],
  ['science', '科学'],
  ['general', '综合'],
]

type Channel = 'radar' | 'latest'

export function EventsPage() {
  const prefs = getPreferences()
  const [searchParams, setSearchParams] = useSearchParams()
  const initialChannel: Channel = searchParams.get('channel') === 'latest' ? 'latest' : 'radar'
  const initialSource = searchParams.get('source') || ''
  const initialQ = searchParams.get('q') || ''

  const [channel, setChannel] = useState<Channel>(initialChannel)
  const [source, setSource] = useState(initialSource)
  const [q, setQ] = useState(initialQ)
  const [debouncedQ, setDebouncedQ] = useState(initialQ)
  const [region, setRegion] = useState(prefs.region)
  const [language, setLanguage] = useState(prefs.language)
  const [category, setCategory] = useState('')
  const [status, setStatus] = useState('')
  const [timeRange, setTimeRange] = useState(initialChannel === 'radar' ? '24' : '')
  const [sort, setSort] = useState(initialChannel === 'radar' ? 'hot' : 'recent')
  const [crossOnly, setCrossOnly] = useState(false)
  const [showAdvanced, setShowAdvanced] = useState(false)

  useEffect(() => {
    const paramSource = searchParams.get('source') || ''
    const paramChannel = searchParams.get('channel')
    const paramQ = searchParams.get('q')
    if (paramSource !== source) setSource(paramSource)
    if (paramChannel === 'latest' || paramChannel === 'radar') {
      if (paramChannel !== channel) {
        setChannel(paramChannel)
        setTimeRange(paramChannel === 'radar' ? '24' : '')
        setSort(paramChannel === 'radar' ? 'hot' : 'recent')
      }
    }
    if (paramQ !== null && paramQ !== q) {
      setQ(paramQ)
      setDebouncedQ(paramQ.trim())
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [searchParams])

  const updateUrlParams = (nextSource: string, nextChannel: Channel) => {
    const next = new URLSearchParams(searchParams)
    if (nextSource) next.set('source', nextSource)
    else next.delete('source')
    if (nextChannel === 'latest') next.set('channel', 'latest')
    else next.delete('channel')
    setSearchParams(next, { replace: true })
  }

  const selectSource = (nextSource: string) => {
    setSource(nextSource)
    updateUrlParams(nextSource, channel)
  }

  const switchChannel = (next: Channel) => {
    setChannel(next)
    setTimeRange(next === 'radar' ? '24' : '')
    setSort(next === 'radar' ? 'hot' : 'recent')
    updateUrlParams(source, next)
  }

  const sourcesResp = useApi((signal) => api.sources(signal), [])
  const sourceOptions = useMemo(() => {
    const healthMap = new Map<string, SourceHealth>(
      (sourcesResp.data?.health || []).map((h) => [h.code, h]),
    )
    const list = (sourcesResp.data?.data || []).map((s) => ({
      code: s.code,
      name: s.name,
      enabled: s.enabled,
      eventCount: healthMap.get(s.code)?.event_count ?? 0,
    }))
    list.sort((a, b) => {
      if (b.eventCount !== a.eventCount) return b.eventCount - a.eventCount
      if (a.enabled !== b.enabled) return a.enabled ? -1 : 1
      return a.name.localeCompare(b.name, 'zh-CN')
    })
    return list
  }, [sourcesResp.data])

  const quickSources = useMemo(
    () => sourceOptions.filter((s) => s.eventCount > 0 || s.enabled || s.code === source),
    [sourceOptions, source],
  )

  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQ(q.trim()), 300)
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
      source: source || undefined,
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
    [channel, source, debouncedQ, region, language, category, status, since, sort, crossOnly],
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

  const activeAdvancedCount =
    (region ? 1 : 0) + (language ? 1 : 0) + (status ? 1 : 0) + (crossOnly ? 1 : 0)

  const clearAllFilters = () => {
    setQ('')
    setDebouncedQ('')
    setRegion('')
    setLanguage('')
    setCategory('')
    setStatus('')
    setCrossOnly(false)
    selectSource('')
  }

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
            ? '优先呈现跨来源共识、高排名实时热榜与高时效主流要闻。点击任意来源标签即可按来源查找。'
            : '按更新时间展示全部主流新闻与热榜收录，保留完整来源与原文链接。'
        }
        actions={
          <div className="btn-row">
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
            <button className="btn" onClick={first.reload} disabled={first.loading}>
              <Icon name="refresh" size={14} /> 刷新
            </button>
          </div>
        }
      />

      <div className="card filter-shell">
        <div className="filter-primary-row">
          <div className="search-input-wrap">
            <Icon name="search" size={15} />
            <input
              id="event-search"
              className="input"
              placeholder="搜索标题、摘要或来源（如 百度、微博、36氪、CNBC）…"
              value={q}
              onChange={(e) => setQ(e.target.value)}
            />
          </div>

          <select
            aria-label="分类筛选"
            className="select filter-select"
            value={category}
            onChange={(e) => setCategory(e.target.value)}
          >
            {CATEGORIES.map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>

          <select
            aria-label="时间范围"
            className="select filter-select"
            value={timeRange}
            onChange={(e) => setTimeRange(e.target.value)}
          >
            <option value="">全部时间</option>
            <option value="24">近 24 小时</option>
            <option value="72">近 3 天</option>
            <option value="168">近 7 天</option>
            <option value="720">近 30 天</option>
          </select>

          <select
            aria-label="排序方式"
            className="select filter-select"
            value={sort}
            onChange={(e) => setSort(e.target.value)}
          >
            <option value="hot">按综合热度</option>
            <option value="trend">按升温趋势</option>
            <option value="recent">按最新更新</option>
          </select>

          <button
            type="button"
            className={`btn ${showAdvanced || activeAdvancedCount > 0 ? 'primary' : ''}`}
            style={{ height: 36 }}
            onClick={() => setShowAdvanced((v) => !v)}
          >
            <Icon name="sliders" size={14} />
            筛选{activeAdvancedCount > 0 ? ` (${activeAdvancedCount})` : ''}
          </button>
        </div>

        {showAdvanced && (
          <div className="filter-secondary-row">
            <div className="field">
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
            <div className="field">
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
              </select>
            </div>
            <div className="field">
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
            <div style={{ display: 'flex', alignItems: 'center', gap: 12, paddingBottom: 6 }}>
              <label className="checkbox">
                <input
                  type="checkbox"
                  checked={crossOnly}
                  onChange={(e) => setCrossOnly(e.target.checked)}
                />
                仅跨来源共识
              </label>
              {(activeAdvancedCount > 0 || source || category || q) && (
                <button type="button" className="btn small ghost" onClick={clearAllFilters}>
                  重置全部
                </button>
              )}
            </div>
          </div>
        )}
      </div>

      {quickSources.length > 0 && (
        <div className="source-filter-bar" role="group" aria-label="按来源快速筛选">
          <span className="source-filter-label">来源：</span>
          <button
            type="button"
            className={`source-filter-chip ${source === '' ? 'active' : ''}`}
            onClick={() => selectSource('')}
          >
            全部
          </button>
          {quickSources.map((s) => (
            <button
              key={s.code}
              type="button"
              className={`source-filter-chip ${source === s.code ? 'active' : ''}`}
              onClick={() => selectSource(source === s.code ? '' : s.code)}
            >
              <span>{s.name}</span>
              {s.eventCount > 0 && <span className="count">{s.eventCount}</span>}
            </button>
          ))}
        </div>
      )}

      {first.error && <ErrorState error={first.error} onRetry={first.reload} />}
      {first.loading && !first.data && <Loading label="读取热点列表…" />}

      {!first.loading && !first.error && events.length === 0 && (
        <div className="card">
          <EmptyState
            title={channel === 'radar' ? '雷达内没有达标事件' : '没有匹配的事件'}
            desc={
              channel === 'radar'
                ? '当前筛选条件下没有满足热点质量门槛的事件。可以切换到「最新收录」查看全部内容，或放宽筛选条件。'
                : '尝试放宽筛选条件，或前往新闻源管理页触发采集。'
            }
            action={
              channel === 'radar' ? (
                <button
                  type="button"
                  className="btn small primary"
                  onClick={() => switchChannel('latest')}
                >
                  切换到「最新收录」
                </button>
              ) : (
                <button type="button" className="btn small" onClick={clearAllFilters}>
                  重置筛选
                </button>
              )
            }
          />
        </div>
      )}

      {events.length > 0 && (
        <>
          <div className="meta-row" style={{ marginBottom: 12 }}>
            <span>显示 {events.length} 个事件</span>
            {source && (
              <>
                <span className="dot" />
                <span style={{ color: 'var(--ink)' }}>
                  来源：<strong>{sourceOptions.find((s) => s.code === source)?.name || source}</strong>
                </span>
              </>
            )}
            {crossOnly && (
              <>
                <span className="dot" />
                <span style={{ color: 'var(--blue)' }}>仅跨来源共识</span>
              </>
            )}
          </div>
          <div className="event-list">
            {events.map((event, index) => (
              <EventCard
                key={event.id}
                event={event}
                rank={index + 1}
                onSelectSource={selectSource}
              />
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
                {loadingMore ? '加载中…' : '加载更多热点'}
              </button>
            </div>
          )}
        </>
      )}
    </div>
  )
}
