// Package youtube implements the official YouTube Data API v3 connector for
// the most-popular video chart. It stores video metadata and public counters
// only; descriptions are truncated and no media is downloaded.
package youtube

import (
	"context"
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
	id          = "youtube"
	defaultBase = "https://www.googleapis.com/youtube/v3"
	attribution = "YouTube Data API v3"
)

// Connector reads videos.list?chart=mostPopular for one region.
type Connector struct {
	key    string
	region string
	max    int
	ua     string
	base   string
	client source.HTTPDoer
}

type config struct {
	Region  string `json:"region"`
	Max     int    `json:"maxresults"`
	BaseURL string `json:"base_url"`
}

// New builds a connector from JSON config: {"region":"HK","maxresults":25}.
// The API key is read from the environment, never from the database config.
func New(cfg source.Config) (source.Connector, error) {
	var conf config
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("youtube config: %w", err)
		}
	}
	region := strings.ToUpper(strings.TrimSpace(conf.Region))
	if region == "" {
		region = "HK"
	}
	if len(region) != 2 {
		return nil, fmt.Errorf("youtube config: region must be a two-letter code")
	}
	maxResults := conf.Max
	if maxResults <= 0 || maxResults > 50 {
		maxResults = 25
	}
	base := strings.TrimRight(strings.TrimSpace(conf.BaseURL), "/")
	if base == "" {
		base = defaultBase
	}
	return &Connector{
		key: strings.TrimSpace(cfg.YouTubeAPIKey), region: region,
		max: maxResults, ua: cfg.UserAgent, base: base,
		client: source.NewHTTPClient(),
	}, nil
}

// NewWithClient is used by tests.
func NewWithClient(key, region string, maxResults int, ua, base string, client source.HTTPDoer) *Connector {
	return &Connector{
		key: key, region: region, max: maxResults, ua: ua,
		base: strings.TrimRight(base, "/"), client: client,
	}
}

func (c *Connector) ID() string { return id }

type videosResponse struct {
	Items []video   `json:"items"`
	Error *apiError `json:"error"`
}

type apiError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Errors  []struct {
		Reason string `json:"reason"`
	} `json:"errors"`
}

type video struct {
	ID      string `json:"id"`
	Snippet struct {
		PublishedAt          string   `json:"publishedAt"`
		Title                string   `json:"title"`
		Description          string   `json:"description"`
		ChannelID            string   `json:"channelId"`
		ChannelTitle         string   `json:"channelTitle"`
		Tags                 []string `json:"tags"`
		CategoryID           string   `json:"categoryId"`
		DefaultLanguage      string   `json:"defaultLanguage"`
		DefaultAudioLanguage string   `json:"defaultAudioLanguage"`
		LiveBroadcastContent string   `json:"liveBroadcastContent"`
	} `json:"snippet"`
	Statistics struct {
		ViewCount    string `json:"viewCount"`
		LikeCount    string `json:"likeCount"`
		CommentCount string `json:"commentCount"`
	} `json:"statistics"`
}

// Fetch retrieves the current most-popular chart. The chart is a point-in-time
// ranking, so the connector re-reads it on every run and relies on the item
// upsert/metrics uniqueness to remain idempotent.
func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	if c.key == "" {
		return result, source.NewClassified(source.ErrAuthRequired,
			errors.New("TRENRADAR_YOUTUBE_API_KEY is not configured"))
	}
	q := url.Values{}
	q.Set("part", "snippet,statistics")
	q.Set("chart", "mostPopular")
	q.Set("regionCode", c.region)
	q.Set("maxResults", strconv.Itoa(c.max))
	q.Set("key", c.key)
	endpoint := source.PageURL(c.base+"/videos", q)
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
		return result, classifyGoogle(err)
	}
	var payload videosResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return result, source.NewClassified(source.ErrParser, fmt.Errorf("decode YouTube response: %w", err))
	}
	if payload.Error != nil {
		return result, classifyGoogle(&source.ClassifiedError{
			Kind: source.ErrNetwork, Message: payload.Error.Message,
			Err: fmt.Errorf("youtube API error %d", payload.Error.Code),
		})
	}
	for _, v := range payload.Items {
		id := strings.TrimSpace(v.ID)
		title := strings.TrimSpace(html.UnescapeString(v.Snippet.Title))
		if id == "" || title == "" {
			continue
		}
		published := parseTime(v.Snippet.PublishedAt)
		summary := strings.Join(strings.Fields(html.UnescapeString(v.Snippet.Description)), " ")
		metrics := map[string]float64{}
		if n, ok := parseMetric(v.Statistics.ViewCount); ok {
			metrics["views"] = n
		}
		if n, ok := parseMetric(v.Statistics.LikeCount); ok {
			metrics["likes"] = n
		}
		if n, ok := parseMetric(v.Statistics.CommentCount); ok {
			metrics["comments"] = n
		}
		lang := strings.TrimSpace(v.Snippet.DefaultAudioLanguage)
		if lang == "" {
			lang = strings.TrimSpace(v.Snippet.DefaultLanguage)
		}
		result.Items = append(result.Items, source.RawItem{
			ExternalID:  "youtube:" + id,
			Title:       title,
			URL:         "https://www.youtube.com/watch?v=" + url.QueryEscape(id),
			Summary:     truncate(summary, 500),
			Language:    lang,
			PublishedAt: published,
			Metrics:     metrics,
			Metadata: map[string]any{
				"channel_id":             v.Snippet.ChannelID,
				"channel_title":          v.Snippet.ChannelTitle,
				"category_id":            v.Snippet.CategoryID,
				"tags":                   v.Snippet.Tags,
				"live_broadcast_content": v.Snippet.LiveBroadcastContent,
				"region":                 c.region,
				"attribution":            attribution,
			},
		})
	}
	next := source.Cursor{"last_fetch_at": now.Format(time.RFC3339), "region": c.region}
	result.NextCursor = &next
	return result, nil
}

// HealthCheck makes a one-unit videos.list request. An absent key is reported
// as auth_required rather than silently disabling the source.
func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	if c.key == "" {
		return source.HealthResult{Status: "auth_required", Message: "TRENRADAR_YOUTUBE_API_KEY is not configured"}
	}
	q := url.Values{}
	q.Set("part", "snippet")
	q.Set("chart", "mostPopular")
	q.Set("regionCode", c.region)
	q.Set("maxResults", "1")
	q.Set("key", c.key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.PageURL(c.base+"/videos", q), nil)
	if err != nil {
		return source.HealthResult{Status: "parser_error", Message: err.Error()}
	}
	_, _, err = source.DoRequest(ctx, c.client, req, c.ua)
	lat := time.Since(start).Milliseconds()
	if err == nil {
		return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "YouTube Data API reachable"}
	}
	err = classifyGoogle(err)
	status := "delayed"
	switch source.KindOf(err) {
	case source.ErrRateLimited:
		status = "rate_limited"
	case source.ErrAuthRequired:
		status = "auth_required"
	case source.ErrParser:
		status = "parser_error"
	case source.ErrInvalidConfig:
		status = "parser_error"
	}
	return source.HealthResult{Status: status, LatencyMS: lat, Message: err.Error()}
}

// classifyGoogle distinguishes quota exhaustion from an invalid key. Both
// arrive as HTTP 403, so the API error body is required.
func classifyGoogle(err error) error {
	ce, ok := source.AsClassified(err)
	if !ok {
		return err
	}
	lower := strings.ToLower(ce.Message)
	kind := ce.Kind
	retry := ce.RetryAfter
	switch {
	case strings.Contains(lower, "quotaexceeded"),
		strings.Contains(lower, "ratelimitexceeded"),
		strings.Contains(lower, "userratelimitexceeded"),
		strings.Contains(lower, "dailylimitexceeded"):
		kind = source.ErrRateLimited
		if retry < 15*time.Minute {
			retry = 15 * time.Minute
		}
	case strings.Contains(lower, "keyinvalid"),
		strings.Contains(lower, "apikeynotvalid"),
		strings.Contains(lower, "accessnotconfigured"):
		kind = source.ErrAuthRequired
	case strings.Contains(lower, "badrequest"),
		strings.Contains(lower, "invalid"):
		kind = source.ErrInvalidConfig
	}
	if kind == ce.Kind && retry == ce.RetryAfter {
		return err
	}
	return &source.ClassifiedError{Kind: kind, Message: ce.Message, RetryAfter: retry, Err: err}
}

func parseMetric(v string) (float64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseTime(v string) *time.Time {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(v))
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
