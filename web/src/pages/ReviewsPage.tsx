import { useState } from 'react'
import { Link } from 'react-router-dom'
import { api, type ApiError } from '../lib/api'
import { useApi } from '../lib/useApi'
import { formatFullDate, formatScore } from '../lib/format'
import {
  Badge,
  EmptyState,
  ErrorState,
  Icon,
  Loading,
  PageHeader,
  useToast,
} from '../components/common'

export function ReviewsPage() {
  const toast = useToast()
  const { data, error, loading, reload } = useApi((signal) => api.reviews('pending', signal))
  const [busy, setBusy] = useState('')

  const resolve = async (id: string, approve: boolean) => {
    const note = window.prompt(
      approve
        ? '批准说明：将该条内容关联到候选事件，并合并保守创建的新事件。'
        : '拒绝说明：保留保守创建的新事件，不再提示。',
      approve ? '确认同一事件' : '保守新建正确',
    )
    if (note === null) return
    setBusy(id)
    try {
      if (approve) await api.approveReview(id, note)
      else await api.rejectReview(id, note)
      toast.push(approve ? '已批准并合并' : '已拒绝', 'success')
      reload()
    } catch (err) {
      toast.push((err as ApiError).message || '操作失败', 'error')
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="page">
      <PageHeader
        eyebrow="Review Queue"
        title="灰区聚类审核"
        sub="置信度处于灰区时，系统优先保守新建事件，不自动合并。人工批准会把新事件合并到候选事件，并写入审计日志。"
        actions={
          <button className="btn" onClick={reload} disabled={loading}>
            <Icon name="refresh" size={14} /> 刷新
          </button>
        }
      />

      <div className="alert info">
        <span className="icon">i</span>
        <span>
          灰区阈值：0.55 ≤ score &lt; 0.72；地点/动作冲突会强制按新事件处理。批准/拒绝需要管理员密钥。
          错误合并会污染趋势、情感和机会分析，因此低置信度时宁可不合并。
        </span>
      </div>

      {error && <ErrorState error={error} onRetry={reload} />}
      {loading && !data && <Loading label="读取待审核队列…" />}

      {data && data.data.length === 0 && (
        <div className="card">
          <EmptyState
            title="没有待审核的聚类"
            desc="仅在灰区匹配时生成审核条目。当前聚类均处于高置信自动关联或低置信新建状态。"
          />
        </div>
      )}

      {data && data.data.length > 0 && (
        <div className="stack">
          {data.data.map((review) => (
            <article className="card card-pad" key={review.id}>
              <div className="meta-row" style={{ marginBottom: 8 }}>
                <Badge tone="amber">灰区 {formatScore(review.score)}</Badge>
                <span>创建于 {formatFullDate(review.created_at)}</span>
                {review.candidate_event_id && (
                  <>
                    <span className="dot" />
                    <Link
                      to={`/events/${review.candidate_event_id}`}
                      style={{ color: 'var(--brand)' }}
                    >
                      候选事件 <Icon name="arrow" size={11} />
                    </Link>
                  </>
                )}
                {review.event_id && (
                  <>
                    <span className="dot" />
                    <Link to={`/events/${review.event_id}`} style={{ color: 'var(--brand)' }}>
                      保守新建事件 <Icon name="arrow" size={11} />
                    </Link>
                  </>
                )}
              </div>

              <div className="grid grid-2" style={{ gap: 16 }}>
                <div>
                  <div className="inline-note">新内容</div>
                  <div className="item-title" style={{ marginTop: 3 }}>
                    {review.item?.url ? (
                      <a href={review.item.url} target="_blank" rel="noreferrer">
                        {review.item.title} <Icon name="external" size={11} />
                      </a>
                    ) : (
                      review.item?.title || '—'
                    )}
                  </div>
                  <div className="meta-row" style={{ marginTop: 5 }}>
                    <span>{review.item?.source_name || review.item?.source_code}</span>
                    <span className="dot" />
                    <span>{review.item?.published_at ? formatFullDate(review.item.published_at) : '发布时间未知'}</span>
                  </div>
                </div>
                <div>
                  <div className="inline-note">候选事件</div>
                  <div className="item-title" style={{ marginTop: 3 }}>
                    {review.candidate_title || '—'}
                  </div>
                  <div className="inline-note" style={{ marginTop: 5 }}>
                    {review.reason}
                  </div>
                </div>
              </div>

              <div className="btn-row" style={{ marginTop: 14 }}>
                <button
                  className="btn small primary"
                  onClick={() => void resolve(review.id, true)}
                  disabled={busy === review.id}
                >
                  <Icon name="check" size={13} /> 批准合并
                </button>
                <button
                  className="btn small"
                  onClick={() => void resolve(review.id, false)}
                  disabled={busy === review.id}
                >
                  <Icon name="x" size={13} /> 保留独立事件
                </button>
              </div>
            </article>
          ))}
        </div>
      )}
    </div>
  )
}
