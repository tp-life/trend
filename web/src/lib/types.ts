export type EventStatus = 'discovered' | 'rising' | 'peak' | 'declining' | 'archived'

export interface EventSource {
  code: string
  name: string
  count: number
}

export interface RadarEvent {
  id: string
  title: string
  summary: string | null
  category: string | null
  language_group: string | null
  region: string | null
  keywords: string[]
  status: EventStatus | string
  confidence: number | null
  hot_score: number | null
  trend_score: number | null
  trend_label: string | null
  growth: number | null
  acceleration: number | null
  anomaly_score: number | null
  source_count: number
  item_count: number
  sources?: EventSource[]
  primary_url?: string | null
  first_seen_at: string
  last_seen_at: string
  current_version: number
  created_at: string
  updated_at: string
}

export interface SourceItem {
  id: string
  source_id: string
  source_code: string
  source_name: string
  external_id: string
  platform: string
  title: string
  url: string | null
  summary: string | null
  content_text?: string | null
  language: string | null
  published_at: string | null
  collected_at: string
  content_fingerprint: string
  license_profile: string
  metadata: Record<string, unknown>
  metrics?: Record<string, number>
}

export interface Evidence {
  id: string
  event_id: string
  source_item_id: string | null
  claim: string
  evidence_type: 'support' | 'contradict' | 'context' | 'unverified'
  source_independence_group: string | null
  confidence: number | null
  created_at: string
  item?: SourceItem
}

export interface Sentiment {
  id: string
  event_id: string
  source_item_id: string | null
  label: 'positive' | 'negative' | 'neutral' | 'mixed' | 'unknown'
  confidence: number | null
  aspects: string[]
  sample_count: number
  source_mix: Record<string, number>
  model_name: string | null
  model_version: string | null
  prompt_version: string | null
  analyzed_at: string
}

export interface Opportunity {
  id: string
  event_id: string | null
  title: string
  target_segment: string | null
  pain_point: string | null
  proposed_solution: string | null
  feasibility_score: number | null
  demand_score: number | null
  growth_score: number | null
  competition_score: number | null
  total_score: number | null
  confidence: number | null
  assumptions: string[]
  validation_plan: Array<Record<string, unknown>>
  facts: string[]
  inferences: string[]
  suggestions: string[]
  status: 'hypothesis' | 'validating' | 'validated' | 'rejected' | string
  evidence_count: number
  created_at: string
  updated_at: string
}

export interface Report {
  id: string
  report_type: string
  topic: string | null
  title: string
  period_start: string | null
  period_end: string | null
  content_markdown: string
  model_name: string | null
  model_version: string | null
  prompt_version: string | null
  coverage: Record<string, unknown>
  created_at: string
}

export interface Source {
  id: string
  code: string
  name: string
  access_method: string
  terms_url: string | null
  authorization_status: 'approved' | 'review_required' | 'restricted' | 'disabled' | string
  automated_access_allowed: boolean | null
  storage_allowed: boolean | null
  commercial_use_allowed: boolean | null
  redistribution_allowed: boolean | null
  attribution_required: boolean
  retention_days: number | null
  rate_limit_policy: string | null
  enabled: boolean
  schedule_seconds: number
  schedule_type: 'interval' | 'daily_times' | 'cron' | string
  schedule_cron: string | null
  schedule_times: string[]
  schedule_timezone: string
  active_window_start: string | null
  active_window_end: string | null
  config: Record<string, unknown>
  next_run_at: string | null
  last_attempt_at: string | null
  last_success_at: string | null
  consecutive_failures: number
  last_health_status: string
  last_error: string | null
  reviewed_at: string | null
  reviewer_notes: string | null
  created_at: string
  updated_at: string
}

export interface SourceHealth {
  source_id: string
  code: string
  name: string
  enabled: boolean
  authorization_status: string
  last_health_status: string
  last_success_at: string | null
  last_attempt_at: string | null
  consecutive_failures: number
  success_rate_24h: number | null
  runs_24h: number
  median_latency_ms: number | null
  items_per_run: number | null
  last_error: string | null
  schedule_seconds: number
  event_count?: number
  terms_url: string | null
  attribution_required: boolean
  redistribution_allowed: boolean | null
}

export interface Dashboard {
  generated_at: string
  source_count: number
  enabled_sources: number
  event_count_24h: number
  item_count_24h: number
  opportunity_count: number
  today: RadarEvent[]
  rising: RadarEvent[]
  cross_source: RadarEvent[]
  sources: SourceHealth[]
}

export interface Review {
  id: string
  source_item_id: string
  candidate_event_id: string | null
  event_id: string | null
  score: number
  components: Record<string, unknown>
  status: string
  reason: string | null
  created_at: string
  resolved_at: string | null
  resolved_by: string | null
  resolution_note: string | null
  item?: SourceItem
  candidate_title?: string | null
}

export interface SourceRun {
  id: string
  source_id: string
  status: string
  started_at: string
  finished_at: string | null
  fetched_count: number
  inserted_count: number
  updated_count: number
  error_count: number
  latency_ms: number | null
  error_code: string | null
  error_message: string | null
}

export interface EventsResponse {
  data: RadarEvent[]
  next_cursor?: string
  generated_at: string
  notes?: string
}

export interface EventDetail extends RadarEvent {
  items: SourceItem[]
  evidence: Evidence[]
  sentiment: Sentiment | null
  opportunities: Opportunity[]
  source_mix: Record<string, number>
  sources: Array<{ code: string; name: string; count: number; terms_url: string | null }>
}

export interface TimelinePoint {
  captured_at: string
  hot_score: number | null
  trend_score: number | null
  growth: number | null
  acceleration: number | null
  anomaly_score: number | null
  source_count: number
  item_count: number
  data_quality: string
  coverage: Record<string, unknown>
}

export interface TimelineResponse {
  event_id: string
  points: TimelinePoint[]
  data_quality: string
  insufficient_data: boolean
  missing_sources: string[]
  note: string
}

export interface SourcesResponse {
  data: Source[]
  health: SourceHealth[]
  note: string
}

export interface OpportunitiesResponse {
  data: Opportunity[]
  note: string
}

export interface ReviewsResponse {
  data: Review[]
  note: string
}

export interface ReportsResponse {
  data: Report[]
}

export interface Config {
  apiBase: string
  apiKey: string
  adminKey: string
}

export interface BrowserStatus {
  available: boolean
  mode: 'remote_cdp' | 'local_binary' | 'unavailable' | string
  target: string
  headless: boolean
  max_concurrency: number
  timeout_seconds: number
  message: string
}

export interface SystemRuntime {
  browser: BrowserStatus
  default_timezone: string
  worker_count: number
  presets: string[]
  headless_sources: number
  headless_enabled: number
  server_time_utc: string
}
