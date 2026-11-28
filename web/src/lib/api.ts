import type {
  Config,
  Dashboard,
  EventDetail,
  EventsResponse,
  OpportunitiesResponse,
  Opportunity,
  Report,
  ReportsResponse,
  ReviewsResponse,
  Source,
  SourceRun,
  SourcesResponse,
  SystemRuntime,
  TimelineResponse,
} from './types'

const STORAGE = {
  apiBase: 'trendradar.apiBase',
  apiKey: 'trendradar.apiKey',
  adminKey: 'trendradar.adminKey',
}

export const CONFIG_CHANGED_EVENT = 'trendradar:config-changed'
export const UNAUTHORIZED_EVENT = 'trendradar:unauthorized'

export class ApiError extends Error {
  status: number
  code: string
  requestId?: string

  constructor(status: number, code: string, message: string, requestId?: string) {
    super(message)
    this.status = status
    this.code = code
    this.requestId = requestId
  }
}

export function getConfig(): Config {
  let rawBase = (localStorage.getItem(STORAGE.apiBase) || import.meta.env.VITE_API_BASE || '/api/v1').trim()
  if (rawBase === '/api' || rawBase === '/api/') {
    rawBase = '/api/v1'
  }
  return {
    apiBase: rawBase,
    apiKey: localStorage.getItem(STORAGE.apiKey) || '',
    adminKey: localStorage.getItem(STORAGE.adminKey) || '',
  }
}

export function saveConfig(config: Config): void {
  localStorage.setItem(STORAGE.apiBase, config.apiBase.trim() || '/api/v1')
  localStorage.setItem(STORAGE.apiKey, config.apiKey.trim())
  localStorage.setItem(STORAGE.adminKey, config.adminKey.trim())
  window.dispatchEvent(new CustomEvent(CONFIG_CHANGED_EVENT))
}

interface RequestOptions {
  admin?: boolean
  method?: string
  body?: unknown
  signal?: AbortSignal
}

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const config = getConfig()
  const base = config.apiBase.replace(/\/$/, '')
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (config.apiKey) headers['X-API-Key'] = config.apiKey
  if (options.admin && config.adminKey) {
    headers['X-Admin-Key'] = config.adminKey
    headers['X-Operator'] = 'web-ui'
  }
  if (options.body !== undefined) headers['Content-Type'] = 'application/json'
  let response: Response
  try {
    response = await fetch(base + path, {
      method: options.method || 'GET',
      headers,
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      signal: options.signal,
    })
  } catch (err) {
    if ((err as Error).name === 'AbortError') throw err
    throw new ApiError(0, 'network_error', '无法连接 API，请确认服务已启动。')
  }
  const text = await response.text()
  let payload: unknown = null
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch {
      payload = null
    }
  }
  if (!response.ok) {
    const data = (payload || {}) as { code?: string; message?: string; request_id?: string }
    const error = new ApiError(
      response.status,
      data.code || 'http_error',
      data.message || `请求失败（HTTP ${response.status}）`,
      data.request_id,
    )
    if (response.status === 401) {
      window.dispatchEvent(
        new CustomEvent(UNAUTHORIZED_EVENT, { detail: { admin: !!options.admin } }),
      )
    }
    throw error
  }
  return payload as T
}

function qs(params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams()
  Object.entries(params).forEach(([key, value]) => {
    if (value !== undefined && value !== '') search.set(key, String(value))
  })
  const result = search.toString()
  return result ? `?${result}` : ''
}

export interface EventQuery {
  channel?: string
  region?: string
  category?: string
  status?: string
  language?: string
  source?: string
  q?: string
  sort?: string
  since?: string
  min_sources?: number
  limit?: number
  cursor?: string
}

export const api = {
  dashboard: (signal?: AbortSignal) => request<Dashboard>('/dashboard', { signal }),

  events: (query: EventQuery = {}, signal?: AbortSignal) =>
    request<EventsResponse>(`/events${qs(query as Record<string, string | number | undefined>)}`, {
      signal,
    }),

  event: (id: string, signal?: AbortSignal) => request<EventDetail>(`/events/${id}`, { signal }),

  timeline: (id: string, signal?: AbortSignal) =>
    request<TimelineResponse>(`/events/${id}/timeline`, { signal }),

  reviews: (status = 'pending', signal?: AbortSignal) =>
    request<ReviewsResponse>(`/cluster-reviews?status=${encodeURIComponent(status)}`, {
      admin: true,
      signal,
    }),

  approveReview: (id: string, note: string) =>
    request<{ status: string }>(`/cluster-reviews/${id}/approve`, {
      admin: true,
      method: 'POST',
      body: { note },
    }),

  rejectReview: (id: string, note: string) =>
    request<{ status: string }>(`/cluster-reviews/${id}/reject`, {
      admin: true,
      method: 'POST',
      body: { note },
    }),

  mergeEvent: (id: string, target: string, reason: string) =>
    request<{ data: unknown }>(`/events/${id}/merge-review`, {
      admin: true,
      method: 'POST',
      body: { target_event_id: target, reason },
    }),

  splitEvent: (id: string, itemIds: string[], newTitle: string, reason: string) =>
    request<{ data: unknown }>(`/events/${id}/split-review`, {
      admin: true,
      method: 'POST',
      body: { item_ids: itemIds, new_title: newTitle, reason },
    }),

  archiveEvent: (id: string, reason: string) =>
    request<{ data: unknown }>(`/events/${id}/archive`, {
      admin: true,
      method: 'POST',
      body: { reason },
    }),

  opportunities: (minScore?: number, signal?: AbortSignal) =>
    request<OpportunitiesResponse>(`/opportunities${qs({ min_score: minScore, limit: 100 })}`, {
      signal,
    }),

  opportunity: (id: string, signal?: AbortSignal) =>
    request<Opportunity>(`/opportunities/${id}`, { signal }),

  reports: (signal?: AbortSignal) => request<ReportsResponse>('/reports?limit=50', { signal }),

  report: (id: string, signal?: AbortSignal) => request<Report>(`/reports/${id}`, { signal }),

  generateReport: (
    reportType: 'daily' | 'weekly' | 'industry' | 'opportunity',
    topic?: string,
    force = false,
  ) =>
    request<{ status: string }>('/reports/generate', {
      admin: true,
      method: 'POST',
      body: { report_type: reportType, topic: topic || '', force },
    }),

  sources: (signal?: AbortSignal) => request<SourcesResponse>('/sources', { signal }),

  runtime: (signal?: AbortSignal) => request<SystemRuntime>('/system/runtime', { signal }),

  runs: (code: string, signal?: AbortSignal) =>
    request<{ data: SourceRun[] }>(`/sources/${encodeURIComponent(code)}/runs`, { signal }),

  createSource: (payload: Record<string, unknown>) =>
    request<Source>('/sources', {
      admin: true,
      method: 'POST',
      body: payload,
    }),

  patchSource: (code: string, patch: Record<string, unknown>) =>
    request<Source>(`/sources/${encodeURIComponent(code)}`, {
      admin: true,
      method: 'PATCH',
      body: patch,
    }),

  deleteSource: (code: string) =>
    request<{ status: string; code: string }>(`/sources/${encodeURIComponent(code)}`, {
      admin: true,
      method: 'DELETE',
    }),

  triggerSourceRun: (code: string) =>
    request<{ status: string; created: boolean; code: string }>(
      `/sources/${encodeURIComponent(code)}/run`,
      {
        admin: true,
        method: 'POST',
      },
    ),

  batchScheduleSources: (payload: Record<string, unknown>) =>
    request<{ updated: number; scope: string; description: string; next_run_at: string }>(
      '/sources/schedule/batch',
      {
        admin: true,
        method: 'POST',
        body: payload,
      },
    ),

  adminCheck: () =>
    request<{ ok: boolean; actor: string }>('/admin/check', { admin: true }),
}
