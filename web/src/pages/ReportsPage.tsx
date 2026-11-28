import { useEffect, useState } from 'react'
import { api, type ApiError } from '../lib/api'
import { useApi } from '../lib/useApi'
import { formatFullDate, renderMarkdown } from '../lib/format'
import {
  Badge,
  EmptyState,
  ErrorState,
  Icon,
  Loading,
  PageHeader,
  useToast,
} from '../components/common'

function reportLabel(type: string): string {
  if (type === 'weekly') return '周报'
  if (type === 'industry') return '专题'
  if (type === 'opportunity') return '机会简报'
  return '日报'
}

function reportTone(type: string): 'teal' | 'violet' | 'amber' | 'neutral' {
  if (type === 'weekly') return 'violet'
  if (type === 'industry') return 'amber'
  if (type === 'opportunity') return 'neutral'
  return 'teal'
}

export function ReportsPage() {
  const toast = useToast()
  const list = useApi((signal) => api.reports(signal))
  const [selectedId, setSelectedId] = useState('')
  const [generating, setGenerating] = useState(false)
  const [topic, setTopic] = useState('')

  useEffect(() => {
    if (!selectedId && list.data?.data.length) {
      setSelectedId(list.data.data[0].id)
    }
  }, [list.data, selectedId])

  const report = useApi(
    (signal) => (selectedId ? api.report(selectedId, signal) : Promise.resolve(null)),
    [selectedId],
  )

  const generate = async (
    type: 'daily' | 'weekly' | 'industry' | 'opportunity',
    reportTopic?: string,
    force = false,
  ) => {
    setGenerating(true)
    try {
      const result = await api.generateReport(type, reportTopic, force)
      if (result.status === 'exists') {
        if (window.confirm('该周期/主题的报告已存在，是否基于最新采集的数据强制重新生成？')) {
          await api.generateReport(type, reportTopic, true)
          toast.push('已强制加入重算队列，稍后自动刷新', 'success')
          window.setTimeout(() => {
            list.reload()
            report.reload()
          }, 3500)
        }
      } else {
        toast.push('报告已加入生成队列，稍后自动刷新', 'success')
        window.setTimeout(() => list.reload(), 3500)
      }
    } catch (err) {
      toast.push((err as ApiError).message || '生成失败', 'error')
    } finally {
      setGenerating(false)
    }
  }

  return (
    <div className="page">
      <PageHeader
        eyebrow="Reports"
        title="每日与每周报告"
        sub="报告中的事实陈述均绑定来源证据；事实、推断、建议分区展示，并注明数据覆盖与局限。"
        actions={
          <>
            <button className="btn" onClick={() => generate('daily')} disabled={generating}>
              <Icon name="report" size={14} /> 生成日报
            </button>
            <button className="btn" onClick={() => generate('weekly')} disabled={generating}>
              生成周报
            </button>
            <button className="btn" onClick={() => generate('opportunity')} disabled={generating}>
              机会简报
            </button>
            <input
              className="input"
              value={topic}
              onChange={(e) => setTopic(e.target.value)}
              placeholder="专题关键词"
              aria-label="行业专题关键词"
              style={{ maxWidth: 130 }}
            />
            <button
              className="btn"
              onClick={() => generate('industry', topic.trim())}
              disabled={generating || !topic.trim()}
            >
              生成专题
            </button>
            <button className="btn ghost" onClick={list.reload} disabled={list.loading}>
              <Icon name="refresh" size={14} />
            </button>
          </>
        }
      />

      {list.error && <ErrorState error={list.error} onRetry={list.reload} />}
      {list.loading && !list.data && <Loading label="读取报告…" />}

      {list.data && list.data.data.length === 0 && (
        <div className="card">
          <EmptyState
            title="还没有报告"
            desc="Worker 会在每日 08:00 UTC 生成前一日报告；也可以手动触发生成（需要管理员密钥和运行中的 Worker）。"
            action={
              <button className="btn small primary" onClick={() => generate('daily')}>
                生成昨日日报
              </button>
            }
          />
        </div>
      )}

      {list.data && list.data.data.length > 0 && (
        <div className="report-layout">
          <aside className="card report-list">
            {list.data.data.map((item) => (
              <button
                key={item.id}
                className={`report-item ${item.id === selectedId ? 'active' : ''}`}
                onClick={() => setSelectedId(item.id)}
              >
                <span className="meta-row" style={{ gap: 6 }}>
                  <Badge tone={reportTone(item.report_type)}>
                    {reportLabel(item.report_type)}
                  </Badge>
                  <span className="date">{formatFullDate(item.created_at)}</span>
                </span>
                <span className="title">{item.title}</span>
              </button>
            ))}
          </aside>

          <section className="card" style={{ minHeight: 460 }}>
            {report.loading && !report.data && <Loading label="读取报告内容…" />}
            {report.error && <ErrorState error={report.error} onRetry={report.reload} />}
            {report.data && (
              <>
                <div className="card-head">
                  <div>
                    <h2>{report.data.title}</h2>
                    <div className="hint">
                      数据范围 {formatFullDate(report.data.period_start)} —{' '}
                      {formatFullDate(report.data.period_end)}
                      {report.data.topic ? ` · 专题「${report.data.topic}」` : ''} · 模型{' '}
                      {report.data.model_name || '—'} {report.data.model_version || ''}
                    </div>
                  </div>
                  <Badge tone="neutral">事实 / 推断 / 建议分区</Badge>
                </div>
                <div
                  className="markdown"
                  dangerouslySetInnerHTML={{ __html: renderMarkdown(report.data.content_markdown) }}
                />
              </>
            )}
          </section>
        </div>
      )}
    </div>
  )
}
