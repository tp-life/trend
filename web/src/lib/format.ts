import DOMPurify from 'dompurify'
import { marked } from 'marked'

export function formatDate(value: string | null | undefined): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
}

export function formatFullDate(value: string | null | undefined): string {
  if (!value) return '—'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  })
}

export function relativeTime(value: string | null | undefined): string {
  if (!value) return '—'
  const date = new Date(value).getTime()
  if (Number.isNaN(date)) return '—'
  const diff = Date.now() - date
  const minutes = Math.floor(diff / 60000)
  if (minutes < 1) return '刚刚'
  if (minutes < 60) return `${minutes} 分钟前`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours} 小时前`
  const days = Math.floor(hours / 24)
  if (days < 30) return `${days} 天前`
  return formatDate(value)
}

export function formatScore(value: number | null | undefined, digits = 2): string {
  if (value === null || value === undefined || Number.isNaN(value)) return '—'
  return value.toFixed(digits)
}

export function formatPercent(value: number | null | undefined, digits = 1): string {
  if (value === null || value === undefined || Number.isNaN(value)) return '—'
  return `${(value * 100).toFixed(digits)}%`
}

export function statusLabel(status: string | null | undefined): string {
  switch (status) {
    case 'discovered':
      return '新发现'
    case 'rising':
      return '上升'
    case 'peak':
      return '峰值'
    case 'declining':
      return '下降'
    case 'archived':
      return '已归档'
    default:
      return status || '未知'
  }
}

export function trendLabel(label: string | null | undefined): string {
  switch (label) {
    case 'new':
      return '新事件'
    case 'rising':
      return '快速上升'
    case 'peak':
      return '高位'
    case 'declining':
      return '降温'
    case 'steady':
      return '平稳'
    case 'data_insufficient':
      return '数据不足'
    case 'insufficient_history':
      return '历史不足'
    default:
      return label || '数据不足'
  }
}

export function categoryLabel(category: string | null | undefined): string {
  switch (category) {
    case 'tech':
      return '科技'
    case 'finance':
      return '财经'
    case 'policy':
      return '政策'
    case 'society':
      return '社会'
    case 'world':
      return '国际'
    case 'health':
      return '健康'
    case 'sports':
      return '体育'
    case 'entertainment':
      return '娱乐'
    case 'gaming':
      return '游戏'
    case 'pets':
      return '宠物'
    case 'lifestyle':
      return '生活'
    case 'education':
      return '教育'
    case 'science':
      return '科学'
    case 'general':
      return '综合'
    default:
      return category || '综合'
  }
}

export function regionLabel(region: string | null | undefined): string {
  switch (region) {
    case 'CN':
      return '中国'
    case 'US':
      return '美国'
    case 'GB':
      return '英国'
    case 'JP':
      return '日本'
    case 'KR':
      return '韩国'
    case 'IN':
      return '印度'
    case 'DE':
      return '德国'
    case 'FR':
      return '法国'
    case 'RU':
      return '俄罗斯'
    case 'SG':
      return '新加坡'
    case 'HK':
      return '香港'
    case 'TW':
      return '台湾'
    case 'EU':
      return '欧洲'
    case 'global':
      return '全球'
    default:
      return region || '全球'
  }
}

export function sentimentLabel(label: string | null | undefined): string {
  switch (label) {
    case 'positive':
      return '正面'
    case 'negative':
      return '负面'
    case 'neutral':
      return '中性'
    case 'mixed':
      return '混合'
    default:
      return '未知'
  }
}

export function evidenceLabel(type: string): string {
  switch (type) {
    case 'support':
      return '支持'
    case 'contradict':
      return '反证'
    case 'context':
      return '背景'
    case 'unverified':
      return '未核实'
    default:
      return type
  }
}

export function sourceStatusLabel(status: string): string {
  switch (status) {
    case 'approved':
      return '已批准'
    case 'review_required':
      return '待审查'
    case 'restricted':
      return '受限'
    case 'disabled':
      return '已禁用'
    default:
      return status
  }
}

export function healthLabel(status: string): string {
  switch (status) {
    case 'healthy':
      return '健康'
    case 'delayed':
      return '延迟'
    case 'rate_limited':
      return '限流'
    case 'auth_required':
      return '需认证'
    case 'parser_error':
      return '解析错误'
    case 'disabled':
      return '已禁用'
    default:
      return '未知'
  }
}

export function intervalLabel(seconds: number): string {
  if (seconds < 3600) return `${Math.round(seconds / 60)} 分钟`
  if (seconds < 86400) return `${(seconds / 3600).toFixed(seconds % 3600 === 0 ? 0 : 1)} 小时`
  return `${(seconds / 86400).toFixed(0)} 天`
}

export function accessMethodLabel(method: string): string {
  switch (method) {
    case 'headless_browser':
      return '无头浏览器'
    case 'api':
      return '标准接口'
    case 'rss':
      return 'RSS 订阅'
    case 'public_web':
      return '公开网页'
    case 'dataset':
      return '开放数据集'
    default:
      return method || '未知'
  }
}

export function scheduleSummary(source: {
  schedule_type?: string
  schedule_seconds: number
  schedule_cron?: string | null
  schedule_times?: string[]
  schedule_timezone?: string
  active_window_start?: string | null
  active_window_end?: string | null
}): string {
  const tz = source.schedule_timezone || 'Asia/Shanghai'
  let base = `每 ${intervalLabel(source.schedule_seconds)}`
  if (source.schedule_type === 'daily_times' && source.schedule_times && source.schedule_times.length > 0) {
    base = `每日定点 ${source.schedule_times.join(', ')} (${tz})`
  } else if (source.schedule_type === 'cron' && source.schedule_cron) {
    base = `Cron ${source.schedule_cron} (${tz})`
  }
  if (source.active_window_start && source.active_window_end) {
    base += ` · 时段 ${source.active_window_start}-${source.active_window_end}`
  }
  return base
}

export function renderMarkdown(markdown: string): string {
  const html = marked.parse(markdown, { async: false }) as string
  return DOMPurify.sanitize(html, { USE_PROFILES: { html: true } })
}
