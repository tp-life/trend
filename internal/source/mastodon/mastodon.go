// Package mastodon implements a connector for the public Mastodon API. It
// reads an instance's trending or public timeline and stores only public post
// metadata, a short text excerpt, counters and the canonical status URL.
// Sensitive posts are skipped. Each instance has its own terms and moderation
// policy, so the source must be reviewed before it is enabled.
package mastodon

import (
	"context"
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
	id          = "mastodon"
	defaultHost = "https://m.cmx.im"
	attribution = "Mastodon public API"
)

var (
	tagRE   = regexp.MustCompile(`<[^>]+>`)
	spaceRE = regexp.MustCompile(`\s+`)
)

// Connector reads public statuses from one Mastodon instance.
type Connector struct {
	instance string
	timeline string
	limit    int
	ua       string
	client   source.HTTPDoer
}

type config struct {
	Instance string `json:"instance"`
	Timeline string `json:"timeline"`
	Limit    int    `json:"limit"`
}

// New builds a connector from JSON config:
// {"instance":"https://m.cmx.im","timeline":"trends","limit":20}.
func New(cfg source.Config) (source.Connector, error) {
	var conf config
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("mastodon config: %w", err)
		}
	}
	instance := strings.TrimSpace(conf.Instance)
	if instance == "" {
		instance = strings.TrimSpace(cfg.MastodonInstance)
	}
	instance = normalizeInstance(instance)
	if instance == "" {
		instance = defaultHost
	}
	timeline := strings.ToLower(strings.TrimSpace(conf.Timeline))
	if timeline == "" {
		timeline = "trends"
	}
	switch timeline {
	case "trends", "local", "public":
	default:
		return nil, fmt.Errorf("mastodon config: unsupported timeline %q", timeline)
	}
	limit := conf.Limit
	if limit <= 0 || limit > 40 {
		limit = 20
	}
	return &Connector{
		instance: instance, timeline: timeline, limit: limit,
		ua: cfg.UserAgent, client: source.NewHTTPClient(),
	}, nil
}

// NewWithClient is used by tests.
func NewWithClient(instance, timeline string, limit int, ua string, client source.HTTPDoer) *Connector {
	return &Connector{
		instance: strings.TrimRight(instance, "/"), timeline: timeline,
		limit: limit, ua: ua, client: client,
	}
}

func (c *Connector) ID() string { return id }

type status struct {
	ID          string `json:"id"`
	CreatedAt   string `json:"created_at"`
	Content     string `json:"content"`
	SpoilerText string `json:"spoiler_text"`
	URL         string `json:"url"`
	URI         string `json:"uri"`
	Language    string `json:"language"`
	Visibility  string `json:"visibility"`
	Sensitive   bool   `json:"sensitive"`
	Favourites  int    `json:"favourites_count"`
	Reblogs     int    `json:"reblogs_count"`
	Replies     int    `json:"replies_count"`
	Account     struct {
		Acct        string `json:"acct"`
		DisplayName string `json:"display_name"`
		URL         string `json:"url"`
	} `json:"account"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
}

// Fetch reads the configured timeline. Trending statuses are a current
// snapshot; upserts and per-minute metric buckets keep repeated runs
// idempotent.
func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	endpoint := c.instance + "/api/v1/trends/statuses?limit=" + strconv.Itoa(c.limit)
	if c.timeline == "local" {
		endpoint = c.instance + "/api/v1/timelines/public?local=true&limit=" + strconv.Itoa(c.limit)
	} else if c.timeline == "public" {
		endpoint = c.instance + "/api/v1/timelines/public?local=false&limit=" + strconv.Itoa(c.limit)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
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
	var statuses []status
	if err := json.Unmarshal(body, &statuses); err != nil {
		return result, source.NewClassified(source.ErrParser, fmt.Errorf("decode Mastodon statuses: %w", err))
	}
	for _, s := range statuses {
		if s.Sensitive || strings.TrimSpace(s.ID) == "" {
			continue
		}
		text := cleanHTML(s.Content)
		spoiler := cleanHTML(s.SpoilerText)
		title := firstLine(text, 120)
		if title == "" {
			title = truncate(spoiler, 120)
		}
		if title == "" {
			continue
		}
		summary := text
		if spoiler != "" {
			summary = "[内容警告] " + spoiler + " " + text
		}
		published := parseTime(s.CreatedAt)
		statusURL := strings.TrimSpace(s.URL)
		if statusURL == "" {
			statusURL = strings.TrimSpace(s.URI)
		}
		if statusURL == "" {
			statusURL = c.instance + "/@" + s.Account.Acct + "/" + s.ID
		}
		metrics := map[string]float64{
			"favourites": float64(s.Favourites),
			"reblogs":    float64(s.Reblogs),
			"replies":    float64(s.Replies),
		}
		var tags []string
		for _, tag := range s.Tags {
			if tag.Name != "" {
				tags = append(tags, tag.Name)
			}
		}
		result.Items = append(result.Items, source.RawItem{
			ExternalID:  "mastodon:" + instanceHost(c.instance) + ":" + s.ID,
			Title:       title,
			URL:         statusURL,
			Summary:     truncate(summary, 500),
			Language:    strings.TrimSpace(s.Language),
			PublishedAt: published,
			Metrics:     metrics,
			Metadata: map[string]any{
				"instance":     instanceHost(c.instance),
				"account_acct": s.Account.Acct,
				"account_name": s.Account.DisplayName,
				"account_url":  s.Account.URL,
				"tags":         tags,
				"visibility":   s.Visibility,
				"timeline":     c.timeline,
				"attribution":  attribution,
			},
		})
	}
	next := source.Cursor{"last_fetch_at": now.Format(time.RFC3339), "instance": instanceHost(c.instance)}
	result.NextCursor = &next
	return result, nil
}

// HealthCheck probes the instance document, which is public and lightweight.
func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.instance+"/api/v1/instance", nil)
	if err != nil {
		return source.HealthResult{Status: "parser_error", Message: err.Error()}
	}
	_, _, err = source.DoRequest(ctx, c.client, req, c.ua)
	lat := time.Since(start).Milliseconds()
	if err == nil {
		return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "Mastodon instance API reachable"}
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

func normalizeInstance(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host, "/")
}

func instanceHost(v string) string {
	u, err := url.Parse(v)
	if err != nil || u.Host == "" {
		return strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(v, "https://"), "http://"), "/")
	}
	return u.Host
}

func cleanHTML(v string) string {
	v = html.UnescapeString(v)
	v = tagRE.ReplaceAllString(v, " ")
	v = spaceRE.ReplaceAllString(v, " ")
	return strings.TrimSpace(v)
}

func firstLine(v string, n int) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if i := strings.IndexByte(v, '\n'); i >= 0 {
		v = strings.TrimSpace(v[:i])
	}
	return truncate(v, n)
}

func parseTime(v string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(v))
	if err != nil {
		t, err = time.Parse(time.RFC3339, strings.TrimSpace(v))
	}
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
