// Package gdelt implements a connector for the official GDELT 2.0 Doc API.
// GDELT returns worldwide news article metadata. The connector stores only
// headline, canonical link, language, country and publication time, and sets
// attribution metadata for the UI.
package gdelt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/source"
)

const (
	id      = "gdelt"
	apiBase = "https://api.gdeltproject.org/api/v2/doc/doc"
)

var spaceRE = regexp.MustCompile(`\s+`)

// Connector searches the GDELT Doc API on a schedule.
type Connector struct {
	query      string
	timespan   string
	maxRecords int
	ua         string
	client     source.HTTPDoer
	base       string
}

// New creates the connector from JSON config:
// {"query":"...","timespan":"30min","maxrecords":50}.
func New(cfg source.Config) (source.Connector, error) {
	var conf struct {
		Query      string `json:"query"`
		Timespan   string `json:"timespan"`
		MaxRecords int    `json:"maxrecords"`
	}
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("gdelt config: %w", err)
		}
	}
	query := strings.TrimSpace(conf.Query)
	if strings.TrimSpace(cfg.GDELTQuery) != "" {
		query = strings.TrimSpace(cfg.GDELTQuery)
	}
	if query == "" {
		query = "(sourcelang:english OR sourcelang:chinese)"
	}
	conf.Timespan = normalizeTimespan(conf.Timespan)
	if conf.MaxRecords <= 0 || conf.MaxRecords > 250 {
		conf.MaxRecords = 50
	}
	return &Connector{
		query:      query,
		timespan:   conf.Timespan,
		maxRecords: conf.MaxRecords,
		ua:         cfg.UserAgent,
		client:     source.NewHTTPClient(),
		base:       apiBase,
	}, nil
}

// NewWithClient is used by tests.
func NewWithClient(query, timespan string, maxRecords int, ua string, client source.HTTPDoer) *Connector {
	return &Connector{query: query, timespan: timespan, maxRecords: maxRecords, ua: ua, client: client, base: apiBase}
}

func (c *Connector) ID() string { return id }

type docResponse struct {
	Articles []article `json:"articles"`
}

type article struct {
	URL           string `json:"url"`
	Title         string `json:"title"`
	SeenDate      string `json:"seendate"`
	Domain        string `json:"domain"`
	Language      string `json:"language"`
	SourceCountry string `json:"sourcecountry"`
	SocialImage   string `json:"socialimage"`
}

func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	q := url.Values{}
	q.Set("query", c.query)
	q.Set("mode", "ArtList")
	q.Set("format", "json")
	q.Set("timespan", c.timespan)
	q.Set("maxrecords", strconv.Itoa(c.maxRecords))
	q.Set("sort", "datedesc")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"?"+q.Encode(), nil)
	if err != nil {
		return result, source.NewClassified(source.ErrInvalidConfig, err)
	}
	body, httpResp, err := source.DoRequest(ctx, c.client, req, c.ua)
	result.RequestCount = 1
	if httpResp != nil {
		result.RateLimitRemaining = source.RateLimitRemaining(httpResp.Header)
	}
	if err != nil {
		return result, err
	}
	trimmed := strings.TrimSpace(string(body))
	lowerBody := strings.ToLower(trimmed)
	// GDELT signals throttling and empty result sets with plain text while
	// returning HTTP 200. Both must be identified explicitly rather than being
	// recorded as parser failures or zero activity.
	if strings.Contains(lowerBody, "please limit requests") || strings.Contains(lowerBody, "too many requests") {
		return result, &source.ClassifiedError{
			Kind: source.ErrRateLimited, Message: truncate(trimmed, 200),
			RetryAfter: 15 * time.Minute, Err: fmt.Errorf("gdelt throttled the request"),
		}
	}
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		if strings.Contains(lowerBody, "no articles") || strings.Contains(lowerBody, "no results") {
			next := source.Cursor{"last_run_at": now.Format(time.RFC3339)}
			result.NextCursor = &next
			return result, nil
		}
		return result, source.NewClassified(source.ErrParser, fmt.Errorf("unexpected GDELT response: %s", truncate(trimmed, 200)))
	}
	var resp docResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return result, source.NewClassified(source.ErrParser, fmt.Errorf("decode GDELT json: %w", err))
	}
	seen := map[string]bool{}
	var latest string
	for _, a := range resp.Articles {
		a.URL = strings.TrimSpace(a.URL)
		a.Title = cleanTitle(a.Title)
		if a.URL == "" || a.Title == "" {
			continue
		}
		published := parseSeenDate(a.SeenDate)
		idKey := a.URL
		if a.SeenDate != "" {
			idKey += "|" + a.SeenDate
		}
		sum := sha256.Sum256([]byte(idKey))
		externalID := "gdelt:" + hex.EncodeToString(sum[:12])
		if seen[externalID] {
			continue
		}
		seen[externalID] = true
		lang := normalizeLanguage(a.Language)
		meta := map[string]any{
			"domain":         a.Domain,
			"source_country": a.SourceCountry,
			"attribution":    "GDELT Project",
			"gdelt_query":    c.query,
		}
		if a.SocialImage != "" {
			meta["social_image"] = a.SocialImage
		}
		result.Items = append(result.Items, source.RawItem{
			ExternalID:  externalID,
			Title:       a.Title,
			URL:         a.URL,
			Language:    lang,
			PublishedAt: published,
			Metadata:    meta,
		})
		if a.SeenDate > latest {
			latest = a.SeenDate
		}
	}
	next := source.Cursor{"last_run_at": now.Format(time.RFC3339)}
	if latest != "" {
		next["last_seen_date"] = latest
	}
	result.NextCursor = &next
	return result, nil
}

func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	q := url.Values{}
	q.Set("query", c.query)
	q.Set("mode", "ArtList")
	q.Set("format", "json")
	q.Set("timespan", c.timespan)
	q.Set("maxrecords", "1")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"?"+q.Encode(), nil)
	if err != nil {
		return source.HealthResult{Status: "parser_error", Message: err.Error()}
	}
	body, httpResp, err := source.DoRequest(ctx, c.client, req, c.ua)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		kind := source.KindOf(err)
		status := "delayed"
		switch kind {
		case source.ErrRateLimited:
			status = "rate_limited"
		case source.ErrAuthRequired:
			status = "auth_required"
		case source.ErrParser:
			status = "parser_error"
		}
		return source.HealthResult{Status: status, LatencyMS: lat, Message: err.Error()}
	}
	if strings.Contains(strings.ToLower(string(body)), "please limit requests") {
		return source.HealthResult{Status: "rate_limited", LatencyMS: lat, Message: "GDELT asked the client to slow down"}
	}
	var remaining *int
	if httpResp != nil {
		remaining = source.RateLimitRemaining(httpResp.Header)
	}
	return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "GDELT Doc API reachable", RateLimitRemaining: remaining}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// normalizeTimespan enforces the GDELT Doc API's minimum window. The API
// rejects short windows such as 30min with "Timespan is too short".
func normalizeTimespan(v string) string {
	v = strings.TrimSpace(v)
	if d, err := time.ParseDuration(v); err == nil && d >= time.Hour {
		return v
	}
	if strings.HasSuffix(v, "d") || strings.HasSuffix(v, "w") || strings.HasSuffix(v, "y") {
		return v
	}
	return "1h"
}

func parseSeenDate(v string) *time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	for _, layout := range []string{"20060102150405", "2006-01-02T15:04:05Z", time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, v); err == nil {
			u := t.UTC()
			return &u
		}
	}
	return nil
}

func normalizeLanguage(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "english", "en":
		return "en"
	case "chinese", "zh", "zh-cn", "zh-tw":
		return "zh"
	case "spanish", "es":
		return "es"
	case "french", "fr":
		return "fr"
	case "german", "de":
		return "de"
	case "japanese", "ja":
		return "ja"
	case "korean", "ko":
		return "ko"
	case "russian", "ru":
		return "ru"
	case "arabic", "ar":
		return "ar"
	case "portuguese", "pt":
		return "pt"
	case "italian", "it":
		return "it"
	default:
		return strings.ToLower(strings.TrimSpace(v))
	}
}

func cleanTitle(v string) string {
	v = html.UnescapeString(v)
	v = strings.ReplaceAll(v, " ", " ")
	v = spaceRE.ReplaceAllString(v, " ")
	return strings.TrimSpace(v)
}
