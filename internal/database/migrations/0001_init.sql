-- TrendRadar initial schema (MVP).
-- Derived from docs/06-数据库设计.sql with implementation additions:
--   * source scheduling / health / cursor columns
--   * explicit job table for the collector scheduler
--   * clustering review queue, event versions, report idempotency
--   * fact / inference / suggestion separation for opportunities
-- Every timestamp is UTC (TIMESTAMPTZ). Authorization fields are nullable on
-- purpose: NULL means "unknown", never "allowed".

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

DO $$
BEGIN
  BEGIN
    CREATE EXTENSION IF NOT EXISTS vector;
  EXCEPTION WHEN OTHERS THEN
    RAISE NOTICE 'pgvector is unavailable (%); semantic embedding table will be skipped', SQLERRM;
  END;
END $$;

CREATE OR REPLACE FUNCTION set_updated_at() RETURNS trigger AS $$
BEGIN
  NEW.updated_at = now();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TABLE sources (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    access_method TEXT NOT NULL CHECK (access_method IN ('api','rss','dataset','public_web')),
    terms_url TEXT,
    authorization_status TEXT NOT NULL DEFAULT 'review_required'
      CHECK (authorization_status IN ('approved','review_required','restricted','disabled')),
    automated_access_allowed BOOLEAN,
    storage_allowed BOOLEAN,
    commercial_use_allowed BOOLEAN,
    redistribution_allowed BOOLEAN,
    attribution_required BOOLEAN NOT NULL DEFAULT FALSE,
    retention_days INTEGER,
    rate_limit_policy TEXT,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    schedule_seconds INTEGER NOT NULL DEFAULT 900 CHECK (schedule_seconds >= 60),
    config JSONB NOT NULL DEFAULT '{}'::jsonb,
    cursor JSONB NOT NULL DEFAULT '{}'::jsonb,
    next_run_at TIMESTAMPTZ,
    last_attempt_at TIMESTAMPTZ,
    last_success_at TIMESTAMPTZ,
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    last_health_status TEXT NOT NULL DEFAULT 'unknown'
      CHECK (last_health_status IN ('healthy','delayed','rate_limited','auth_required','parser_error','disabled','unknown')),
    last_error TEXT,
    reviewed_at TIMESTAMPTZ,
    reviewer_notes TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_sources_due ON sources(next_run_at) WHERE enabled;
CREATE TRIGGER trg_sources_updated BEFORE UPDATE ON sources
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE source_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_id UUID NOT NULL REFERENCES sources(id),
    status TEXT NOT NULL CHECK (status IN ('running','success','partial','failed')),
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at TIMESTAMPTZ,
    fetched_count INTEGER NOT NULL DEFAULT 0,
    inserted_count INTEGER NOT NULL DEFAULT 0,
    updated_count INTEGER NOT NULL DEFAULT 0,
    error_count INTEGER NOT NULL DEFAULT 0,
    latency_ms BIGINT,
    error_code TEXT,
    error_message TEXT,
    cursor_before JSONB,
    cursor_after JSONB
);
CREATE INDEX idx_source_runs_source_started ON source_runs(source_id, started_at DESC);

CREATE TABLE source_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_id UUID NOT NULL REFERENCES sources(id),
    external_id TEXT NOT NULL,
    platform TEXT NOT NULL,
    title TEXT NOT NULL,
    url TEXT,
    canonical_url_hash TEXT,
    summary TEXT,
    content_text TEXT,
    language TEXT,
    published_at TIMESTAMPTZ,
    collected_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    content_fingerprint TEXT NOT NULL,
    license_profile TEXT NOT NULL DEFAULT 'metadata_only',
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_id, external_id)
);
CREATE INDEX idx_source_items_published ON source_items(published_at DESC);
CREATE INDEX idx_source_items_fingerprint ON source_items(source_id, content_fingerprint);
CREATE INDEX idx_source_items_url_hash ON source_items(canonical_url_hash);
CREATE INDEX idx_source_items_collected ON source_items(collected_at DESC);
CREATE TRIGGER trg_source_items_updated BEFORE UPDATE ON source_items
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE item_metrics (
    id BIGSERIAL PRIMARY KEY,
    source_item_id UUID NOT NULL REFERENCES source_items(id) ON DELETE CASCADE,
    captured_at TIMESTAMPTZ NOT NULL,
    metrics JSONB NOT NULL DEFAULT '{}'::jsonb,
    normalized_score DOUBLE PRECISION,
    UNIQUE (source_item_id, captured_at)
);
CREATE INDEX idx_item_metrics_item_time ON item_metrics(source_item_id, captured_at DESC);

CREATE TABLE events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title TEXT NOT NULL,
    summary TEXT,
    category TEXT,
    language_group TEXT,
    region TEXT,
    keywords JSONB NOT NULL DEFAULT '[]'::jsonb,
    status TEXT NOT NULL DEFAULT 'discovered'
      CHECK (status IN ('discovered','rising','peak','declining','archived')),
    confidence DOUBLE PRECISION,
    hot_score DOUBLE PRECISION,
    trend_score DOUBLE PRECISION,
    trend_label TEXT,
    growth DOUBLE PRECISION,
    acceleration DOUBLE PRECISION,
    anomaly_score DOUBLE PRECISION,
    source_count INTEGER NOT NULL DEFAULT 0,
    item_count INTEGER NOT NULL DEFAULT 0,
    sentiment_updated_at TIMESTAMPTZ,
    opportunity_updated_at TIMESTAMPTZ,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    current_version INTEGER NOT NULL DEFAULT 1,
    archived_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_events_last_seen ON events(last_seen_at DESC);
CREATE INDEX idx_events_hot_score ON events(hot_score DESC NULLS LAST);
CREATE INDEX idx_events_status ON events(status);
CREATE INDEX idx_events_title_trgm ON events USING gin (title gin_trgm_ops);
CREATE INDEX idx_events_keywords ON events USING gin (keywords);
CREATE TRIGGER trg_events_updated BEFORE UPDATE ON events
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE event_items (
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    source_item_id UUID NOT NULL REFERENCES source_items(id) ON DELETE CASCADE,
    cluster_confidence DOUBLE PRECISION,
    algorithm_version TEXT NOT NULL,
    relation_type TEXT NOT NULL DEFAULT 'related',
    assigned_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, source_item_id)
);
CREATE INDEX idx_event_items_source_item ON event_items(source_item_id);

CREATE TABLE event_snapshots (
    id BIGSERIAL PRIMARY KEY,
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    captured_at TIMESTAMPTZ NOT NULL,
    hot_score DOUBLE PRECISION,
    trend_score DOUBLE PRECISION,
    growth DOUBLE PRECISION,
    acceleration DOUBLE PRECISION,
    anomaly_score DOUBLE PRECISION,
    source_count INTEGER NOT NULL DEFAULT 0,
    item_count INTEGER NOT NULL DEFAULT 0,
    window_seconds INTEGER,
    coverage JSONB NOT NULL DEFAULT '{}'::jsonb,
    data_quality TEXT NOT NULL DEFAULT 'complete'
      CHECK (data_quality IN ('complete','partial','insufficient_data')),
    UNIQUE (event_id, captured_at)
);
CREATE INDEX idx_event_snapshots_event_time ON event_snapshots(event_id, captured_at DESC);

CREATE TABLE event_entities (
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    entity_type TEXT NOT NULL,
    canonical_name TEXT NOT NULL,
    confidence DOUBLE PRECISION,
    PRIMARY KEY (event_id, entity_type, canonical_name)
);
CREATE INDEX idx_event_entities_name ON event_entities(canonical_name);

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
    EXECUTE 'CREATE TABLE event_embeddings (
      event_id UUID PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
      model_name TEXT NOT NULL,
      model_version TEXT NOT NULL,
      embedding vector(1024),
      updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
    )';
    BEGIN
      EXECUTE 'CREATE INDEX idx_event_embeddings_hnsw ON event_embeddings USING hnsw (embedding vector_cosine_ops)';
    EXCEPTION WHEN OTHERS THEN
      RAISE NOTICE 'HNSW index skipped: %', SQLERRM;
    END;
  END IF;
END $$;

CREATE TABLE event_versions (
    id BIGSERIAL PRIMARY KEY,
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    title TEXT NOT NULL,
    summary TEXT,
    status TEXT,
    change_type TEXT NOT NULL,
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (event_id, version)
);

CREATE TABLE cluster_reviews (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_item_id UUID NOT NULL REFERENCES source_items(id) ON DELETE CASCADE,
    candidate_event_id UUID REFERENCES events(id) ON DELETE SET NULL,
    event_id UUID REFERENCES events(id) ON DELETE SET NULL,
    score DOUBLE PRECISION NOT NULL,
    components JSONB NOT NULL DEFAULT '{}'::jsonb,
    status TEXT NOT NULL DEFAULT 'pending'
      CHECK (status IN ('pending','approved','rejected','auto_new')),
    reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at TIMESTAMPTZ,
    resolved_by TEXT,
    resolution_note TEXT
);
CREATE INDEX idx_cluster_reviews_status ON cluster_reviews(status, created_at DESC);

CREATE TABLE event_evidence (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    source_item_id UUID REFERENCES source_items(id) ON DELETE SET NULL,
    claim TEXT NOT NULL,
    evidence_type TEXT NOT NULL CHECK (evidence_type IN ('support','contradict','context','unverified')),
    source_independence_group TEXT,
    confidence DOUBLE PRECISION,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_event_evidence_event ON event_evidence(event_id);

CREATE TABLE sentiment_results (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    source_item_id UUID REFERENCES source_items(id) ON DELETE CASCADE,
    label TEXT NOT NULL CHECK (label IN ('positive','negative','neutral','mixed','unknown')),
    confidence DOUBLE PRECISION,
    aspects JSONB NOT NULL DEFAULT '[]'::jsonb,
    sample_count INTEGER NOT NULL DEFAULT 1,
    source_mix JSONB NOT NULL DEFAULT '{}'::jsonb,
    model_name TEXT,
    model_version TEXT,
    prompt_version TEXT,
    analyzed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_sentiment_event_time ON sentiment_results(event_id, analyzed_at DESC);

CREATE TABLE opportunities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id UUID REFERENCES events(id) ON DELETE SET NULL,
    title TEXT NOT NULL,
    target_segment TEXT,
    pain_point TEXT,
    proposed_solution TEXT,
    feasibility_score DOUBLE PRECISION,
    demand_score DOUBLE PRECISION,
    growth_score DOUBLE PRECISION,
    competition_score DOUBLE PRECISION,
    total_score DOUBLE PRECISION,
    confidence DOUBLE PRECISION,
    assumptions JSONB NOT NULL DEFAULT '[]'::jsonb,
    validation_plan JSONB NOT NULL DEFAULT '[]'::jsonb,
    facts JSONB NOT NULL DEFAULT '[]'::jsonb,
    inferences JSONB NOT NULL DEFAULT '[]'::jsonb,
    suggestions JSONB NOT NULL DEFAULT '[]'::jsonb,
    status TEXT NOT NULL DEFAULT 'hypothesis'
      CHECK (status IN ('hypothesis','validating','validated','rejected')),
    evidence_count INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_opportunities_score ON opportunities(total_score DESC NULLS LAST);
CREATE TRIGGER trg_opportunities_updated BEFORE UPDATE ON opportunities
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE opportunity_evidence (
    opportunity_id UUID NOT NULL REFERENCES opportunities(id) ON DELETE CASCADE,
    evidence_id UUID NOT NULL REFERENCES event_evidence(id) ON DELETE CASCADE,
    PRIMARY KEY (opportunity_id, evidence_id)
);

CREATE TABLE reports (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    report_type TEXT NOT NULL,
    title TEXT NOT NULL,
    period_start TIMESTAMPTZ,
    period_end TIMESTAMPTZ,
    content_markdown TEXT NOT NULL,
    model_name TEXT,
    model_version TEXT,
    prompt_version TEXT,
    coverage JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX idx_reports_unique_period ON reports(report_type, period_start)
  WHERE period_start IS NOT NULL;

CREATE TABLE audit_logs (
    id BIGSERIAL PRIMARY KEY,
    actor TEXT NOT NULL DEFAULT 'system',
    action TEXT NOT NULL,
    target_type TEXT NOT NULL,
    target_id TEXT NOT NULL,
    reason TEXT,
    details JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_audit_logs_target ON audit_logs(target_type, target_id, created_at DESC);

CREATE TABLE jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    kind TEXT NOT NULL,
    source_id UUID REFERENCES sources(id) ON DELETE CASCADE,
    event_id UUID REFERENCES events(id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'pending'
      CHECK (status IN ('pending','running','success','failed')),
    run_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    attempts INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 3,
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    last_error TEXT,
    locked_at TIMESTAMPTZ,
    finished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_jobs_due ON jobs(status, run_at);
CREATE UNIQUE INDEX idx_jobs_single_active_source ON jobs(kind, source_id)
  WHERE source_id IS NOT NULL AND status IN ('pending','running');
CREATE UNIQUE INDEX idx_jobs_single_active_event ON jobs(kind, event_id)
  WHERE event_id IS NOT NULL AND status IN ('pending','running');
CREATE UNIQUE INDEX idx_jobs_single_active_daily ON jobs(kind)
  WHERE kind IN ('snapshot_trends') AND status IN ('pending','running');
CREATE TRIGGER trg_jobs_updated BEFORE UPDATE ON jobs
  FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Seed the four P0 sources. Authorization decisions are explicit and
-- conservative. RSS feeds are operator-configured and start in review_required
-- until the operator records a per-feed review (TRENDRADAR_RSS_AUTO_APPROVE).
INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, commercial_use_allowed,
   redistribution_allowed, attribution_required, rate_limit_policy,
   enabled, schedule_seconds, config, reviewer_notes, reviewed_at)
VALUES
  ('hackernews', 'Hacker News', 'api', 'https://github.com/HackerNews/API',
   'approved', true, true, NULL, false, true,
   'Firebase API; poll no more frequently than every 5 minutes.',
   true, 600, '{"lists":["topstories","newstories"],"limit":30}'::jsonb,
   'Official Firebase API. Metadata, title and canonical link only; no full-text re-hosting.', now()),
  ('github', 'GitHub', 'api', 'https://docs.github.com/en/rest',
   'approved', true, true, NULL, false, true,
   'Authenticated 5000 req/h, anonymous 60 req/h; search API 10 req/min anonymous.',
   true, 3600, '{"query":"stars:>50 pushed:>2026-01-01","per_page":20}'::jsonb,
   'Official REST API. Repository metadata only; attribution to GitHub and repository owner.', now()),
  ('gdelt', 'GDELT Project', 'dataset', 'https://www.gdeltproject.org/about.html',
   'approved', true, true, NULL, false, true,
   'Use the GDELT 2.0 Doc API responsibly; incremental queries every 15-30 minutes.',
   true, 1200, '{"timespan":"1h","maxrecords":50}'::jsonb,
   'Official public API. Attribution required. Headline, URL, language and timestamp only.', now()),
  ('rss', 'RSS / Atom feeds', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Per-feed review required. Respect publisher rate limits and robots policy.',
   false, 1800, '{"feeds":[]}'::jsonb,
   'Operator must review each feed''s terms and record the decision before enabling.', NULL)
ON CONFLICT (code) DO NOTHING;

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES ('system', 'source.seed', 'source', 'hackernews', 'initial authorization record', '{}'),
       ('system', 'source.seed', 'source', 'github', 'initial authorization record', '{}'),
       ('system', 'source.seed', 'source', 'gdelt', 'initial authorization record', '{}'),
       ('system', 'source.seed', 'source', 'rss', 'awaiting operator review', '{}')
ON CONFLICT DO NOTHING;
