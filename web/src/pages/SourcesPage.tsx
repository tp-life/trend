import { useState } from 'react'
import { api, type ApiError } from '../lib/api'
import { useApi } from '../lib/useApi'
import type { Source, SourceHealth, SourceRun } from '../lib/types'
import {
  formatFullDate,
  formatPercent,
  healthLabel,
  intervalLabel,
  relativeTime,
  sourceStatusLabel,
} from '../lib/format'
import {
  Badge,
  EmptyState,
  ErrorState,
  Icon,
  Loading,
  PageHeader,
  useToast,
} from '../components/common'

interface Draft {
  status: string
  enabled: boolean
  automated: boolean
  storage: boolean
  schedule: number
  retention: number
  notes: string
  reason: string
}

function authTone(status: string): 'teal' | 'amber' | 'red' | 'neutral' {
  if (status === 'approved') return 'teal'
  if (status === 'review_required') return 'amber'
  if (status === 'restricted') return 'red'
  return 'neutral'
}

function healthTone(status: string): 'teal' | 'amber' | 'red' | 'neutral' {
  if (status === 'healthy') return 'teal'
  if (status === 'delayed' || status === 'rate_limited') return 'amber'
  if (status === 'auth_required' || status === 'parser_error') return 'red'
  return 'neutral'
}

function boolLabel(value: boolean | null, yes = '允许', no = '不允许'): string {
  if (value === null || value === undefined) return '未知'
  return value ? yes : no
}

function booleanTone(value: boolean | null, yes: 'teal' = 'teal'): 'teal' | 'red' | 'neutral' {
  if (value === null || value === undefined) return 'neutral'
  return value ? yes : 'red'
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
  onApprove,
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
  onApprove: () => void
}) {
  const [draft, setDraft] = useState<Draft>({
    status: source.authorization_status,
    enabled: source.enabled,
    automated: source.automated_access_allowed ?? false,
    storage: source.storage_allowed ?? false,
    schedule: source.schedule_seconds,
    retention: source.retention_days ?? 0,
    notes: source.reviewer_notes || '',
    reason: 'web authorization update',
  })

  const feeds: string[] = Array.isArray(source.config?.feeds)
    ? (source.config.feeds as string[])
    : []

  return (
    <article className="card source-card">
      <div className="source-head">
        <div>
          <div className="source-name">{source.name}</div>
          <div className="source-code">
            {source.code} · {source.access_method} · 每 {intervalLabel(source.schedule_seconds)}
          </div>
        </div>
        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', justifyContent: 'flex-end' }}>
          <Badge tone={authTone(source.authorization_status)}>
            {sourceStatusLabel(source.authorization_status)}
          </Badge>
          <Badge tone={source.enabled ? 'teal' : 'neutral'}>
            {source.enabled ? '采集中' : '未启用'}
          </Badge>
          {health && (
            <Badge tone={healthTone(health.last_health_status)}>
              {healthLabel(health.last_health_status)}
            </Badge>
          )}
        </div>
      </div>

      <div className="source-stats">
        <div className="source-stat">
          <div className="label">24h 成功率</div>
          <div className="value">
            {health?.success_rate_24h === null || !health
              ? '—'
              : formatPercent(health.success_rate_24h, 0)}
          </div>
        </div>
        <div className="source-stat">
          <div className="label">24h 运行</div>
          <div className="value">{health?.runs_24h ?? 0}</div>
        </div>
        <div className="source-stat">
          <div className="label">最近成功</div>
          <div className="value" style={{ fontSize: 11.5, fontFamily: 'inherit' }}>
            {source.last_success_at ? relativeTime(source.last_success_at) : '尚未成功'}
          </div>
        </div>
        <div className="source-stat">
          <div className="label">中位延迟</div>
          <div className="value">
            {health?.median_latency_ms ? `${Math.round(health.median_latency_ms)}ms` : '—'}
          </div>
        </div>
      </div>

      <div className="pill-row">
        <span className="tag">自动访问：{boolLabel(source.automated_access_allowed)}</span>
        <span className="tag">持久化：{boolLabel(source.storage_allowed)}</span>
        <span className="tag">商业使用：{boolLabel(source.commercial_use_allowed)}</span>
        <span className="tag">再分发：{boolLabel(source.redistribution_allowed)}</span>
        <Badge tone={booleanTone(source.storage_allowed)}>
          {source.attribution_required ? '要求署名' : '未登记署名要求'}
        </Badge>
      </div>

      {feeds.length > 0 && (
        <div className="pill-row" style={{ marginTop: 8 }}>
          {feeds.map((feed) => (
            <span key={feed} className="tag mono" style={{ maxWidth: '100%' }}>
              {feed}
            </span>
          ))}
        </div>
      )}
      {typeof source.config?.query === 'string' && (
        <div className="inline-note" style={{ marginTop: 8 }}>
          查询：<span className="mono">{String(source.config.query)}</span>
        </div>
      )}

      {source.reviewer_notes && (
        <div className="inline-note" style={{ marginTop: 8 }}>
          审查备注：{source.reviewer_notes}
        </div>
      )}
      {source.authorization_status === 'restricted' && (
        <div className="inline-note" style={{ marginTop: 8 }}>
          该来源需要官方 API 权限或授权数据服务；当前 Connector 不会抓取网页或绕过访问控制。
        </div>
      )}
      {source.last_error && (
        <div className="alert danger" style={{ marginTop: 10, marginBottom: 0 }}>
          <span>{source.last_error}</span>
        </div>
      )}
      <div className="inline-note" style={{ marginTop: 8 }}>
        最近尝试 {source.last_attempt_at ? formatFullDate(source.last_attempt_at) : '—'} ·
        连续失败 {source.consecutive_failures} 次 · 下次计划{' '}
        {source.next_run_at ? formatFullDate(source.next_run_at) : '尽快'}
        {source.terms_url && (
          <>
            {' · '}
            <a href={source.terms_url} target="_blank" rel="noreferrer" style={{ color: 'var(--brand)' }}>
              来源条款 <Icon name="external" size={10} />
            </a>
          </>
        )}
      </div>

      <div className="btn-row" style={{ marginTop: 12 }}>
        <button className="btn small" onClick={onToggleEnabled} disabled={busy}>
          {source.enabled ? '停用采集' : '启用采集'}
        </button>
        {source.authorization_status !== 'approved' && source.authorization_status !== 'restricted' && (
          <button className="btn small primary" onClick={onApprove} disabled={busy}>
            批准并启用
          </button>
        )}
        <button className="btn small" onClick={onEdit} disabled={busy}>
          {editing ? '收起编辑' : '编辑授权'}
        </button>
        <button className="btn small ghost" onClick={onToggleRuns}>
          {expanded ? '收起运行记录' : '运行记录'}
        </button>
      </div>

      {editing && (
        <div className="editor">
          <div className="editor-grid">
            <div className="field">
              <label>授权状态</label>
              <select
                className="select"
                value={draft.status}
                onChange={(e) => setDraft({ ...draft, status: e.target.value })}
              >
                <option value="approved">approved</option>
                <option value="review_required">review_required</option>
                <option value="restricted">restricted</option>
                <option value="disabled">disabled</option>
              </select>
            </div>
            <div className="field">
              <label>采集间隔（秒，最小 60）</label>
              <input
                className="input"
                type="number"
                min={60}
                value={draft.schedule}
                onChange={(e) => setDraft({ ...draft, schedule: Number(e.target.value) })}
              />
            </div>
          </div>
          <div className="pill-row" style={{ marginTop: 10 }}>
            <label className="checkbox">
              <input
                type="checkbox"
                checked={draft.enabled}
                onChange={(e) => setDraft({ ...draft, enabled: e.target.checked })}
              />
              启用采集
            </label>
            <label className="checkbox">
              <input
                type="checkbox"
                checked={draft.automated}
                onChange={(e) => setDraft({ ...draft, automated: e.target.checked })}
              />
              允许自动访问
            </label>
            <label className="checkbox">
              <input
                type="checkbox"
                checked={draft.storage}
                onChange={(e) => setDraft({ ...draft, storage: e.target.checked })}
              />
              允许持久化
            </label>
          </div>
          <div className="field" style={{ marginTop: 10 }}>
            <label>审查备注</label>
            <textarea
              className="textarea"
              value={draft.notes}
              onChange={(e) => setDraft({ ...draft, notes: e.target.value })}
              placeholder="记录条款核对结果、署名要求和保留期限…"
            />
          </div>
          <div className="field" style={{ marginTop: 10 }}>
            <label>变更原因（写入审计日志）</label>
            <input
              className="input"
              value={draft.reason}
              onChange={(e) => setDraft({ ...draft, reason: e.target.value })}
            />
          </div>
          <div className="alert" style={{ marginTop: 10, marginBottom: 0 }}>
            启用要求 authorization_status=approved，且 automated_access_allowed 与
            storage_allowed 均为 true。未知值不能默认为允许。
          </div>
          <div className="btn-row" style={{ marginTop: 10 }}>
            <button className="btn small primary" onClick={() => onSave(draft)} disabled={busy}>
              保存授权变更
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
                    <th>错误</th>
                    <th>耗时</th>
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
                      <td className="num">{run.error_count}</td>
                      <td className="num">{run.latency_ms ? `${run.latency_ms}ms` : '—'}</td>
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
  const [editing, setEditing] = useState('')
  const [expanded, setExpanded] = useState('')
  const [runs, setRuns] = useState<Record<string, SourceRun[]>>({})
  const [busy, setBusy] = useState(false)

  const healthByCode = new Map<string, SourceHealth>(
    (data?.health || []).map((item) => [item.code, item]),
  )

  const patch = async (code: string, body: Record<string, unknown>, success: string) => {
    setBusy(true)
    try {
      await api.patchSource(code, body)
      toast.push(success, 'success')
      setEditing('')
      reload()
    } catch (err) {
      toast.push((err as ApiError).message || '更新失败', 'error')
    } finally {
      setBusy(false)
    }
  }

  const saveDraft = (source: Source, draft: Draft) => {
    void patch(
      source.code,
      {
        authorization_status: draft.status,
        enabled: draft.enabled,
        automated_access_allowed: draft.automated,
        storage_allowed: draft.storage,
        schedule_seconds: draft.schedule,
        retention_days: draft.retention,
        reviewer_notes: draft.notes,
        reason: draft.reason,
      },
      '数据源授权已更新；采集队列会立即生效',
    )
  }

  const approve = (source: Source) => {
    void patch(
      source.code,
      {
        authorization_status: 'approved',
        enabled: true,
        automated_access_allowed: true,
        storage_allowed: true,
        reviewer_notes: `${source.reviewer_notes || ''} 通过 Web 管理界面完成来源审查并批准。`,
        reason: 'operator approval via web UI',
      },
      '来源已批准并启用',
    )
  }

  const toggleRuns = async (code: string) => {
    if (expanded === code) {
      setExpanded('')
      return
    }
    setExpanded(code)
    if (!runs[code]) {
      try {
        const response = await api.runs(code)
        setRuns((current) => ({ ...current, [code]: response.data }))
      } catch (err) {
        toast.push((err as ApiError).message || '读取运行记录失败', 'error')
      }
    }
  }

  return (
    <div className="page">
      <PageHeader
        eyebrow="Sources"
        title="数据源与授权"
        sub="每个来源独立启停、独立限流。授权未知值保持 null；未批准来源不会进入采集队列。"
        actions={
          <button className="btn" onClick={reload} disabled={loading}>
            <Icon name="refresh" size={14} /> 刷新
          </button>
        }
      />

      <div className="alert">
        <span className="icon">!</span>
        <span>
          “可公开访问”不等于允许自动采集、长期存储或再分发。RSS 源默认
          review_required，必须逐站核对条款后由操作者批准；商业用途与再分发字段未知时保持未知。
        </span>
      </div>

      {error && <ErrorState error={error} onRetry={reload} />}
      {loading && !data && <Loading label="读取数据源状态…" />}

      {data && (
        <div className="source-grid">
          {data.data.map((source) => (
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
              onToggleEnabled={() =>
                void patch(
                  source.code,
                  { enabled: !source.enabled, reason: 'toggle via web UI' },
                  source.enabled ? '已停用来源' : '已启用来源',
                )
              }
              onApprove={() => approve(source)}
            />
          ))}
        </div>
      )}

      {data && (
        <div className="card card-pad" style={{ marginTop: 16 }}>
          <div className="inline-note">
            {data.note} 健康指标：成功时间、连续失败、24h 成功率、中位延迟和每次条目数。单个来源故障不会阻塞其他来源；
            速率限制会触发退避并记录为 rate_limited。
          </div>
        </div>
      )}
      {data && data.data.length === 0 && (
        <div className="card">
          <EmptyState title="没有注册的数据源" desc="请先执行数据库迁移以写入 P0 来源。" />
        </div>
      )}
      {healthByCode.size > 0 && (
        <div className="inline-note" style={{ marginTop: 12 }}>
          最近一次采集时间：{' '}
          {Array.from(healthByCode.values())
            .map((h) => `${h.code} ${h.last_attempt_at ? relativeTime(h.last_attempt_at) : '—'}`)
            .join(' · ')}
        </div>
      )}
    </div>
  )
}
