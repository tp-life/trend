// Package domain holds the shared data structures exchanged between the
// storage, processing and HTTP layers. It intentionally has no dependencies
// on database or transport packages.
package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Source is a registered external data source together with its
// authorization record. Authorization is enforced by the collector: a source
// can only run when it is enabled *and* approved.
type Source struct {
	ID                     uuid.UUID       `json:"id"`
	Code                   string          `json:"code"`
	Name                   string          `json:"name"`
	AccessMethod           string          `json:"access_method"`
	TermsURL               *string         `json:"terms_url"`
	AuthorizationStatus    string          `json:"authorization_status"`
	AutomatedAccessAllowed *bool           `json:"automated_access_allowed"`
	StorageAllowed         *bool           `json:"storage_allowed"`
	CommercialUseAllowed   *bool           `json:"commercial_use_allowed"`
	RedistributionAllowed  *bool           `json:"redistribution_allowed"`
	AttributionRequired    bool            `json:"attribution_required"`
	RetentionDays          *int            `json:"retention_days"`
	RateLimitPolicy        *string         `json:"rate_limit_policy"`
	Enabled                bool            `json:"enabled"`
	ScheduleSeconds        int             `json:"schedule_seconds"`
	ScheduleType           string          `json:"schedule_type"`
	ScheduleCron           *string         `json:"schedule_cron"`
	ScheduleTimes          []string        `json:"schedule_times"`
	ScheduleTimezone       string          `json:"schedule_timezone"`
	ActiveWindowStart      *string         `json:"active_window_start"`
	ActiveWindowEnd        *string         `json:"active_window_end"`
	Config                 json.RawMessage `json:"config"`
	Cursor                 json.RawMessage `json:"-"`
	NextRunAt              *time.Time      `json:"next_run_at"`
	LastAttemptAt          *time.Time      `json:"last_attempt_at"`
	LastSuccessAt          *time.Time      `json:"last_success_at"`
	ConsecutiveFailures    int             `json:"consecutive_failures"`
	LastHealthStatus       string          `json:"last_health_status"`
	LastError              *string         `json:"last_error"`
	ReviewedAt             *time.Time      `json:"reviewed_at"`
	ReviewerNotes          *string         `json:"reviewer_notes"`
	CreatedAt              time.Time       `json:"created_at"`
	UpdatedAt              time.Time       `json:"updated_at"`
}

// SourceRun is one collection attempt, retained for observability.
type SourceRun struct {
	ID            uuid.UUID       `json:"id"`
	SourceID      uuid.UUID       `json:"source_id"`
	Status        string          `json:"status"`
	StartedAt     time.Time       `json:"started_at"`
	FinishedAt    *time.Time      `json:"finished_at"`
	FetchedCount  int             `json:"fetched_count"`
	InsertedCount int             `json:"inserted_count"`
	UpdatedCount  int             `json:"updated_count"`
	ErrorCount    int             `json:"error_count"`
	LatencyMS     *int64          `json:"latency_ms"`
	ErrorCode     *string         `json:"error_code"`
	ErrorMessage  *string         `json:"error_message"`
	CursorBefore  json.RawMessage `json:"cursor_before,omitempty"`
	CursorAfter   json.RawMessage `json:"cursor_after,omitempty"`
}

// SourceItem is a normalized piece of content. Raw payload fields are kept in
// Metadata only when the source's license profile permits storage.
type SourceItem struct {
	ID                 uuid.UUID          `json:"id"`
	SourceID           uuid.UUID          `json:"source_id"`
	SourceCode         string             `json:"source_code,omitempty"`
	SourceName         string             `json:"source_name,omitempty"`
	ExternalID         string             `json:"external_id"`
	Platform           string             `json:"platform"`
	Title              string             `json:"title"`
	URL                *string            `json:"url"`
	CanonicalURLHash   *string            `json:"-"`
	Summary            *string            `json:"summary"`
	ContentText        *string            `json:"content_text,omitempty"`
	Language           *string            `json:"language"`
	PublishedAt        *time.Time         `json:"published_at"`
	CollectedAt        time.Time          `json:"collected_at"`
	ContentFingerprint string             `json:"content_fingerprint"`
	LicenseProfile     string             `json:"license_profile"`
	Metadata           json.RawMessage    `json:"metadata"`
	Metrics            map[string]float64 `json:"metrics,omitempty"`
	CreatedAt          time.Time          `json:"created_at"`
	UpdatedAt          time.Time          `json:"updated_at"`
}

// EventSource is a compact source attribution attached to an event.
type EventSource struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Event is an aggregated news event.
type Event struct {
	ID                   uuid.UUID     `json:"id"`
	Title                string        `json:"title"`
	Summary              *string       `json:"summary"`
	Category             *string       `json:"category"`
	LanguageGroup        *string       `json:"language_group"`
	Region               *string       `json:"region"`
	Keywords             []string      `json:"keywords"`
	Status               string        `json:"status"`
	Confidence           *float64      `json:"confidence"`
	HotScore             *float64      `json:"hot_score"`
	TrendScore           *float64      `json:"trend_score"`
	TrendLabel           *string       `json:"trend_label"`
	Growth               *float64      `json:"growth"`
	Acceleration         *float64      `json:"acceleration"`
	AnomalyScore         *float64      `json:"anomaly_score"`
	SourceCount          int           `json:"source_count"`
	ItemCount            int           `json:"item_count"`
	Sources              []EventSource `json:"sources,omitempty"`
	PrimaryURL           *string       `json:"primary_url,omitempty"`
	FirstSeenAt          time.Time     `json:"first_seen_at"`
	LastSeenAt           time.Time     `json:"last_seen_at"`
	CurrentVersion       int           `json:"current_version"`
	SentimentUpdatedAt   *time.Time    `json:"-"`
	OpportunityUpdatedAt *time.Time    `json:"-"`
	CreatedAt            time.Time     `json:"created_at"`
	UpdatedAt            time.Time     `json:"updated_at"`
}

// EventItem links a source item to an event with clustering metadata.
type EventItem struct {
	EventID           uuid.UUID   `json:"event_id"`
	SourceItemID      uuid.UUID   `json:"source_item_id"`
	ClusterConfidence *float64    `json:"cluster_confidence"`
	AlgorithmVersion  string      `json:"algorithm_version"`
	RelationType      string      `json:"relation_type"`
	AssignedAt        time.Time   `json:"assigned_at"`
	Item              *SourceItem `json:"item,omitempty"`
}

// EventSnapshot is one point in an event's heat time series.
type EventSnapshot struct {
	ID           int64           `json:"id"`
	EventID      uuid.UUID       `json:"event_id"`
	CapturedAt   time.Time       `json:"captured_at"`
	HotScore     *float64        `json:"hot_score"`
	RawHeat      *float64        `json:"-"`
	TrendScore   *float64        `json:"trend_score"`
	Growth       *float64        `json:"growth"`
	Acceleration *float64        `json:"acceleration"`
	AnomalyScore *float64        `json:"anomaly_score"`
	SourceCount  int             `json:"source_count"`
	ItemCount    int             `json:"item_count"`
	Coverage     json.RawMessage `json:"coverage"`
	DataQuality  string          `json:"data_quality"`
	// Status and TrendLabel are derived state propagated to the event row; they
	// are not stored on the snapshot itself.
	Status     string `json:"-"`
	TrendLabel string `json:"-"`
}

// Evidence records a claim and whether an item supports, contradicts or only
// contextualizes it. Unverified claims must stay labelled as such.
type Evidence struct {
	ID                      uuid.UUID   `json:"id"`
	EventID                 uuid.UUID   `json:"event_id"`
	SourceItemID            *uuid.UUID  `json:"source_item_id"`
	Claim                   string      `json:"claim"`
	EvidenceType            string      `json:"evidence_type"`
	SourceIndependenceGroup *string     `json:"source_independence_group"`
	Confidence              *float64    `json:"confidence"`
	CreatedAt               time.Time   `json:"created_at"`
	Item                    *SourceItem `json:"item,omitempty"`
}

// Sentiment is an event-level or item-level analysis record.
type Sentiment struct {
	ID            uuid.UUID       `json:"id"`
	EventID       uuid.UUID       `json:"event_id"`
	SourceItemID  *uuid.UUID      `json:"source_item_id"`
	Label         string          `json:"label"`
	Confidence    *float64        `json:"confidence"`
	Aspects       json.RawMessage `json:"aspects"`
	SampleCount   int             `json:"sample_count"`
	SourceMix     json.RawMessage `json:"source_mix"`
	ModelName     *string         `json:"model_name"`
	ModelVersion  *string         `json:"model_version"`
	PromptVersion *string         `json:"prompt_version"`
	AnalyzedAt    time.Time       `json:"analyzed_at"`
}

// Opportunity is a commercial hypothesis extracted from an event. Facts,
// inferences and suggestions are stored separately so the UI and reports can
// keep them distinct.
type Opportunity struct {
	ID               uuid.UUID       `json:"id"`
	EventID          *uuid.UUID      `json:"event_id"`
	Title            string          `json:"title"`
	TargetSegment    *string         `json:"target_segment"`
	PainPoint        *string         `json:"pain_point"`
	ProposedSolution *string         `json:"proposed_solution"`
	FeasibilityScore *float64        `json:"feasibility_score"`
	DemandScore      *float64        `json:"demand_score"`
	GrowthScore      *float64        `json:"growth_score"`
	CompetitionScore *float64        `json:"competition_score"`
	TotalScore       *float64        `json:"total_score"`
	Confidence       *float64        `json:"confidence"`
	Assumptions      json.RawMessage `json:"assumptions"`
	ValidationPlan   json.RawMessage `json:"validation_plan"`
	Facts            json.RawMessage `json:"facts"`
	Inferences       json.RawMessage `json:"inferences"`
	Suggestions      json.RawMessage `json:"suggestions"`
	Status           string          `json:"status"`
	EvidenceCount    int             `json:"evidence_count"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// Report is a generated daily/weekly digest.
type Report struct {
	ID              uuid.UUID       `json:"id"`
	ReportType      string          `json:"report_type"`
	Topic           *string         `json:"topic"`
	Title           string          `json:"title"`
	PeriodStart     *time.Time      `json:"period_start"`
	PeriodEnd       *time.Time      `json:"period_end"`
	ContentMarkdown string          `json:"content_markdown"`
	ModelName       *string         `json:"model_name"`
	ModelVersion    *string         `json:"model_version"`
	PromptVersion   *string         `json:"prompt_version"`
	Coverage        json.RawMessage `json:"coverage"`
	CreatedAt       time.Time       `json:"created_at"`
}

// Review is a gray-zone clustering decision awaiting a human.
type Review struct {
	ID               uuid.UUID       `json:"id"`
	SourceItemID     uuid.UUID       `json:"source_item_id"`
	CandidateEventID *uuid.UUID      `json:"candidate_event_id"`
	EventID          *uuid.UUID      `json:"event_id"`
	Score            float64         `json:"score"`
	Components       json.RawMessage `json:"components"`
	Status           string          `json:"status"`
	Reason           *string         `json:"reason"`
	CreatedAt        time.Time       `json:"created_at"`
	ResolvedAt       *time.Time      `json:"resolved_at"`
	ResolvedBy       *string         `json:"resolved_by"`
	ResolutionNote   *string         `json:"resolution_note"`
	Item             *SourceItem     `json:"item,omitempty"`
	CandidateTitle   *string         `json:"candidate_title,omitempty"`
	CandidateEvent   *Event          `json:"candidate_event,omitempty"`
}

// SourceHealth is the per-source operational summary used by the sources page.
type SourceHealth struct {
	SourceID              uuid.UUID  `json:"source_id"`
	Code                  string     `json:"code"`
	Name                  string     `json:"name"`
	Enabled               bool       `json:"enabled"`
	AuthorizationStatus   string     `json:"authorization_status"`
	LastHealthStatus      string     `json:"last_health_status"`
	LastSuccessAt         *time.Time `json:"last_success_at"`
	LastAttemptAt         *time.Time `json:"last_attempt_at"`
	ConsecutiveFailures   int        `json:"consecutive_failures"`
	SuccessRate24h        *float64   `json:"success_rate_24h"`
	Runs24h               int        `json:"runs_24h"`
	MedianLatencyMS       *float64   `json:"median_latency_ms"`
	ItemsPerRun           *float64   `json:"items_per_run"`
	LastError             *string    `json:"last_error"`
	ScheduleSeconds       int        `json:"schedule_seconds"`
	EventCount            int        `json:"event_count"`
	TermsURL              *string    `json:"terms_url"`
	AttributionRequired   bool       `json:"attribution_required"`
	RedistributionAllowed *bool      `json:"redistribution_allowed"`
}

// Dashboard is the aggregate payload behind the landing page.
type Dashboard struct {
	GeneratedAt      time.Time      `json:"generated_at"`
	SourceCount      int            `json:"source_count"`
	EnabledSources   int            `json:"enabled_sources"`
	EventCount24h    int            `json:"event_count_24h"`
	ItemCount24h     int            `json:"item_count_24h"`
	OpportunityCount int            `json:"opportunity_count"`
	Today            []Event        `json:"today"`
	Rising           []Event        `json:"rising"`
	CrossSource      []Event        `json:"cross_source"`
	Sources          []SourceHealth `json:"sources"`
}
