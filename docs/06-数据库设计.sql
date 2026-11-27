CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS vector;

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
    reviewed_at TIMESTAMPTZ,
    reviewer_notes TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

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
    external_id TEXT,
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
CREATE INDEX idx_source_items_fingerprint ON source_items(content_fingerprint);
CREATE INDEX idx_source_items_url_hash ON source_items(canonical_url_hash);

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
    status TEXT NOT NULL DEFAULT 'discovered'
      CHECK (status IN ('discovered','rising','peak','declining','archived')),
    confidence DOUBLE PRECISION,
    hot_score DOUBLE PRECISION,
    trend_score DOUBLE PRECISION,
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    current_version INTEGER NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_events_last_seen ON events(last_seen_at DESC);
CREATE INDEX idx_events_hot_score ON events(hot_score DESC NULLS LAST);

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
    source_count INTEGER NOT NULL DEFAULT 0,
    item_count INTEGER NOT NULL DEFAULT 0,
    coverage JSONB NOT NULL DEFAULT '{}'::jsonb,
    data_quality TEXT NOT NULL DEFAULT 'complete',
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

CREATE TABLE event_embeddings (
    event_id UUID PRIMARY KEY REFERENCES events(id) ON DELETE CASCADE,
    model_name TEXT NOT NULL,
    model_version TEXT NOT NULL,
    embedding vector(1024),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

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
    status TEXT NOT NULL DEFAULT 'hypothesis'
      CHECK (status IN ('hypothesis','validating','validated','rejected')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_opportunities_score ON opportunities(total_score DESC NULLS LAST);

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
