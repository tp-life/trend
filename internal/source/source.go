// Package source defines the connector contract. Connectors are responsible
// only for talking to an external source and mapping its payload into RawItem
// values. They never write business tables directly.
package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/browser"
)

// Cursor is an opaque, JSON-serializable checkpoint. Connectors must tolerate
// an empty or partially populated cursor.
type Cursor map[string]any

// RawItem is a source item before normalization.
type RawItem struct {
	ExternalID  string
	Title       string
	URL         string
	Summary     string
	Content     string
	Language    string
	PublishedAt *time.Time
	Metrics     map[string]float64
	Metadata    map[string]any
}

// FetchResult contains one page of connector output.
type FetchResult struct {
	Items              []RawItem
	NextCursor         *Cursor
	FetchedAt          time.Time
	HasMore            bool
	RequestCount       int
	RateLimitRemaining *int
	Warnings           []string
}

// HealthResult is the outcome of a lightweight source health probe.
type HealthResult struct {
	Status             string // healthy | delayed | rate_limited | auth_required | parser_error | disabled
	LatencyMS          int64
	Message            string
	RateLimitRemaining *int
}

// Connector is implemented by every source adapter.
type Connector interface {
	ID() string
	Fetch(ctx context.Context, cursor Cursor) (FetchResult, error)
	HealthCheck(ctx context.Context) HealthResult
}

// Config carries everything a factory needs. ConfigJSON is the source-specific
// JSON registered in the sources table.
type Config struct {
	SourceCode        string
	AccessMethod      string
	ConfigJSON        json.RawMessage
	UserAgent         string
	GitHubToken       string
	GDELTQuery        string
	HackerNewsLimit   int
	YouTubeAPIKey     string
	MastodonInstance  string
	WeiboAccessToken  string
	ZhihuAccessSecret string
	SocialToAIAPIKey  string
	FallbackRSSFeeds  []string
	Browser           browser.Config
	BrowserFetcher    browser.Fetcher
}

// Factory builds a connector for one registered source.
type Factory func(Config) (Connector, error)

// ErrorKind classifies connector failures so the collector can record a
// visible health state instead of treating failure as zero activity.
type ErrorKind string

const (
	ErrNone          ErrorKind = ""
	ErrTimeout       ErrorKind = "timeout"
	ErrRateLimited   ErrorKind = "rate_limited"
	ErrAuthRequired  ErrorKind = "auth_required"
	ErrParser        ErrorKind = "parser_error"
	ErrNetwork       ErrorKind = "network"
	ErrUnavailable   ErrorKind = "unavailable"
	ErrInvalidConfig ErrorKind = "invalid_config"
)

// ClassifiedError wraps an error with an operator-facing kind.
type ClassifiedError struct {
	Kind       ErrorKind
	Message    string
	RetryAfter time.Duration
	Err        error
}

func (e *ClassifiedError) Error() string {
	if msg := strings.TrimSpace(e.Message); msg != "" {
		return fmt.Sprintf("%s: %s", e.Kind, msg)
	}
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Kind, e.Err)
	}
	return string(e.Kind)
}

func (e *ClassifiedError) Unwrap() error { return e.Err }

// NewClassified creates a classified error.
func NewClassified(kind ErrorKind, err error) *ClassifiedError {
	return &ClassifiedError{Kind: kind, Err: err}
}

// KindOf extracts the classification of err, defaulting to network.
func KindOf(err error) ErrorKind {
	var ce *ClassifiedError
	if errors.As(err, &ce) {
		return ce.Kind
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrTimeout
	}
	return ErrNetwork
}

// AsClassified returns the classified error if present.
func AsClassified(err error) (*ClassifiedError, bool) {
	var ce *ClassifiedError
	if errors.As(err, &ce) {
		return ce, true
	}
	return nil, false
}
