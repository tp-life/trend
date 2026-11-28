// Package wikipedia implements the official Wikimedia Pageviews API connector.
// It records daily pageview totals for the most-viewed articles in one project.
// Only page titles, canonical article URLs and aggregate view counts are
// stored; article text is never fetched or re-hosted.
package wikipedia

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/source"
)

const (
	id           = "wikipedia"
	defaultBase  = "https://wikimedia.org/api/rest_v1"
	defaultProj  = "zh.wikipedia"
	defaultAcc   = "all-access"
	dayLayout    = "2006-01-02"
	maxRetries   = 1
	attribution  = "Wikimedia Pageviews API"
	defaultLimit = 50
)

// Connector reads the daily top-pageviews endpoint for one Wikimedia project.
type Connector struct {
	project string
	access  string
	limit   int
	ua      string
	base    string
	client  source.HTTPDoer
}

type config struct {
	Project string `json:"project"`
	Access  string `json:"access"`
	Limit   int    `json:"limit"`
	BaseURL string `json:"base_url"`
}

// New builds a connector from JSON config:
// {"project":"zh.wikipedia","access":"all-access","limit":50}.
func New(cfg source.Config) (source.Connector, error) {
	var conf config
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("wikipedia config: %w", err)
		}
	}
	project := normalizeProject(conf.Project)
	access := strings.TrimSpace(conf.Access)
	if access == "" {
		access = defaultAcc
	}
	switch access {
	case "all-access", "desktop", "mobile-app", "mobile-web":
	default:
		return nil, fmt.Errorf("wikipedia config: unsupported access %q", access)
	}
	limit := conf.Limit
	if limit <= 0 || limit > 500 {
		limit = defaultLimit
	}
	base := strings.TrimRight(strings.TrimSpace(conf.BaseURL), "/")
	if base == "" {
		base = defaultBase
	}
	return &Connector{
		project: project,
		access:  access,
		limit:   limit,
		ua:      cfg.UserAgent,
		base:    base,
		client:  source.NewHTTPClient(),
	}, nil
}

// NewWithClient is used by tests to inject an HTTP client and base URL.
func NewWithClient(project, access string, limit int, ua, base string, client source.HTTPDoer) *Connector {
	return &Connector{
		project: normalizeProject(project), access: access, limit: limit,
		ua: ua, base: strings.TrimRight(base, "/"), client: client,
	}
}

func (c *Connector) ID() string { return id }

type pageviewsResponse struct {
	Items []struct {
		Project  string `json:"project"`
		Access   string `json:"access"`
		Year     string `json:"year"`
		Month    string `json:"month"`
		Day      string `json:"day"`
		Articles []struct {
			Article string  `json:"article"`
			Views   float64 `json:"views"`
			Rank    int     `json:"rank"`
		} `json:"articles"`
	} `json:"items"`
}

// notPublishedError means yesterday's aggregate is not available yet. The
// caller retries the previous day instead of treating this as a heat decline.
type notPublishedError struct {
	date  time.Time
	cause error
}

func (e *notPublishedError) Error() string {
	return fmt.Sprintf("pageviews for %s are not published yet: %v", e.date.Format(dayLayout), e.cause)
}

func (e *notPublishedError) Unwrap() error { return e.cause }

// Fetch reads the most recent complete UTC day. Wikimedia publishes daily
// aggregates with a delay, so a 404 for yesterday falls back one day.
func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	target := utcDay(now.AddDate(0, 0, -1))
	if last, _ := cursor["date"].(string); last == target.Format(dayLayout) {
		next := source.Cursor{"date": last, "last_run_at": now.Format(time.RFC3339)}
		result.NextCursor = &next
		return result, nil
	}

	items, used, err := c.fetchDate(ctx, target)
	for attempt := 0; err != nil && attempt < maxRetries; attempt++ {
		var np *notPublishedError
		if !errors.As(err, &np) {
			break
		}
		target = target.AddDate(0, 0, -1)
		items, used, err = c.fetchDate(ctx, target)
	}
	if err != nil {
		return result, err
	}
	result.Items = items
	next := source.Cursor{
		"date":        used.Format(dayLayout),
		"last_run_at": now.Format(time.RFC3339),
	}
	result.NextCursor = &next
	return result, nil
}

func (c *Connector) fetchDate(ctx context.Context, date time.Time) ([]source.RawItem, time.Time, error) {
	endpoint := fmt.Sprintf("%s/metrics/pageviews/top/%s/%s/%04d/%02d/%02d",
		c.base, url.PathEscape(c.project), url.PathEscape(c.access),
		date.Year(), int(date.Month()), date.Day())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, date, source.NewClassified(source.ErrInvalidConfig, err)
	}
	body, resp, err := source.DoRequest(ctx, c.client, req, c.ua)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return nil, date, &notPublishedError{date: date, cause: err}
		}
		return nil, date, err
	}
	var payload pageviewsResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, date, source.NewClassified(source.ErrParser, fmt.Errorf("decode Wikimedia pageviews: %w", err))
	}
	if len(payload.Items) == 0 || len(payload.Items[0].Articles) == 0 {
		return nil, date, &notPublishedError{
			date: date, cause: fmt.Errorf("response contained no top articles"),
		}
	}

	articles := payload.Items[0].Articles
	items := make([]source.RawItem, 0, minInt(len(articles), c.limit))
	for _, a := range articles {
		if len(items) >= c.limit {
			break
		}
		article := strings.TrimSpace(html.UnescapeString(a.Article))
		if article == "" || a.Views <= 0 || excludedPage(article) {
			continue
		}
		title := strings.ReplaceAll(article, "_", " ")
		views := strconv.FormatFloat(a.Views, 'f', 0, 64)
		sum := sha256.Sum256([]byte(c.project + "|" + date.Format(dayLayout) + "|" + article))
		published := date
		items = append(items, source.RawItem{
			ExternalID:  "wikipedia:" + hex.EncodeToString(sum[:12]),
			Title:       title,
			URL:         articleURL(c.project, article),
			Summary:     fmt.Sprintf("Wikipedia pageviews: %s views on %s (%s)", views, date.Format(dayLayout), c.project),
			Language:    projectLanguage(c.project),
			PublishedAt: &published,
			Metrics: map[string]float64{
				"pageviews": a.Views,
				"rank":      float64(a.Rank),
			},
			Metadata: map[string]any{
				"project":      c.project,
				"access":       c.access,
				"article":      article,
				"date":         date.Format(dayLayout),
				"rank":         a.Rank,
				"attribution":  attribution,
				"content_kind": "encyclopedia",
			},
		})
	}
	return items, date, nil
}

// HealthCheck verifies that the pageviews endpoint is reachable. It uses the
// same fallback as Fetch because yesterday's data can legitimately lag.
func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	target := utcDay(time.Now().UTC().AddDate(0, 0, -1))
	_, _, err := c.fetchDate(ctx, target)
	if err != nil {
		var np *notPublishedError
		if errors.As(err, &np) {
			_, _, err = c.fetchDate(ctx, target.AddDate(0, 0, -1))
		}
	}
	lat := time.Since(start).Milliseconds()
	if err == nil {
		return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "Wikimedia Pageviews API reachable"}
	}
	status := "delayed"
	switch source.KindOf(err) {
	case source.ErrRateLimited:
		status = "rate_limited"
	case source.ErrAuthRequired:
		status = "auth_required"
	case source.ErrParser:
		status = "parser_error"
	case source.ErrInvalidConfig:
		status = "disabled"
	}
	return source.HealthResult{Status: status, LatencyMS: lat, Message: err.Error()}
}

func normalizeProject(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	v = strings.TrimSuffix(v, ".org")
	if v == "" {
		return defaultProj
	}
	if !strings.Contains(v, ".") {
		v += ".wikipedia"
	}
	return v
}

func projectLanguage(project string) string {
	if i := strings.IndexByte(project, '.'); i > 0 {
		return project[:i]
	}
	return ""
}

func articleURL(project, article string) string {
	host := project
	if !strings.HasSuffix(host, ".org") {
		host += ".org"
	}
	u := url.URL{Scheme: "https", Host: host, Path: "/wiki/" + article}
	return u.String()
}

func utcDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// excludedPage removes navigation and maintenance pages that dominate the
// pageviews top list but are not topical signals.
func excludedPage(article string) bool {
	lower := strings.ToLower(strings.TrimSpace(article))
	if lower == "main_page" || lower == "main page" || lower == "-" {
		return true
	}
	prefixes := []string{
		"special:", "wikipedia:", "category:", "portal:", "file:", "talk:",
		"user:", "help:", "template:", "draft:", "module:", "mediawiki:",
		"book:", "timedtext:", "list_of_", "list of ",
		"特殊:", "特殊：", "分类:", "分类：", "主题:", "主题：", "文件:", "文件：",
		"图像:", "图像：", "讨论:", "讨论：", "用户:", "用户：", "帮助:", "帮助：",
		"模板:", "模板：", "草稿:", "草稿：", "模块:", "模块：",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	if strings.HasSuffix(lower, "列表") || strings.HasSuffix(lower, "_(disambiguation)") || strings.HasSuffix(lower, "(消歧义)") {
		return true
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
