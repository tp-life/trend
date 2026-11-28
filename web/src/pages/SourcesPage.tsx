import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type ApiError } from '../lib/api'
import { useApi } from '../lib/useApi'
import type { Source, SourceHealth, SourceRun } from '../lib/types'
import {
  accessMethodLabel,
  formatFullDate,
  formatPercent,
  healthLabel,
  relativeTime,
  scheduleSummary,
} from '../lib/format'
import {
  Badge,
  EmptyState,
  ErrorState,
  Icon,
  Loading,
  PageHeader,
  Switch,
  useToast,
} from '../components/common'

const BUILTIN_CODES = new Set([
  'chinanews',
  'xinhua',
  'thepaper',
  '36kr',
  'tmtpost',
  'ithome',
  'infoq_cn',
  'baidu_hot',
  'weibo',
  'douyin',
  'bbc_world',
  'bbc_tech',
  'cnbc',
  'techcrunch',
  'hackernews',
])

const TIMEZONES = [
  'Asia/Shanghai',
  'UTC',
  'Asia/Tokyo',
  'Asia/Hong_Kong',
  'America/New_York',
  'Europe/London',
]

const HEADLESS_PRESETS: Array<{ value: string; label: string; defaultUrl: string }> = [
  { value: 'baidu_hot', label: '百度热搜 (baidu_hot)', defaultUrl: 'https://top.baidu.com/board?tab=realtime' },
  { value: 'weibo', label: '微博热搜 (weibo)', defaultUrl: 'https://s.weibo.com/top/summary' },
  { value: 'douyin', label: '抖音热榜 (douyin)', defaultUrl: 'https://www.douyin.com/hot' },
  { value: '36kr', label: '36氪快讯 (36kr)', defaultUrl: 'https://36kr.com/newsflashes' },
  { value: 'generic', label: '通用网页 CSS 规则 (generic)', defaultUrl: '' },
]

type SourceGroup = 'cn_news' | 'cn_tech_finance' | 'cn_hotlist' | 'global_news' | 'custom'

function sourceGroupOf(source: Source): SourceGroup {
  const g = typeof source.config?.group === 'string' ? source.config.group : ''
  if (g === 'cn_news' || g === 'cn_tech_finance' || g === 'cn_hotlist' || g === 'global_news') {
    return g
  }
  switch (source.code) {
    case 'chinanews':
    case 'xinhua':
    case 'thepaper':
      return 'cn_news'
    case '36kr':
    case 'tmtpost':
    case 'ithome':
    case 'infoq_cn':
      return 'cn_tech_finance'
    case 'baidu_hot':
    case 'weibo':
    case 'douyin':
      return 'cn_hotlist'
    case 'bbc_world':
    case 'bbc_tech':
    case 'cnbc':
    case 'techcrunch':
    case 'hackernews':
      return 'global_news'
    default:
      return 'custom'
  }
}

function groupLabel(group: SourceGroup): string {
  switch (group) {
    case 'cn_news':
      return '国内要闻'
    case 'cn_tech_finance':
      return '科技财经'
    case 'cn_hotlist':
      return '实时热榜'
    case 'global_news':
      return '国际主流'
    default:
      return '自定义源'
  }
}

interface Draft {
  accessMethod: string
  enabled: boolean
  scheduleType: 'interval' | 'daily_times' | 'cron'
  scheduleSeconds: number
  scheduleCron: string
  scheduleTimesText: string
  scheduleTimezone: string
  activeWindowStart: string
  activeWindowEnd: string
  notes: string
  // RSS feeds (newline or comma separated)
  feedsText: string
  // Headless browser config fields
  preset: string
  url: string
  waitSelector: string
  waitMs: number
  scrollTimes: number
  limit: number
  language: string
  itemSelector: string
  titleSelector: string
  linkSelector: string
  summarySelector: string
  scoreSelector: string
}

function strCfg(cfg: Record<string, unknown> | undefined, key: string, fallback = ''): string {
  const v = cfg?.[key]
  return typeof v === 'string' ? v : fallback
}

function numCfg(cfg: Record<string, unknown> | undefined, key: string, fallback: number): number {
  const v = cfg?.[key]
  return typeof v === 'number' && !Number.isNaN(v) ? v : fallback
}

function parseTimesInput(raw: string): string[] {
  return raw
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

function parseFeedsInput(raw: string): string[] {
  return raw
    .split(/[\n,]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

function initDraft(source: Source): Draft {
  const cfg = source.config || {}
  const st =
    source.schedule_type === 'daily_times' || source.schedule_type === 'cron'
      ? source.schedule_type
      : 'interval'
  const feeds: string[] = Array.isArray(cfg.feeds) ? (cfg.feeds as string[]) : []
  return {
    accessMethod: source.access_method || 'rss',
    enabled: source.enabled,
    scheduleType: st,
    scheduleSeconds: source.schedule_seconds || 1800,
    scheduleCron: source.schedule_cron || '0 */2 * * *',
    scheduleTimesText:
      source.schedule_times && source.schedule_times.length > 0
        ? source.schedule_times.join(', ')
        : '08:00, 12:30, 18:00, 22:00',
    scheduleTimezone: source.schedule_timezone || 'Asia/Shanghai',
    activeWindowStart: source.active_window_start || '',
    activeWindowEnd: source.active_window_end || '',
    notes: source.reviewer_notes || '',
    feedsText: feeds.join('\n'),
    preset: strCfg(
      cfg,
      'preset',
      HEADLESS_PRESETS.some((p) => p.value === source.code) ? source.code : 'generic',
    ),
    url: strCfg(cfg, 'url', ''),
    waitSelector: strCfg(cfg, 'wait_selector', ''),
    waitMs: numCfg(cfg, 'wait_ms', 2500),
    scrollTimes: numCfg(cfg, 'scroll_times', 0),
    limit: numCfg(cfg, 'limit', 50),
    language: strCfg(cfg, 'language', 'zh'),
    itemSelector: strCfg(cfg, 'item_selector', ''),
    titleSelector: strCfg(cfg, 'title_selector', ''),
    linkSelector: strCfg(cfg, 'link_selector', ''),
    summarySelector: strCfg(cfg, 'summary_selector', ''),
    scoreSelector: strCfg(cfg, 'score_selector', ''),
  }
}

function SourceCard({
  source,
  health,
  runs,
  expanded,
  editing,
  busy,
  onToggleRuns,
  onEdit,
  onSave,
  onCancel,
  onToggleEnabled,
  onTriggerNow,
  onDelete,
}: {
  source: Source
  health?: SourceHealth
  runs?: SourceRun[]
  expanded: boolean
  editing: boolean
  busy: boolean
  onToggleRuns: () => void
  onEdit: () => void
  onSave: (draft: Draft) => void
  onCancel: () => void
  onToggleEnabled: () => void
  onTriggerNow: () => void
  onDelete?: () => void
}) {
  const [draft, setDraft] = useState<Draft>(() => initDraft(source))
  const [tab, setTab] = useState<'schedule' | 'collector'>('schedule')

  const group = sourceGroupOf(source)
  const feeds: string[] = Array.isArray(source.config?.feeds)
    ? (source.config.feeds as string[])
    : []
  const targetUrl = typeof source.config?.url === 'string' ? source.config.url : ''

  const handleOpenEdit = () => {
    if (!editing) {
      setDraft(initDraft(source))
    }
    onEdit()
  }

  return (
    <article className="card source-card">
      <div className="source-head">
        <div style={{ minWidth: 0 }}>
          <div className="source-name-row">
            <span className="source-name">{source.name}</span>
            {health && (
              <span className={`status-dot ${health.last_health_status}`}>
                {healthLabel(health.last_health_status)}
              </span>
            )}
          </div>
          <div className="source-code">
            {groupLabel(group)} · {accessMethodLabel(source.access_method)} · {scheduleSummary(source)}
          </div>
        </div>
        <Switch
          checked={source.enabled}
          disabled={busy}
          label={source.enabled ? `停用 ${source.name}` : `启用 ${source.name}`}
          onChange={onToggleEnabled}
        />
      </div>

      <div className="source-metrics-strip">
        <div className="source-metric">
          <div className="label">活跃事件</div>
          <div className="value">{health?.event_count ?? 0}</div>
        </div>
        <div className="source-metric">
          <div className="label">24h 成功率</div>
          <div className="value">
            {health?.success_rate_24h === null || !health
              ? '—'
              : formatPercent(health.success_rate_24h, 0)}
          </div>
        </div>
        <div className="source-metric">
          <div className="label">最近同步</div>
          <div className="value text-val">
            {source.last_success_at ? relativeTime(source.last_success_at) : '等待运行'}
            {health?.median_latency_ms ? (
              <span className="mono" style={{ color: 'var(--ink-faint)', marginLeft: 5, fontWeight: 400 }}>
                {Math.round(health.median_latency_ms)}ms
              </span>
            ) : null}
          </div>
        </div>
      </div>

      {source.reviewer_notes && (
        <div className="inline-note" style={{ color: 'var(--ink-soft)' }}>
          {source.reviewer_notes}
        </div>
      )}

      {source.access_method === 'headless_browser' && targetUrl && (
        <div className="inline-note truncate" style={{ marginTop: 4 }}>
          <span className="mono">{targetUrl}</span>
        </div>
      )}

      {feeds.length > 0 && source.access_method === 'rss' && (
        <div className="inline-note truncate" style={{ marginTop: 4 }}>
          <span className="mono">{feeds[0]}</span>
        </div>
      )}

      {source.consecutive_failures >= 10 && (
        <div className="alert danger" style={{ marginTop: 10, marginBottom: 0 }}>
          <span>
            已连续失败 {source.consecutive_failures} 次并暂停自动调度；确认网络通畅后点击「立即采集」即可恢复。
          </span>
        </div>
      )}
      {source.last_error && (
        <div className="alert danger" style={{ marginTop: 10, marginBottom: 0 }}>
          <span>{source.last_error}</span>
        </div>
      )}

      <div className="source-footer">
        <div className="btn-row">
          {source.enabled && (
            <button className="btn small tinted" onClick={onTriggerNow} disabled={busy}>
              立即采集
            </button>
          )}
          <button className="btn small" onClick={handleOpenEdit} disabled={busy}>
            {editing ? '收起配置' : '配置时机'}
          </button>
          <button className="btn small ghost" onClick={onToggleRuns}>
            {expanded ? '收起记录' : '运行记录'}
          </button>
          {onDelete && (
            <button className="btn small danger" onClick={onDelete} disabled={busy}>
              删除
            </button>
          )}
        </div>
        <Link
          to={`/events?source=${encodeURIComponent(source.code)}&channel=latest`}
          className="btn small ghost"
          style={{ color: 'var(--brand-dark)' }}
        >
          查看事件{health?.event_count ? ` (${health.event_count})` : ''} <Icon name="arrow" size={12} />
        </Link>
      </div>

      {editing && (
        <div className="editor">
          <div className="channel-tabs" style={{ marginBottom: 12 }}>
            <button
              type="button"
              className={tab === 'schedule' ? 'active' : ''}
              onClick={() => setTab('schedule')}
            >
              定时采集时机
            </button>
            <button
              type="button"
              className={tab === 'collector' ? 'active' : ''}
              onClick={() => setTab('collector')}
            >
              采集方式与规则
            </button>
          </div>

          {tab === 'schedule' && (
            <div>
              <div className="pill-row" style={{ marginBottom: 10 }}>
                <button
                  type="button"
                  className="btn small"
                  onClick={() =>
                    setDraft({
                      ...draft,
                      scheduleType: 'interval',
                      scheduleSeconds: 900,
                      activeWindowStart: '',
                      activeWindowEnd: '',
                    })
                  }
                >
                  每 15 分钟
                </button>
                <button
                  type="button"
                  className="btn small"
                  onClick={() =>
                    setDraft({
                      ...draft,
                      scheduleType: 'interval',
                      scheduleSeconds: 1800,
                      activeWindowStart: '07:00',
                      activeWindowEnd: '23:30',
                    })
                  }
                >
                  每 30 分钟 (07:00-23:30)
                </button>
                <button
                  type="button"
                  className="btn small"
                  onClick={() =>
                    setDraft({
                      ...draft,
                      scheduleType: 'daily_times',
                      scheduleTimesText: '08:00, 12:30, 18:00, 22:00',
                      activeWindowStart: '',
                      activeWindowEnd: '',
                    })
                  }
                >
                  每日早中晚定点
                </button>
                <button
                  type="button"
                  className="btn small"
                  onClick={() =>
                    setDraft({
                      ...draft,
                      scheduleType: 'cron',
                      scheduleCron: '0 8-22/2 * * *',
                      activeWindowStart: '',
                      activeWindowEnd: '',
                    })
                  }
                >
                  每天 8-22 点每 2 小时
                </button>
              </div>

              <div className="editor-grid">
                <div className="field">
                  <label>调度模式</label>
                  <select
                    className="select"
                    value={draft.scheduleType}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        scheduleType: e.target.value as Draft['scheduleType'],
                      })
                    }
                  >
                    <option value="interval">固定间隔 (interval)</option>
                    <option value="daily_times">每日定点时间 (daily_times)</option>
                    <option value="cron">Cron 表达式 (cron)</option>
                  </select>
                </div>
                <div className="field">
                  <label>调度时区</label>
                  <select
                    className="select"
                    value={draft.scheduleTimezone}
                    onChange={(e) => setDraft({ ...draft, scheduleTimezone: e.target.value })}
                  >
                    {TIMEZONES.map((tz) => (
                      <option key={tz} value={tz}>
                        {tz}
                      </option>
                    ))}
                  </select>
                </div>
              </div>

              {draft.scheduleType === 'interval' && (
                <div className="field" style={{ marginTop: 10 }}>
                  <label>采集间隔（秒，最小 60，例如 1200 = 20 分钟）</label>
                  <input
                    className="input"
                    type="number"
                    min={60}
                    step={60}
                    value={draft.scheduleSeconds}
                    onChange={(e) => setDraft({ ...draft, scheduleSeconds: Number(e.target.value) })}
                  />
                </div>
              )}

              {draft.scheduleType === 'daily_times' && (
                <div className="field" style={{ marginTop: 10 }}>
                  <label>每日触发时刻（24小时制 HH:MM，逗号分隔）</label>
                  <input
                    className="input mono"
                    value={draft.scheduleTimesText}
                    onChange={(e) => setDraft({ ...draft, scheduleTimesText: e.target.value })}
                    placeholder="08:00, 12:30, 18:00, 22:00"
                  />
                </div>
              )}

              {draft.scheduleType === 'cron' && (
                <div className="field" style={{ marginTop: 10 }}>
                  <label>5 段 Cron 表达式（分 时 日 月 周）</label>
                  <input
                    className="input mono"
                    value={draft.scheduleCron}
                    onChange={(e) => setDraft({ ...draft, scheduleCron: e.target.value })}
                    placeholder="*/30 8-22 * * *"
                  />
                </div>
              )}

              <div className="editor-grid" style={{ marginTop: 10 }}>
                <div className="field">
                  <label>活跃时段开始（可选 HH:MM，留空全天）</label>
                  <input
                    className="input mono"
                    value={draft.activeWindowStart}
                    onChange={(e) => setDraft({ ...draft, activeWindowStart: e.target.value })}
                    placeholder="07:00"
                  />
                </div>
                <div className="field">
                  <label>活跃时段结束（可选 HH:MM）</label>
                  <input
                    className="input mono"
                    value={draft.activeWindowEnd}
                    onChange={(e) => setDraft({ ...draft, activeWindowEnd: e.target.value })}
                    placeholder="23:30"
                  />
                </div>
              </div>
            </div>
          )}

          {tab === 'collector' && (
            <div>
              <div className="editor-grid">
                <div className="field">
                  <label>采集方式</label>
                  <select
                    className="select"
                    value={draft.accessMethod}
                    onChange={(e) => setDraft({ ...draft, accessMethod: e.target.value })}
                  >
                    <option value="rss">RSS / Atom 订阅 (rss)</option>
                    <option value="headless_browser">无头浏览器渲染 (headless_browser)</option>
                    <option value="api">公开零认证接口 (api)</option>
                    <option value="public_web">公开网页接口 (public_web)</option>
                  </select>
                </div>
                {draft.accessMethod === 'headless_browser' && (
                  <div className="field">
                    <label>站点解析预设</label>
                    <select
                      className="select"
                      value={draft.preset}
                      onChange={(e) => {
                        const preset = e.target.value
                        const found = HEADLESS_PRESETS.find((p) => p.value === preset)
                        setDraft({
                          ...draft,
                          preset,
                          url: found && found.defaultUrl ? found.defaultUrl : draft.url,
                        })
                      }}
                    >
                      {HEADLESS_PRESETS.map((p) => (
                        <option key={p.value} value={p.value}>
                          {p.label}
                        </option>
                      ))}
                    </select>
                  </div>
                )}
              </div>

              {draft.accessMethod === 'rss' && (
                <div className="field" style={{ marginTop: 10 }}>
                  <label>RSS / Atom 订阅地址（每行一个）</label>
                  <textarea
                    className="textarea mono"
                    value={draft.feedsText}
                    onChange={(e) => setDraft({ ...draft, feedsText: e.target.value })}
                    placeholder="https://example.com/rss.xml"
                  />
                </div>
              )}

              {draft.accessMethod === 'headless_browser' && (
                <>
                  <div className="field" style={{ marginTop: 10 }}>
                    <label>目标网页 URL</label>
                    <input
                      className="input mono"
                      value={draft.url}
                      onChange={(e) => setDraft({ ...draft, url: e.target.value })}
                      placeholder="https://top.baidu.com/board?tab=realtime"
                    />
                  </div>
                  <div className="editor-grid" style={{ marginTop: 10 }}>
                    <div className="field">
                      <label>等待出现的选择器（可选 CSS）</label>
                      <input
                        className="input mono"
                        value={draft.waitSelector}
                        onChange={(e) => setDraft({ ...draft, waitSelector: e.target.value })}
                        placeholder="article, .news-item"
                      />
                    </div>
                    <div className="field">
                      <label>渲染后等待（毫秒，0-15000）</label>
                      <input
                        className="input"
                        type="number"
                        min={0}
                        max={15000}
                        step={500}
                        value={draft.waitMs}
                        onChange={(e) => setDraft({ ...draft, waitMs: Number(e.target.value) })}
                      />
                    </div>
                  </div>
                  <div className="editor-grid" style={{ marginTop: 10 }}>
                    <div className="field">
                      <label>滚动加载次数（0-5）</label>
                      <input
                        className="input"
                        type="number"
                        min={0}
                        max={5}
                        value={draft.scrollTimes}
                        onChange={(e) => setDraft({ ...draft, scrollTimes: Number(e.target.value) })}
                      />
                    </div>
                    <div className="field">
                      <label>单次最大条数（1-200）</label>
                      <input
                        className="input"
                        type="number"
                        min={1}
                        max={200}
                        value={draft.limit}
                        onChange={(e) => setDraft({ ...draft, limit: Number(e.target.value) })}
                      />
                    </div>
                  </div>
                  <div className="divider" />
                  <div className="inline-note" style={{ marginBottom: 8 }}>
                    <strong>自定义 CSS 提取规则</strong>（使用 <code>generic</code> 预设或覆盖内置规则时填写；留空使用内置预设）：
                  </div>
                  <div className="editor-grid">
                    <div className="field">
                      <label>列表项选择器 (item_selector)</label>
                      <input
                        className="input mono"
                        value={draft.itemSelector}
                        onChange={(e) => setDraft({ ...draft, itemSelector: e.target.value })}
                        placeholder="article, .news-item"
                      />
                    </div>
                    <div className="field">
                      <label>标题选择器 (title_selector)</label>
                      <input
                        className="input mono"
                        value={draft.titleSelector}
                        onChange={(e) => setDraft({ ...draft, titleSelector: e.target.value })}
                        placeholder="h2 a, .title"
                      />
                    </div>
                    <div className="field">
                      <label>链接选择器 (link_selector)</label>
                      <input
                        className="input mono"
                        value={draft.linkSelector}
                        onChange={(e) => setDraft({ ...draft, linkSelector: e.target.value })}
                        placeholder="a[href]"
                      />
                    </div>
                    <div className="field">
                      <label>摘要选择器 (summary_selector)</label>
                      <input
                        className="input mono"
                        value={draft.summarySelector}
                        onChange={(e) => setDraft({ ...draft, summarySelector: e.target.value })}
                        placeholder=".desc, p"
                      />
                    </div>
                    <div className="field">
                      <label>热度/分值选择器 (score_selector)</label>
                      <input
                        className="input mono"
                        value={draft.scoreSelector}
                        onChange={(e) => setDraft({ ...draft, scoreSelector: e.target.value })}
                        placeholder=".hot-num, .score"
                      />
                    </div>
                    <div className="field">
                      <label>默认语言</label>
                      <select
                        className="select"
                        value={draft.language}
                        onChange={(e) => setDraft({ ...draft, language: e.target.value })}
                      >
                        <option value="zh">中文 (zh)</option>
                        <option value="en">英文 (en)</option>
                        <option value="">自动识别</option>
                      </select>
                    </div>
                  </div>
                </>
              )}

              <div className="field" style={{ marginTop: 10 }}>
                <label>说明备注</label>
                <input
                  className="input"
                  value={draft.notes}
                  onChange={(e) => setDraft({ ...draft, notes: e.target.value })}
                  placeholder="记录该新闻源的定位或采集说明…"
                />
              </div>
            </div>
          )}

          <div className="btn-row" style={{ marginTop: 14 }}>
            <button className="btn small primary" onClick={() => onSave(draft)} disabled={busy}>
              保存配置并生效
            </button>
            <button className="btn small ghost" onClick={onCancel}>
              取消
            </button>
          </div>
        </div>
      )}

      {expanded && (
        <div className="runs-table">
          {!runs ? (
            <Loading label="读取运行记录…" />
          ) : runs.length === 0 ? (
            <EmptyState title="暂无运行记录" />
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>开始</th>
                    <th>状态</th>
                    <th>抓取</th>
                    <th>新增</th>
                    <th>更新</th>
                    <th>耗时</th>
                    <th>说明</th>
                  </tr>
                </thead>
                <tbody>
                  {runs.map((run) => (
                    <tr key={run.id}>
                      <td>{formatFullDate(run.started_at)}</td>
                      <td>
                        <Badge
                          tone={
                            run.status === 'success'
                              ? 'teal'
                              : run.status === 'failed'
                                ? 'red'
                                : 'amber'
                          }
                        >
                          {run.status}
                        </Badge>
                      </td>
                      <td className="num">{run.fetched_count}</td>
                      <td className="num">{run.inserted_count}</td>
                      <td className="num">{run.updated_count}</td>
                      <td className="num">{run.latency_ms ? `${run.latency_ms}ms` : '—'}</td>
                      <td style={{ maxWidth: 260, fontSize: 11.5, color: 'var(--ink-soft)' }}>
                        {run.error_message || '—'}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </article>
  )
}

export function SourcesPage() {
  const toast = useToast()
  const { data, error, loading, reload } = useApi((signal) => api.sources(signal))
  const { data: runtime, reload: reloadRuntime } = useApi((signal) => api.runtime(signal))

  const [filter, setFilter] = useState<'all' | 'cn_media' | 'hotlist' | 'global' | 'enabled'>('all')
  const [editing, setEditing] = useState('')
  const [expanded, setExpanded] = useState('')
  const [runs, setRuns] = useState<Record<string, SourceRun[]>>({})
  const [busy, setBusy] = useState(false)

  // Batch schedule panel state
  const [showBatch, setShowBatch] = useState(false)
  const [batchScope, setBatchScope] = useState<'headless' | 'enabled' | 'all'>('all')
  const [batchType, setBatchType] = useState<'interval' | 'daily_times' | 'cron'>('interval')
  const [batchSeconds, setBatchSeconds] = useState(1200)
  const [batchTimes, setBatchTimes] = useState('08:00, 12:30, 18:00, 22:00')
  const [batchCron, setBatchCron] = useState('0 8-22/2 * * *')
  const [batchTimezone, setBatchTimezone] = useState('Asia/Shanghai')
  const [batchWinStart, setBatchWinStart] = useState('')
  const [batchWinEnd, setBatchWinEnd] = useState('')

  // Create custom zero-auth source panel state
  const [showCreate, setShowCreate] = useState(false)
  const [newMethod, setNewMethod] = useState<'rss' | 'headless_browser'>('rss')
  const [newCode, setNewCode] = useState('')
  const [newName, setNewName] = useState('')
  const [newUrl, setNewUrl] = useState('')
  const [newItemSel, setNewItemSel] = useState('')
  const [newTitleSel, setNewTitleSel] = useState('')
  const [newLinkSel, setNewLinkSel] = useState('')
  const [newSummarySel, setNewSummarySel] = useState('')
  const [newSchedType, setNewSchedType] = useState<'interval' | 'daily_times' | 'cron'>('interval')
  const [newSchedSecs, setNewSchedSecs] = useState(1800)
  const [newSchedTimes, setNewSchedTimes] = useState('08:00, 12:30, 18:00, 22:00')
  const [newSchedCron, setNewSchedCron] = useState('0 */2 * * *')

  const healthByCode = new Map<string, SourceHealth>(
    (data?.health || []).map((item) => [item.code, item]),
  )

  const filteredSources = (data?.data || []).filter((src) => {
    const grp = sourceGroupOf(src)
    if (filter === 'cn_media') return grp === 'cn_news' || grp === 'cn_tech_finance'
    if (filter === 'hotlist') return grp === 'cn_hotlist' || src.access_method === 'headless_browser'
    if (filter === 'global') return grp === 'global_news'
    if (filter === 'enabled') return src.enabled
    return true
  })

  const refreshAll = () => {
    reload()
    reloadRuntime()
  }

  const patch = async (code: string, body: Record<string, unknown>, success: string) => {
    setBusy(true)
    try {
      await api.patchSource(code, body)
      toast.push(success, 'success')
      setEditing('')
      refreshAll()
    } catch (err) {
      toast.push((err as ApiError).message || '更新失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const saveDraft = (source: Source, draft: Draft) => {
    const mergedConfig: Record<string, unknown> = { ...(source.config || {}) }
    if (draft.accessMethod === 'rss') {
      mergedConfig.feeds = parseFeedsInput(draft.feedsText)
    } else if (draft.accessMethod === 'headless_browser') {
      mergedConfig.preset = draft.preset
      mergedConfig.url = draft.url.trim()
      mergedConfig.wait_selector = draft.waitSelector.trim()
      mergedConfig.wait_ms = draft.waitMs
      mergedConfig.scroll_times = draft.scrollTimes
      mergedConfig.limit = draft.limit
      mergedConfig.language = draft.language
      if (draft.itemSelector.trim()) mergedConfig.item_selector = draft.itemSelector.trim()
      else delete mergedConfig.item_selector
      if (draft.titleSelector.trim()) mergedConfig.title_selector = draft.titleSelector.trim()
      else delete mergedConfig.title_selector
      if (draft.linkSelector.trim()) mergedConfig.link_selector = draft.linkSelector.trim()
      else delete mergedConfig.link_selector
      if (draft.summarySelector.trim()) mergedConfig.summary_selector = draft.summarySelector.trim()
      else delete mergedConfig.summary_selector
      if (draft.scoreSelector.trim()) mergedConfig.score_selector = draft.scoreSelector.trim()
      else delete mergedConfig.score_selector
    }

    const payload: Record<string, unknown> = {
      access_method: draft.accessMethod,
      authorization_status: 'approved',
      enabled: draft.enabled,
      automated_access_allowed: true,
      storage_allowed: true,
      schedule_type: draft.scheduleType,
      schedule_seconds: draft.scheduleSeconds,
      schedule_cron: draft.scheduleType === 'cron' ? draft.scheduleCron.trim() : '',
      schedule_times: draft.scheduleType === 'daily_times' ? parseTimesInput(draft.scheduleTimesText) : [],
      schedule_timezone: draft.scheduleTimezone,
      active_window_start: draft.activeWindowStart.trim(),
      active_window_end: draft.activeWindowEnd.trim(),
      config: mergedConfig,
      reviewer_notes: draft.notes,
      reason: 'update source schedule & collector via web UI',
    }
    void patch(source.code, payload, '新闻源配置与采集时机已更新，立即生效')
  }

  const toggleEnabled = (source: Source) => {
    const nextEnabled = !source.enabled
    const payload: Record<string, unknown> = nextEnabled
      ? {
          enabled: true,
          authorization_status: 'approved',
          automated_access_allowed: true,
          storage_allowed: true,
          reason: 'enable source via web UI',
        }
      : {
          enabled: false,
          reason: 'disable source via web UI',
        }
    void patch(source.code, payload, nextEnabled ? '已启用采集' : '已停用采集')
  }

  const triggerNow = async (code: string) => {
    setBusy(true)
    try {
      const res = await api.triggerSourceRun(code)
      toast.push(
        res.created ? `已触发 ${code} 立即采集，Worker 正在执行` : `${code} 已有采集任务在队列中`,
        'success',
      )
      setExpanded(code)
      setTimeout(async () => {
        try {
          const runRes = await api.runs(code)
          setRuns((current) => ({ ...current, [code]: runRes.data }))
        } catch {
          // ignore transient refresh error
        }
      }, 1500)
    } catch (err) {
      toast.push((err as ApiError).message || '触发采集失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const removeSource = async (source: Source) => {
    if (!window.confirm(`确认删除自定义新闻源「${source.name} (${source.code})」及其采集记录？`)) {
      return
    }
    setBusy(true)
    try {
      await api.deleteSource(source.code)
      toast.push(`已删除数据源 ${source.code}`, 'success')
      refreshAll()
    } catch (err) {
      toast.push((err as ApiError).message || '删除失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const applyBatchSchedule = async () => {
    setBusy(true)
    try {
      const res = await api.batchScheduleSources({
        scope: batchScope,
        schedule_type: batchType,
        schedule_seconds: batchSeconds,
        schedule_times: batchType === 'daily_times' ? parseTimesInput(batchTimes) : [],
        schedule_cron: batchType === 'cron' ? batchCron.trim() : '',
        schedule_timezone: batchTimezone,
        active_window_start: batchWinStart.trim(),
        active_window_end: batchWinEnd.trim(),
        reason: 'batch schedule update via web UI',
      })
      toast.push(
        `已批量更新 ${res.updated} 个新闻源：${res.description}（下次 ${formatFullDate(res.next_run_at)}）`,
        'success',
      )
      setShowBatch(false)
      refreshAll()
    } catch (err) {
      toast.push((err as ApiError).message || '批量更新失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const createCustomSource = async () => {
    if (!newCode.trim() || !newName.trim() || !newUrl.trim()) {
      toast.push('请填写数据源标识、名称和目标地址', 'error')
      return
    }
    setBusy(true)
    try {
      const cfg: Record<string, unknown> =
        newMethod === 'rss'
          ? { feeds: parseFeedsInput(newUrl) }
          : {
              preset: 'generic',
              url: newUrl.trim(),
              wait_ms: 2500,
              scroll_times: 1,
              limit: 40,
              language: 'zh',
              ...(newItemSel.trim() ? { item_selector: newItemSel.trim() } : {}),
              ...(newTitleSel.trim() ? { title_selector: newTitleSel.trim() } : {}),
              ...(newLinkSel.trim() ? { link_selector: newLinkSel.trim() } : {}),
              ...(newSummarySel.trim() ? { summary_selector: newSummarySel.trim() } : {}),
            }

      await api.createSource({
        code: newCode.trim().toLowerCase(),
        name: newName.trim(),
        access_method: newMethod,
        enabled: true,
        authorization_status: 'approved',
        automated_access_allowed: true,
        storage_allowed: true,
        schedule_type: newSchedType,
        schedule_seconds: newSchedSecs,
        schedule_times: newSchedType === 'daily_times' ? parseTimesInput(newSchedTimes) : [],
        schedule_cron: newSchedType === 'cron' ? newSchedCron.trim() : '',
        schedule_timezone: 'Asia/Shanghai',
        config: cfg,
        reviewer_notes: '通过后台新增的免认证自定义新闻源',
        reason: 'create custom zero-auth source via web UI',
      })
      toast.push(`已新增新闻源「${newName.trim()}」并开始采集`, 'success')
      setShowCreate(false)
      setNewCode('')
      setNewName('')
      setNewUrl('')
      setNewItemSel('')
      setNewTitleSel('')
      setNewLinkSel('')
      setNewSummarySel('')
      refreshAll()
    } catch (err) {
      toast.push((err as ApiError).message || '新增数据源失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const toggleRuns = async (code: string) => {
    if (expanded === code) {
      setExpanded('')
      return
    }
    setExpanded(code)
    try {
      const response = await api.runs(code)
      setRuns((current) => ({ ...current, [code]: response.data }))
    } catch (err) {
      toast.push((err as ApiError).message || '读取运行记录失败', 'error')
    }
  }

  const allSources = data?.data || []
  const cnMediaTotal = allSources.filter((s) => {
    const g = sourceGroupOf(s)
    return g === 'cn_news' || g === 'cn_tech_finance'
  }).length
  const hotlistTotal = allSources.filter(
    (s) => sourceGroupOf(s) === 'cn_hotlist' || s.access_method === 'headless_browser',
  ).length
  const globalTotal = allSources.filter((s) => sourceGroupOf(s) === 'global_news').length

  return (
    <div className="page">
      <PageHeader
        eyebrow="Mainstream Sources"
        title="主流新闻源与定时调度"
        sub="仅保留免登录、免 API Key 的主流新闻与实时热榜（RSS + 无头浏览器），开箱即用、一键启停。"
        actions={
          <>
            <button className="btn" onClick={() => setShowBatch((v) => !v)}>
              批量设置采集时机
            </button>
            <button className="btn primary" onClick={() => setShowCreate((v) => !v)}>
              + 新增免认证新闻源
            </button>
            <button className="btn" onClick={refreshAll} disabled={loading}>
              <Icon name="refresh" size={14} /> 刷新
            </button>
          </>
        }
      />

      {runtime && (
        <div className={`alert ${runtime.browser.available ? 'info' : 'danger'}`}>
          <span className="icon">{runtime.browser.available ? '✓' : '!'}</span>
          <span>
            <strong>无头浏览器状态：</strong>
            {runtime.browser.message}
            {runtime.browser.target ? `（${runtime.browser.target}）` : ''} · 并发上限{' '}
            {runtime.browser.max_concurrency} · 当前已配置 {runtime.headless_sources} 个无头热榜源（
            {runtime.headless_enabled} 个运行中）。
          </span>
        </div>
      )}

      {showBatch && (
        <section className="card card-pad" style={{ marginBottom: 16 }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
            <h2 style={{ fontSize: 15 }}>批量设置定时获取时机</h2>
            <button className="btn small ghost" onClick={() => setShowBatch(false)}>
              关闭
            </button>
          </div>
          <div className="editor-grid">
            <div className="field">
              <label>生效范围</label>
              <select
                className="select"
                value={batchScope}
                onChange={(e) => setBatchScope(e.target.value as 'headless' | 'enabled' | 'all')}
              >
                <option value="all">全部新闻源（{allSources.length} 个）</option>
                <option value="headless">无头浏览器热榜源（{hotlistTotal} 个）</option>
                <option value="enabled">所有已启用的源</option>
              </select>
            </div>
            <div className="field">
              <label>调度模式</label>
              <select
                className="select"
                value={batchType}
                onChange={(e) => setBatchType(e.target.value as 'interval' | 'daily_times' | 'cron')}
              >
                <option value="interval">固定间隔 (interval)</option>
                <option value="daily_times">每日定点时间 (daily_times)</option>
                <option value="cron">Cron 表达式 (cron)</option>
              </select>
            </div>
          </div>

          <div className="editor-grid" style={{ marginTop: 10 }}>
            {batchType === 'interval' && (
              <div className="field">
                <label>采集间隔（秒，最小 60）</label>
                <input
                  className="input"
                  type="number"
                  min={60}
                  step={60}
                  value={batchSeconds}
                  onChange={(e) => setBatchSeconds(Number(e.target.value))}
                />
              </div>
            )}
            {batchType === 'daily_times' && (
              <div className="field">
                <label>每日定点时间（HH:MM，逗号分隔）</label>
                <input
                  className="input mono"
                  value={batchTimes}
                  onChange={(e) => setBatchTimes(e.target.value)}
                  placeholder="08:00, 12:30, 18:00, 22:00"
                />
              </div>
            )}
            {batchType === 'cron' && (
              <div className="field">
                <label>Cron 表达式（5 段：分 时 日 月 周）</label>
                <input
                  className="input mono"
                  value={batchCron}
                  onChange={(e) => setBatchCron(e.target.value)}
                  placeholder="0 8-22/2 * * *"
                />
              </div>
            )}
            <div className="field">
              <label>时区</label>
              <select
                className="select"
                value={batchTimezone}
                onChange={(e) => setBatchTimezone(e.target.value)}
              >
                {TIMEZONES.map((tz) => (
                  <option key={tz} value={tz}>
                    {tz}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="editor-grid" style={{ marginTop: 10 }}>
            <div className="field">
              <label>活跃时段开始（可选 HH:MM，例如 07:00）</label>
              <input
                className="input mono"
                value={batchWinStart}
                onChange={(e) => setBatchWinStart(e.target.value)}
                placeholder="留空不限时段"
              />
            </div>
            <div className="field">
              <label>活跃时段结束（可选 HH:MM，例如 23:30）</label>
              <input
                className="input mono"
                value={batchWinEnd}
                onChange={(e) => setBatchWinEnd(e.target.value)}
                placeholder="留空不限时段"
              />
            </div>
          </div>

          <div className="btn-row" style={{ marginTop: 14 }}>
            <button className="btn primary" onClick={() => void applyBatchSchedule()} disabled={busy}>
              立即应用到所选数据源
            </button>
          </div>
        </section>
      )}

      {showCreate && (
        <section className="card card-pad" style={{ marginBottom: 16 }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
            <h2 style={{ fontSize: 15 }}>新增免认证新闻源</h2>
            <button className="btn small ghost" onClick={() => setShowCreate(false)}>
              关闭
            </button>
          </div>
          <div className="editor-grid">
            <div className="field">
              <label>采集方式</label>
              <select
                className="select"
                value={newMethod}
                onChange={(e) => setNewMethod(e.target.value as 'rss' | 'headless_browser')}
              >
                <option value="rss">RSS / Atom 新闻源（推荐，轻量稳定）</option>
                <option value="headless_browser">无头浏览器网页抓取（适合动态页面）</option>
              </select>
            </div>
            <div className="field">
              <label>唯一标识 code（小写字母/数字/下划线）</label>
              <input
                className="input mono"
                value={newCode}
                onChange={(e) => setNewCode(e.target.value)}
                placeholder="例如：caixin_news"
              />
            </div>
          </div>
          <div className="editor-grid" style={{ marginTop: 10 }}>
            <div className="field">
              <label>展示名称</label>
              <input
                className="input"
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
                placeholder="例如：财新要闻"
              />
            </div>
            <div className="field">
              <label>{newMethod === 'rss' ? 'RSS / Atom 订阅 URL' : '目标网页 URL'}</label>
              <input
                className="input mono"
                value={newUrl}
                onChange={(e) => setNewUrl(e.target.value)}
                placeholder={newMethod === 'rss' ? 'https://example.com/rss.xml' : 'https://example.com/news'}
              />
            </div>
          </div>

          {newMethod === 'headless_browser' && (
            <div className="editor-grid" style={{ marginTop: 10 }}>
              <div className="field">
                <label>列表项 CSS 选择器（留空自动探测）</label>
                <input
                  className="input mono"
                  value={newItemSel}
                  onChange={(e) => setNewItemSel(e.target.value)}
                  placeholder="article, .article-item"
                />
              </div>
              <div className="field">
                <label>标题选择器（可选）</label>
                <input
                  className="input mono"
                  value={newTitleSel}
                  onChange={(e) => setNewTitleSel(e.target.value)}
                  placeholder="h2, .title"
                />
              </div>
              <div className="field">
                <label>链接选择器（可选）</label>
                <input
                  className="input mono"
                  value={newLinkSel}
                  onChange={(e) => setNewLinkSel(e.target.value)}
                  placeholder="a[href]"
                />
              </div>
              <div className="field">
                <label>摘要选择器（可选）</label>
                <input
                  className="input mono"
                  value={newSummarySel}
                  onChange={(e) => setNewSummarySel(e.target.value)}
                  placeholder=".summary, p"
                />
              </div>
            </div>
          )}

          <div className="editor-grid" style={{ marginTop: 10 }}>
            <div className="field">
              <label>定时模式</label>
              <select
                className="select"
                value={newSchedType}
                onChange={(e) =>
                  setNewSchedType(e.target.value as 'interval' | 'daily_times' | 'cron')
                }
              >
                <option value="interval">固定间隔</option>
                <option value="daily_times">每日定点</option>
                <option value="cron">Cron 表达式</option>
              </select>
            </div>
            {newSchedType === 'interval' && (
              <div className="field">
                <label>采集间隔（秒）</label>
                <input
                  className="input"
                  type="number"
                  min={60}
                  step={60}
                  value={newSchedSecs}
                  onChange={(e) => setNewSchedSecs(Number(e.target.value))}
                />
              </div>
            )}
            {newSchedType === 'daily_times' && (
              <div className="field">
                <label>每日触发时刻（HH:MM，逗号分隔）</label>
                <input
                  className="input mono"
                  value={newSchedTimes}
                  onChange={(e) => setNewSchedTimes(e.target.value)}
                />
              </div>
            )}
            {newSchedType === 'cron' && (
              <div className="field">
                <label>Cron 表达式</label>
                <input
                  className="input mono"
                  value={newSchedCron}
                  onChange={(e) => setNewSchedCron(e.target.value)}
                />
              </div>
            )}
          </div>

          <div className="btn-row" style={{ marginTop: 14 }}>
            <button className="btn primary" onClick={() => void createCustomSource()} disabled={busy}>
              创建并立即开始采集
            </button>
          </div>
        </section>
      )}

      <div className="channel-row">
        <div className="channel-tabs">
          <button className={filter === 'all' ? 'active' : ''} onClick={() => setFilter('all')}>
            全部 ({allSources.length})
          </button>
          <button
            className={filter === 'cn_media' ? 'active' : ''}
            onClick={() => setFilter('cn_media')}
          >
            国内新闻与财经 ({cnMediaTotal})
          </button>
          <button
            className={filter === 'hotlist' ? 'active' : ''}
            onClick={() => setFilter('hotlist')}
          >
            实时热榜 / 无头 ({hotlistTotal})
          </button>
          <button
            className={filter === 'global' ? 'active' : ''}
            onClick={() => setFilter('global')}
          >
            国际主流 ({globalTotal})
          </button>
          <button
            className={filter === 'enabled' ? 'active' : ''}
            onClick={() => setFilter('enabled')}
          >
            采集中 ({allSources.filter((s) => s.enabled).length})
          </button>
        </div>
      </div>

      {error && <ErrorState error={error} onRetry={refreshAll} />}
      {loading && !data && <Loading label="读取新闻源状态…" />}

      {data && (
        <div className="source-grid">
          {filteredSources.map((source) => (
            <SourceCard
              key={source.id}
              source={source}
              health={healthByCode.get(source.code)}
              runs={runs[source.code]}
              expanded={expanded === source.code}
              editing={editing === source.code}
              busy={busy}
              onToggleRuns={() => void toggleRuns(source.code)}
              onEdit={() => setEditing(editing === source.code ? '' : source.code)}
              onCancel={() => setEditing('')}
              onSave={(draft) => saveDraft(source, draft)}
              onToggleEnabled={() => toggleEnabled(source)}
              onTriggerNow={() => void triggerNow(source.code)}
              onDelete={BUILTIN_CODES.has(source.code) ? undefined : () => void removeSource(source)}
            />
          ))}
        </div>
      )}

      {data && filteredSources.length === 0 && (
        <div className="card">
          <EmptyState title="当前筛选下没有新闻源" desc="可切换分组筛选或点击右上角新增免认证新闻源。" />
        </div>
      )}
    </div>
  )
}
