import { Link } from 'react-router-dom'
import { EmptyState, PageHeader } from '../components/common'

export function NotFoundPage() {
  return (
    <div className="page">
      <PageHeader eyebrow="404" title="页面不存在" sub="链接可能已失效，或事件已被合并/拆分。" />
      <div className="card">
        <EmptyState
          title="没有找到这个页面"
          desc="可以返回总览，或到热点雷达重新查找事件。"
          action={
            <Link to="/" className="btn primary">
              返回总览
            </Link>
          }
        />
      </div>
    </div>
  )
}
