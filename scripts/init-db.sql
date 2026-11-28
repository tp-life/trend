-- ============================================================================
-- TrendRadar 新数据库完整初始化脚本 (PostgreSQL 16+)
--
-- 使用方式 A（推荐，无需安装 psql，自动建库 + 建表 + 写入初始数据源）：
--   make init-db
--   或 ./scripts/init-db.sh
--
-- 使用方式 B（在 Navicat / DBeaver / DataGrip / pgAdmin 中手动执行）：
--   第 1 步：先在默认 postgres 库执行下面这句创建数据库（若已创建可跳过）：
--     CREATE DATABASE trendradar WITH ENCODING 'UTF8';
--   第 2 步：连接到新建的 trendradar 数据库，全选并执行本脚本全部内容。
--
-- 使用方式 C（命令行 psql）：
--   psql -U postgres -c "CREATE DATABASE trendradar WITH ENCODING 'UTF8';"
--   psql -U postgres -d trendradar -v ON_ERROR_STOP=1 -f scripts/init-db.sql
-- ============================================================================

BEGIN;

CREATE TABLE IF NOT EXISTS schema_migrations (
    version TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ----------------------------------------------------------------------------
-- Migration: 0001_init.sql
-- ----------------------------------------------------------------------------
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

INSERT INTO schema_migrations(version) VALUES ('0001_init.sql') ON CONFLICT (version) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Migration: 0002_single_event_per_item.sql
-- ----------------------------------------------------------------------------
-- A source item must belong to exactly one event. This prevents duplicate
-- links when an item is reprocessed and lands in a gray zone, and keeps merge/
-- split corrections deterministic.
--
-- Clean up pre-existing duplicate links conservatively: keep the earliest
-- assignment, then remove events that no longer have any items.
DELETE FROM event_items a
USING event_items b
WHERE a.source_item_id = b.source_item_id
  AND a.event_id <> b.event_id
  AND (a.assigned_at, a.event_id::text) > (b.assigned_at, b.event_id::text);

CREATE UNIQUE INDEX IF NOT EXISTS idx_event_items_one_event
  ON event_items(source_item_id);

DELETE FROM events e
WHERE NOT EXISTS (SELECT 1 FROM event_items ei WHERE ei.event_id = e.id);

INSERT INTO schema_migrations(version) VALUES ('0002_single_event_per_item.sql') ON CONFLICT (version) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Migration: 0003_p1_sources_and_reports.sql
-- ----------------------------------------------------------------------------
-- P1 data sources and report scopes.
--
-- Sources:
--   * Wikipedia Pageviews (official Wikimedia API; approved, CC0 aggregate)
--   * YouTube Data API (official API; requires an operator API key and terms review)
--   * Mastodon (public instance API; per-instance terms review required)
--   * Domestic publisher RSS/Atom feeds, one source row per publisher so that
--     authorization, schedule and health remain independently auditable.
--
-- Reports:
--   * industry topic reports and opportunity briefs can repeat in a period,
--     so the uniqueness key includes a nullable topic.

ALTER TABLE reports ADD COLUMN IF NOT EXISTS topic TEXT;

DROP INDEX IF EXISTS idx_reports_unique_period;

CREATE UNIQUE INDEX IF NOT EXISTS idx_reports_unique_period_std
  ON reports(report_type, period_start)
  WHERE period_start IS NOT NULL AND topic IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_reports_unique_period_topic
  ON reports(report_type, period_start, topic)
  WHERE period_start IS NOT NULL AND topic IS NOT NULL;

INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, commercial_use_allowed,
   redistribution_allowed, attribution_required, rate_limit_policy,
   enabled, schedule_seconds, config, reviewer_notes, reviewed_at)
VALUES
  ('wikipedia', 'Wikipedia Pageviews', 'api', 'https://wikimedia.org/api/rest_v1/',
   'approved', true, true, NULL, false, true,
   'Wikimedia REST API; descriptive User-Agent required; one daily aggregate request per run.',
   true, 21600,
   '{"project":"zh.wikipedia","access":"all-access","limit":50}'::jsonb,
   'Official Wikimedia Pageviews API. Aggregate pageview data is CC0; article titles and URLs remain attributed to Wikipedia. Only page titles, links and view counts are stored.', now()),

  ('youtube', 'YouTube Data API', 'api', 'https://developers.google.com/youtube/terms/api-services-terms-of-service',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Google API quota; videos.list costs 1 unit; requires TRENRADAR_YOUTUBE_API_KEY.',
   false, 3600,
   '{"region":"HK","maxresults":25}'::jsonb,
   'Requires a Google Cloud project, an API key and review of the YouTube API Services Terms. Region HK is the default for Chinese-language popular videos; change to TW/US/CN after reviewing availability. Descriptions are truncated; no media is downloaded.', NULL),

  ('mastodon', 'Mastodon (m.cmx.im)', 'api', 'https://m.cmx.im/about',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Instance-specific public API; trends endpoint; respect instance rules and rate limits.',
   false, 1800,
   '{"instance":"https://m.cmx.im","timeline":"trends","limit":20}'::jsonb,
   'Chinese-language Mastodon instance. Review instance rules, privacy expectations and content policy before enabling. Sensitive posts are skipped; only public metadata and a short excerpt are stored.', NULL),

  ('36kr', '36氪', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30-60 minutes; conditional GET; do not bypass bot protection.',
   false, 3600,
   '{"feeds":["https://36kr.com/feed"]}'::jsonb,
   'Public RSS feed; the endpoint intermittently returns a bot challenge. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('ifanr', '爱范儿', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.ifanr.com/feed"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('ithome', 'IT之家', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.ithome.com/rss/"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('sspai', '少数派', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://sspai.com/feed"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('solidot', 'Solidot', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.solidot.org/index.rss"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('infoq_cn', 'InfoQ 中文', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.infoq.cn/feed"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('oschina', '开源中国', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.oschina.net/news/rss"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('tmtpost', '钛媒体', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.tmtpost.com/rss"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('geekpark', '极客公园', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.geekpark.net/rss"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('leiphone', '雷锋网', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.leiphone.com/feed"]}'::jsonb,
   'Public RSS feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('people_cn', '人民网·时政', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.people.com.cn/rss/politics.xml"]}'::jsonb,
   'Official People''s Daily politics feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('xinhua', '新华网·时政', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.xinhuanet.com/politics/news_politics.xml"]}'::jsonb,
   'Official Xinhua politics feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL),

  ('chinanews', '中国新闻网', 'rss', NULL,
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official publisher RSS; poll every 30 minutes; conditional GET.',
   false, 1800,
   '{"feeds":["https://www.chinanews.com.cn/rss/scroll-news.xml"]}'::jsonb,
   'Official China News Service rolling-news feed. Review publisher terms, copyright, attribution and rate limits before enabling. Only title, summary and link are stored.', NULL)
ON CONFLICT (code) DO NOTHING;

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'source.seed', 'source', 'wikipedia', 'P1 official Wikimedia Pageviews API', '{}'),
  ('system', 'source.seed', 'source', 'youtube', 'P1 source awaiting operator API key and terms review', '{}'),
  ('system', 'source.seed', 'source', 'mastodon', 'P1 source awaiting per-instance review', '{}'),
  ('system', 'source.seed', 'source', '36kr', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'ifanr', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'ithome', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'sspai', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'solidot', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'infoq_cn', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'oschina', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'tmtpost', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'geekpark', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'leiphone', 'domestic RSS feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'people_cn', 'domestic official news feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'xinhua', 'domestic official news feed awaiting publisher review', '{}'),
  ('system', 'source.seed', 'source', 'chinanews', 'domestic official news feed awaiting publisher review', '{}');

INSERT INTO schema_migrations(version) VALUES ('0003_p1_sources_and_reports.sql') ON CONFLICT (version) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Migration: 0004_social_hotlist_sources.sql
-- ----------------------------------------------------------------------------
-- Social hot-list sources (P2).
--
-- Official APIs:
--   * Weibo commercial hot-word API (C/2/search/hot_word/biz), OAuth token and
--     commercial permission required.
--   * Zhihu Data Open Platform /api/v1/content/hot_list, access secret plus
--     X-Request-Timestamp required.
--
-- Restricted:
--   * Douyin: official hot-list permission requires an approved app; no
--     verified endpoint/credentials are configured.
--   * Xiaohongshu: no official public hot-list API; licensed provider only.
--   * Baidu: top.baidu.com has no public official hot-search API; Baidu AI_REC
--     is a separate licensed recommendation product.
--
-- The restricted connector refuses to collect. No browser scraping, signature
-- bypass, cookie replay or anti-bot evasion is implemented.

INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, commercial_use_allowed,
   redistribution_allowed, attribution_required, rate_limit_policy,
   enabled, schedule_seconds, config, reviewer_notes, reviewed_at)
VALUES
  ('weibo', '微博热搜', 'api', 'https://open.weibo.com/wiki/C/2/search/hot_word/biz',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official commercial hot-word API; OAuth access token and hot-word permission required; observe platform quota.',
   false, 1800,
   '{"endpoint":"https://api.weibo.com/2/search/hot_word/biz.json","count":50}'::jsonb,
   'Official Weibo commercial hot-word API. Requires an access token with hot-word permission. The undocumented weibo.com AJAX endpoint and browser scraping are not used. Only hot words, rank, heat and links are stored.', NULL),

  ('zhihu', '知乎热榜', 'api', 'https://developer.zhihu.com/docs',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Official Zhihu Data Open Platform; free quota is limited (about 2 hot-list calls/day before real-name verification).',
   false, 43200,
   '{"endpoint":"https://developer.zhihu.com/api/v1/content/hot_list","limit":30}'::jsonb,
   'Official Zhihu Data Open Platform hot-list API. Requires TRENRADAR_ZHIHU_ACCESS_SECRET and the X-Request-Timestamp header. Free quota is small; increase the schedule only after checking the current plan. Only titles, links and summaries are stored.', NULL),

  ('douyin', '抖音热榜', 'api', 'https://open.douyin.com/platform/resource/docs/ability/open-data/tops-data-solution/',
   'restricted', NULL, NULL, NULL, NULL, true,
   'Official hot-list access requires an approved Douyin Open Platform app and data permission.',
   false, 7200,
   '{"mode":"official_api","endpoint":"","required_permission":"hot list data"}'::jsonb,
   'Restricted. Douyin states that hot-list access is opened only to reviewed apps; no verified endpoint or credentials are configured. The connector refuses to collect; no msToken/device-signature bypass or browser scraping is used.', NULL),

  ('xiaohongshu', '小红书热榜', 'api', 'https://open.xiaohongshu.com/',
   'restricted', NULL, NULL, NULL, NULL, true,
   'No official public hot-list API. Only licensed data providers with explicit permission may be used.',
   false, 3600,
   '{"mode":"licensed_provider","endpoint":""}'::jsonb,
   'Restricted. Xiaohongshu Open Platform exposes login/authorization capabilities, not a public hot-list API. The connector refuses to collect; do not use X-Sign/X-Tt-Token bypasses or undocumented endpoints.', NULL),

  ('baidu_hot', '百度热搜', 'api', 'https://cloud.baidu.com/doc/AI_REC/s/Klsw34e0j',
   'restricted', NULL, NULL, NULL, NULL, true,
   'No public official API for top.baidu.com. Baidu AI_REC hot search is a separate licensed product.',
   false, 3600,
   '{"mode":"official_api","endpoint":"","product":"AI_REC hot search"}'::jsonb,
   'Restricted. top.baidu.com publishes a hot-search page but no public official API. Baidu AI_REC provides a licensed recommendation hot-search interface with different semantics and credentials. The connector refuses to collect; no page-interface scraping is used.', NULL)
ON CONFLICT (code) DO NOTHING;

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'source.seed', 'source', 'weibo', 'P2 official commercial hot-word API; awaiting token/permission review', '{}'),
  ('system', 'source.seed', 'source', 'zhihu', 'P2 official Data Open Platform hot list; awaiting access secret', '{}'),
  ('system', 'source.seed', 'source', 'douyin', 'P2 restricted: official permission/credentials required', '{}'),
  ('system', 'source.seed', 'source', 'xiaohongshu', 'P2 restricted: no official public hot-list API', '{}'),
  ('system', 'source.seed', 'source', 'baidu_hot', 'P2 restricted: no public official hot-search API', '{}');

INSERT INTO schema_migrations(version) VALUES ('0004_social_hotlist_sources.sql') ON CONFLICT (version) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Migration: 0005_baidu_public_board.sql
-- ----------------------------------------------------------------------------
-- Baidu hot search is available through its public board endpoint without a
-- login, cookie, signature or API key. It is not a documented official API, so
-- it is registered as a public_web source and remains review_required until an
-- operator confirms the terms and enables it. The connector does not bypass
-- anti-bot protection.

UPDATE sources
SET access_method = 'public_web',
    terms_url = 'https://top.baidu.com/board?tab=realtime',
    authorization_status = 'review_required',
    automated_access_allowed = NULL,
    storage_allowed = NULL,
    enabled = false,
    schedule_seconds = 1800,
    config = '{"endpoint":"https://top.baidu.com/api/board","platform":"wise","tab":"realtime","limit":50}'::jsonb,
    reviewer_notes = 'Public Baidu hot-search board endpoint (no login/signature/API key). Baidu publishes no formal API for this board; operator must review Baidu terms and confirm permission before enabling. The connector does not bypass anti-bot protections.',
    updated_at = now()
WHERE code = 'baidu_hot';

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES ('system', 'source.authorization.update', 'source', 'baidu_hot',
        'public board connector added; awaiting operator terms review',
        '{"access_method":"public_web","requires_api_key":false}'::jsonb);

INSERT INTO schema_migrations(version) VALUES ('0005_baidu_public_board.sql') ON CONFLICT (version) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Migration: 0006_socialtoai_sources.sql
-- ----------------------------------------------------------------------------
-- Paid third-party trending-data provider alternative. SocialToAI exposes a
-- documented unified trending API for Weibo, Zhihu, Douyin and Xiaohongshu.
-- These sources are not official platform APIs; the operator must confirm that
-- the provider is authorized to redistribute the underlying platform data.
-- The connector never scrapes the platforms directly.

INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, commercial_use_allowed,
   redistribution_allowed, attribution_required, rate_limit_policy,
   enabled, schedule_seconds, config, reviewer_notes, reviewed_at)
VALUES
  ('weibo_socialtoai', '微博热搜（SocialToAI）', 'api', 'https://socialtoai.com/docs/api/trending/',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Third-party pay-per-call; Weibo trending page costs about 2 credits per call; verify provider authorization.',
   false, 3600,
   '{"platform":"weibo","limit":50,"max_cost_credits":2}'::jsonb,
   'Third-party provider, not an official Weibo API. Requires TRENDRADAR_SOCIALTOAI_API_KEY. Confirm that SocialToAI is authorized to provide/redistribute the data and that platform terms permit this use. Only titles, links, ranks and heat are stored.', NULL),

  ('zhihu_socialtoai', '知乎热榜（SocialToAI）', 'api', 'https://socialtoai.com/docs/api/trending/',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Third-party pay-per-call; Zhihu trending page costs about 2 credits per call.',
   false, 3600,
   '{"platform":"zhihu","limit":50,"max_cost_credits":2}'::jsonb,
   'Third-party provider, not the official Zhihu Data Open Platform. Requires TRENDRADAR_SOCIALTOAI_API_KEY. Verify provider authorization and platform terms before enabling. Only titles, links, ranks and heat are stored.', NULL),

  ('douyin_socialtoai', '抖音热榜（SocialToAI）', 'api', 'https://socialtoai.com/docs/api/trending/',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Third-party pay-per-call; Douyin trending page costs about 2 credits per call.',
   false, 3600,
   '{"platform":"douyin","limit":50,"max_cost_credits":2}'::jsonb,
   'Third-party provider, not an official Douyin Open Platform API. Requires TRENDRADAR_SOCIALTOAI_API_KEY. Verify provider authorization and platform terms before enabling. Only titles, links, ranks and heat are stored.', NULL),

  ('xiaohongshu_socialtoai', '小红书热榜（SocialToAI）', 'api', 'https://socialtoai.com/docs/api/trending/',
   'review_required', NULL, NULL, NULL, NULL, true,
   'Third-party pay-per-call; Xiaohongshu trending page costs about 12 credits per call and returns up to 20 items.',
   false, 7200,
   '{"platform":"xiaohongshu","limit":20,"max_cost_credits":12}'::jsonb,
   'Third-party provider, not an official Xiaohongshu API. Requires TRENDRADAR_SOCIALTOAI_API_KEY. Verify provider authorization and platform terms before enabling. URLs may be unavailable; a platform search URL is used as a fallback.', NULL)
ON CONFLICT (code) DO NOTHING;

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'source.seed', 'source', 'weibo_socialtoai', 'third-party provider alternative; awaiting key and authorization review', '{}'),
  ('system', 'source.seed', 'source', 'zhihu_socialtoai', 'third-party provider alternative; awaiting key and authorization review', '{}'),
  ('system', 'source.seed', 'source', 'douyin_socialtoai', 'third-party provider alternative; awaiting key and authorization review', '{}'),
  ('system', 'source.seed', 'source', 'xiaohongshu_socialtoai', 'third-party provider alternative; awaiting key and authorization review', '{}');

INSERT INTO schema_migrations(version) VALUES ('0006_socialtoai_sources.sql') ON CONFLICT (version) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Migration: 0007_headless_browser_and_schedule.sql
-- ----------------------------------------------------------------------------
-- Headless browser collection mode & flexible per-source scheduling.
--
-- 1. Extend sources.access_method to support 'headless_browser'.
-- 2. Add schedule_type ('interval' | 'cron' | 'daily_times'), schedule_cron,
--    schedule_times (JSON array of "HH:MM"), schedule_timezone, and optional
--    active_window_start / active_window_end ("HH:MM") so each source can be
--    scheduled flexibly from the backend UI.
-- 3. Configure incomplete/restricted domestic hot-list platforms (weibo, zhihu,
--    baidu_hot, douyin, xiaohongshu) and 36kr with headless_browser presets so
--    personal users can render full web pages via Chrome/Chromium CDP while
--    keeping stable API/RSS sources untouched and allowing per-source mode
--    switching in the UI.

DO $$
DECLARE
  cname TEXT;
BEGIN
  FOR cname IN
    SELECT con.conname
    FROM pg_constraint con
    JOIN pg_class rel ON rel.oid = con.conrelid
    WHERE rel.relname = 'sources'
      AND con.contype = 'c'
      AND pg_get_constraintdef(con.oid) LIKE '%access_method%'
  LOOP
    EXECUTE format('ALTER TABLE sources DROP CONSTRAINT %I', cname);
  END LOOP;
END $$;

ALTER TABLE sources
  ADD CONSTRAINT sources_access_method_check
  CHECK (access_method IN ('api','rss','dataset','public_web','headless_browser'));

ALTER TABLE sources
  ADD COLUMN IF NOT EXISTS schedule_type TEXT NOT NULL DEFAULT 'interval',
  ADD COLUMN IF NOT EXISTS schedule_cron TEXT,
  ADD COLUMN IF NOT EXISTS schedule_times JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS schedule_timezone TEXT NOT NULL DEFAULT 'Asia/Shanghai',
  ADD COLUMN IF NOT EXISTS active_window_start TEXT,
  ADD COLUMN IF NOT EXISTS active_window_end TEXT;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conname = 'sources_schedule_type_check'
  ) THEN
    ALTER TABLE sources
      ADD CONSTRAINT sources_schedule_type_check
      CHECK (schedule_type IN ('interval','cron','daily_times'));
  END IF;
END $$;

-- Switch incomplete/restricted social hot-list sources to headless_browser by
-- default with built-in site presets. Existing approved/enabled flags are
-- preserved; restricted sources become review_required so the operator can
-- approve and enable them in the web UI.
UPDATE sources
SET access_method = 'headless_browser',
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'weibo',
      'url', 'https://s.weibo.com/top/summary',
      'wait_selector', '#pl_top_realtimehot table tbody tr',
      'wait_ms', 2500,
      'limit', 50
    ),
    reviewer_notes = '支持无头浏览器渲染微博热搜榜页面（s.weibo.com/top/summary），也可在后台切回官方 API 模式。个人使用如需完整登录态可在后台配置 Cookie 或本机 Chrome Profile。',
    updated_at = now()
WHERE code = 'weibo';

UPDATE sources
SET access_method = 'headless_browser',
    schedule_seconds = 1800,
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'zhihu',
      'url', 'https://www.zhihu.com/billboard',
      'wait_selector', 'a.HotList-item, .HotItem, #js-initialData',
      'wait_ms', 2500,
      'limit', 50
    ),
    reviewer_notes = '支持无头浏览器渲染知乎热榜公开页（www.zhihu.com/billboard），也可在后台配置个人 Cookie/Profile 采集 www.zhihu.com/hot 或切回官方 API。',
    updated_at = now()
WHERE code = 'zhihu';

UPDATE sources
SET access_method = 'headless_browser',
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'baidu_hot',
      'url', 'https://top.baidu.com/board?tab=realtime',
      'wait_selector', '[class*="category-wrap"]',
      'wait_ms', 2000,
      'limit', 50
    ),
    reviewer_notes = '支持无头浏览器渲染百度热搜实时榜完整页面（含摘要与热度指数），也可在后台切回 public_web JSON 面板模式。',
    updated_at = now()
WHERE code = 'baidu_hot';

UPDATE sources
SET access_method = 'headless_browser',
    authorization_status = CASE WHEN authorization_status = 'restricted' THEN 'review_required' ELSE authorization_status END,
    schedule_seconds = 3600,
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'douyin',
      'url', 'https://www.douyin.com/hot',
      'wait_ms', 3500,
      'scroll_times', 1,
      'limit', 50
    ),
    reviewer_notes = '支持无头浏览器渲染抖音热榜公开页（www.douyin.com/hot）。如页面触发登录墙或人机验证，会明确记录 auth_required 并提示配置个人 Cookie/Profile，不做任何验证绕过。',
    updated_at = now()
WHERE code = 'douyin';

UPDATE sources
SET access_method = 'headless_browser',
    authorization_status = CASE WHEN authorization_status = 'restricted' THEN 'review_required' ELSE authorization_status END,
    schedule_seconds = 3600,
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', 'xiaohongshu',
      'url', 'https://www.xiaohongshu.com/explore',
      'wait_ms', 3500,
      'scroll_times', 1,
      'limit', 30
    ),
    reviewer_notes = '支持无头浏览器渲染小红书发现页（www.xiaohongshu.com/explore）。如页面要求登录，请在后台配置个人本机 Chrome Profile 或 Cookie，不做任何验证绕过。',
    updated_at = now()
WHERE code = 'xiaohongshu';

UPDATE sources
SET access_method = 'headless_browser',
    config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'preset', '36kr',
      'url', 'https://36kr.com/newsflashes',
      'wait_selector', '.newsflash-item, .kr-shadow-content',
      'wait_ms', 2500,
      'scroll_times', 1,
      'limit', 40
    ),
    reviewer_notes = '默认切换为无头浏览器渲染 36氪快讯页以获取完整标题与摘要，也可在后台切回 RSS 模式。',
    updated_at = now()
WHERE code = '36kr';

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'migration.apply', 'system', '0007_headless_browser_and_schedule',
   'added headless_browser access method and flexible scheduling columns',
   '{"headless_defaults":["weibo","zhihu","baidu_hot","douyin","xiaohongshu","36kr"]}'::jsonb);

INSERT INTO schema_migrations(version) VALUES ('0007_headless_browser_and_schedule.sql') ON CONFLICT (version) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Migration: 0008_hotspot_quality_and_sources.sql
-- ----------------------------------------------------------------------------
-- Improve hotspot accuracy and headless browser presets.
--
-- 1. Disable Wikipedia Pageviews by default: daily top pageviews are dominated
--    by static encyclopedia person/country/concept entries rather than real-time
--    news hotspots. Operators can still re-enable it manually at any time.
-- 2. Archive existing standalone Wikipedia-only events (preserving raw
--    source_items) so encyclopedia person entries are removed from active
--    hotspots and dashboards.
-- 3. Update Baidu Hot Search headless wait_selector to match the current
--    CSS-module layout as well as legacy cards, and clarify which built-in
--    headless sources work without login vs require personal Cookie/Profile.
-- 4. Clear the legacy GitHub static query ("stars:>50 pushed:>2026-01-01") so
--    GitHub defaults to a rolling 30-day trending repository query.

UPDATE sources
SET enabled = false,
    reviewer_notes = 'Wikimedia 每日词条浏览量包含大量人物/历史/概念百科词条，非实时新闻热点，已默认关闭；如需作为百科参考信号可手动重新启用，且单来源百科词条不会直接进入热点雷达。',
    updated_at = now()
WHERE code = 'wikipedia';

UPDATE events e
SET status = 'archived',
    archived_at = COALESCE(archived_at, now()),
    updated_at = now()
WHERE e.status <> 'archived'
  AND e.source_count <= 1
  AND EXISTS (
    SELECT 1
    FROM event_items ei
    JOIN source_items si ON si.id = ei.source_item_id
    JOIN sources s ON s.id = si.source_id
    WHERE ei.event_id = e.id AND s.code = 'wikipedia'
  )
  AND NOT EXISTS (
    SELECT 1
    FROM event_items ei
    JOIN source_items si ON si.id = ei.source_item_id
    JOIN sources s ON s.id = si.source_id
    WHERE ei.event_id = e.id AND s.code <> 'wikipedia'
  );

UPDATE sources
SET config = COALESCE(config, '{}'::jsonb) || jsonb_build_object(
      'wait_selector', 'a[href*="baidu.com/s"], [class*="category-wrap"]'
    ),
    reviewer_notes = '【免登录开箱可用】无头浏览器渲染百度热搜实时榜完整页面（含摘要与热搜指数），也可在后台切回 public_web 接口模式。',
    updated_at = now()
WHERE code = 'baidu_hot' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【免登录开箱可用】无头浏览器渲染微博热搜榜（已自动过滤商业广告位），也可在后台切回官方 API 模式。',
    updated_at = now()
WHERE code = 'weibo' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【免登录开箱可用】无头浏览器渲染抖音热点榜公开页（www.douyin.com/hot），实时提取榜单标题与热度。',
    updated_at = now()
WHERE code = 'douyin' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【免登录开箱可用】无头浏览器渲染 36氪快讯页获取完整标题与摘要，也可在后台切回 RSS 模式。',
    updated_at = now()
WHERE code = '36kr' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【需个人登录态】知乎对未登录无头浏览器会触发登录/安全验证（系统不执行绕过）。如需采集请在「无头浏览器 / 采集方式」填写个人 Cookie 或本机 Chrome Profile，或切回官方开放平台 API。',
    updated_at = now()
WHERE code = 'zhihu' AND access_method = 'headless_browser';

UPDATE sources
SET reviewer_notes = '【需个人登录态】小红书发现页对未登录访问会跳转登录页（系统不执行绕过）。如需采集请在「无头浏览器 / 采集方式」填写个人 Cookie 或本机 Chrome Profile。',
    updated_at = now()
WHERE code = 'xiaohongshu' AND access_method = 'headless_browser';

UPDATE sources
SET config = (COALESCE(config, '{}'::jsonb) - 'query') || jsonb_build_object('sort', 'stars', 'per_page', 20),
    updated_at = now()
WHERE code = 'github' AND config->>'query' = 'stars:>50 pushed:>2026-01-01';

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'migration.apply', 'system', '0008_hotspot_quality_and_sources',
   'archive standalone wikipedia encyclopedia noise, update baidu_hot headless selector, and switch github to rolling trending query',
   '{"wikipedia_default_enabled":false}'::jsonb);

INSERT INTO schema_migrations(version) VALUES ('0008_hotspot_quality_and_sources.sql') ON CONFLICT (version) DO NOTHING;

-- ----------------------------------------------------------------------------
-- Migration: 0009_mainstream_zero_auth_refactor.sql
-- ----------------------------------------------------------------------------
-- Refactor TrendRadar to a zero-authentication mainstream news & hot-list roster.
--
-- 1. Remove all sources requiring API keys, OAuth tokens, paid third-party
--    credentials, personal login Cookies, or generating non-news noise
--    (encyclopedia bios, git repos, unstable datasets, redundant feeds).
-- 2. Clean up orphaned items, runs, jobs, and events that only belonged to the
--    removed sources so the dashboard and radar immediately reflect the new
--    mainstream news strategy.
-- 3. Upsert and enable 15 verified zero-auth mainstream China + Global news and
--    real-time hot-list sources out of the box.

-- Step 1: Delete removed sources and their dependent rows.
DELETE FROM jobs
WHERE source_id IN (
  SELECT id FROM sources WHERE code IN (
    'youtube', 'weibo_socialtoai', 'zhihu_socialtoai', 'douyin_socialtoai', 'xiaohongshu_socialtoai',
    'zhihu', 'xiaohongshu', 'wikipedia', 'github', 'gdelt', 'mastodon', 'rss',
    'people_cn', 'oschina', 'solidot', 'leiphone', 'geekpark', 'ifanr', 'sspai'
  )
);

DELETE FROM source_runs
WHERE source_id IN (
  SELECT id FROM sources WHERE code IN (
    'youtube', 'weibo_socialtoai', 'zhihu_socialtoai', 'douyin_socialtoai', 'xiaohongshu_socialtoai',
    'zhihu', 'xiaohongshu', 'wikipedia', 'github', 'gdelt', 'mastodon', 'rss',
    'people_cn', 'oschina', 'solidot', 'leiphone', 'geekpark', 'ifanr', 'sspai'
  )
);

DELETE FROM source_items
WHERE source_id IN (
  SELECT id FROM sources WHERE code IN (
    'youtube', 'weibo_socialtoai', 'zhihu_socialtoai', 'douyin_socialtoai', 'xiaohongshu_socialtoai',
    'zhihu', 'xiaohongshu', 'wikipedia', 'github', 'gdelt', 'mastodon', 'rss',
    'people_cn', 'oschina', 'solidot', 'leiphone', 'geekpark', 'ifanr', 'sspai'
  )
);

DELETE FROM sources
WHERE code IN (
  'youtube', 'weibo_socialtoai', 'zhihu_socialtoai', 'douyin_socialtoai', 'xiaohongshu_socialtoai',
  'zhihu', 'xiaohongshu', 'wikipedia', 'github', 'gdelt', 'mastodon', 'rss',
  'people_cn', 'oschina', 'solidot', 'leiphone', 'geekpark', 'ifanr', 'sspai'
);

-- Clean up events that no longer have any linked source_items after source removal.
DELETE FROM events e
WHERE NOT EXISTS (
  SELECT 1 FROM event_items ei WHERE ei.event_id = e.id
);

-- Recompute counts on any remaining events that lost partial items.
UPDATE events e
SET item_count = st.items,
    source_count = st.sources,
    updated_at = now()
FROM (
  SELECT ei.event_id,
         count(*)::int AS items,
         count(DISTINCT si.source_id)::int AS sources
  FROM event_items ei
  JOIN source_items si ON si.id = ei.source_item_id
  GROUP BY ei.event_id
) st
WHERE e.id = st.event_id
  AND (e.item_count <> st.items OR e.source_count <> st.sources);

-- Step 2: Upsert and enable the 15 curated zero-auth mainstream sources.
INSERT INTO sources
  (code, name, access_method, terms_url, authorization_status,
   automated_access_allowed, storage_allowed, attribution_required,
   enabled, schedule_seconds, schedule_type, schedule_timezone,
   config, reviewer_notes, reviewed_at, next_run_at)
VALUES
  -- 国内权威新闻与综合
  ('chinanews', '中国新闻网', 'rss', 'https://www.chinanews.com.cn/', 'approved',
   true, true, true, true, 900, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.chinanews.com.cn/rss/scroll-news.xml"],"group":"cn_news"}'::jsonb,
   '国内主流权威滚动新闻源（免认证 RSS）。', now(), now()),

  ('xinhua', '新华网·时政', 'rss', 'https://www.xinhuanet.com/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.xinhuanet.com/politics/news_politics.xml"],"group":"cn_news"}'::jsonb,
   '国内权威政经与政策新闻源（免认证 RSS）。', now(), now()),

  ('thepaper', '澎湃新闻', 'rss', 'https://www.thepaper.cn/', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://feedx.net/rss/thepaper.xml"],"group":"cn_news"}'::jsonb,
   '国内主流时政、社会与深度商业新闻源（免认证 RSS）。', now(), now()),

  -- 国内科技与财经商业
  ('36kr', '36氪快讯', 'headless_browser', 'https://36kr.com/newsflashes', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"preset":"36kr","url":"https://36kr.com/newsflashes","wait_selector":".newsflash-item, .kr-shadow-content","wait_ms":2500,"scroll_times":1,"limit":40,"language":"zh","group":"cn_tech_finance"}'::jsonb,
   '国内科技、创投、财经与商业实时快讯（免登录无头浏览器渲染）。', now(), now()),

  ('tmtpost', '钛媒体', 'rss', 'https://www.tmtpost.com/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.tmtpost.com/rss"],"group":"cn_tech_finance"}'::jsonb,
   '国内主流科技与财经商业深度资讯（免认证 RSS）。', now(), now()),

  ('ithome', 'IT之家', 'rss', 'https://www.ithome.com/', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.ithome.com/rss/"],"group":"cn_tech_finance"}'::jsonb,
   '国内科技、AI、消费电子与新能源汽车热点资讯（免认证 RSS，自动过滤优惠推广）。', now(), now()),

  ('infoq_cn', 'InfoQ 中文', 'rss', 'https://www.infoq.cn/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://www.infoq.cn/feed"],"group":"cn_tech_finance"}'::jsonb,
   '国内软件工程、AI 架构与云计算主流技术媒体（免认证 RSS）。', now(), now()),

  -- 国内免登录实时热榜（无头浏览器）
  ('baidu_hot', '百度热搜', 'headless_browser', 'https://top.baidu.com/board?tab=realtime', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"preset":"baidu_hot","url":"https://top.baidu.com/board?tab=realtime","wait_selector":"a[href*=\"baidu.com/s\"], [class*=\"category-wrap\"]","wait_ms":2000,"limit":50,"language":"zh","group":"cn_hotlist"}'::jsonb,
   '国内实时全民热搜榜，含摘要与热搜指数（免登录无头浏览器渲染）。', now(), now()),

  ('weibo', '微博热搜', 'headless_browser', 'https://s.weibo.com/top/summary', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"preset":"weibo","url":"https://s.weibo.com/top/summary","wait_selector":"#pl_top_realtimehot table tbody tr","wait_ms":2500,"limit":50,"language":"zh","group":"cn_hotlist"}'::jsonb,
   '国内实时舆情与社会热搜榜，已自动过滤商业广告位（免登录无头浏览器渲染）。', now(), now()),

  ('douyin', '抖音热榜', 'headless_browser', 'https://www.douyin.com/hot', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"preset":"douyin","url":"https://www.douyin.com/hot","wait_ms":3500,"scroll_times":1,"limit":50,"language":"zh","group":"cn_hotlist"}'::jsonb,
   '国内短视频实时热点风向榜（免登录无头浏览器渲染）。', now(), now()),

  -- 全球主流新闻与科技财经（零认证）
  ('bbc_world', 'BBC 国际新闻', 'rss', 'https://www.bbc.com/news/world', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://feeds.bbci.co.uk/news/world/rss.xml"],"group":"global_news"}'::jsonb,
   '全球主流国际要闻与地缘动态（免认证官方 RSS）。', now(), now()),

  ('bbc_tech', 'BBC 科技', 'rss', 'https://www.bbc.com/news/technology', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://feeds.bbci.co.uk/news/technology/rss.xml"],"group":"global_news"}'::jsonb,
   '全球主流科技与数字经济要闻（免认证官方 RSS）。', now(), now()),

  ('cnbc', 'CNBC 财经', 'rss', 'https://www.cnbc.com/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://search.cnbc.com/rs/search/combinedcms/view.xml?partnerId=wrss01&id=100003114"],"group":"global_news"}'::jsonb,
   '全球金融市场、美股与宏观财经头条（免认证官方 RSS）。', now(), now()),

  ('techcrunch', 'TechCrunch', 'rss', 'https://techcrunch.com/', 'approved',
   true, true, true, true, 1800, 'interval', 'Asia/Shanghai',
   '{"feeds":["https://techcrunch.com/feed/"],"group":"global_news"}'::jsonb,
   '全球 AI、创投与硅谷科技商业主流媒体（免认证官方 RSS）。', now(), now()),

  ('hackernews', 'Hacker News', 'api', 'https://news.ycombinator.com/', 'approved',
   true, true, true, true, 1200, 'interval', 'Asia/Shanghai',
   '{"lists":["topstories"],"limit":25,"group":"global_news"}'::jsonb,
   '全球开发者与技术商业前沿讨论 Top 25（免认证官方接口）。', now(), now())

ON CONFLICT (code) DO UPDATE SET
  name = EXCLUDED.name,
  access_method = EXCLUDED.access_method,
  terms_url = EXCLUDED.terms_url,
  authorization_status = 'approved',
  automated_access_allowed = true,
  storage_allowed = true,
  enabled = true,
  schedule_seconds = EXCLUDED.schedule_seconds,
  config = EXCLUDED.config,
  reviewer_notes = EXCLUDED.reviewer_notes,
  reviewed_at = COALESCE(sources.reviewed_at, now()),
  consecutive_failures = 0,
  last_error = NULL,
  next_run_at = now(),
  updated_at = now();

INSERT INTO audit_logs (actor, action, target_type, target_id, reason, details)
VALUES
  ('system', 'migration.apply', 'system', '0009_mainstream_zero_auth_refactor',
   'removed all auth-required/noisy sources and enabled 15 zero-auth mainstream China + Global news & hot-list sources',
   '{"active_sources":["chinanews","xinhua","thepaper","36kr","tmtpost","ithome","infoq_cn","baidu_hot","weibo","douyin","bbc_world","bbc_tech","cnbc","techcrunch","hackernews"]}'::jsonb);

INSERT INTO schema_migrations(version) VALUES ('0009_mainstream_zero_auth_refactor.sql') ON CONFLICT (version) DO NOTHING;

COMMIT;
