// Package socialtoai integrates a paid third-party trending-data provider.
// It is not an official platform API: the operator must confirm that the
// provider is authorized to redistribute the requested platform data. The
// connector calls only the provider's documented JSON API and never scrapes
// the underlying platform.
package socialtoai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/source"
)

const (
	id          = "socialtoai"
	defaultBase = "https://api.socialtoai.com/v1/trending"
	attribution = "SocialToAI (third-party trending data)"
)

// Connector reads one platform's trending board from SocialToAI.
type Connector struct {
	key      string
	platform string
	board    string
	limit    int
	maxCost  int
	endpoint string
	ua       string
	client   source.HTTPDoer
}

type config struct {
	Platform string `json:"platform"`
	Board    string `json:"board"`
	Limit    int    `json:"limit"`
	MaxCost  int    `json:"max_cost_credits"`
	Endpoint string `json:"endpoint"`
}

// New builds a connector from JSON config:
// {"platform":"weibo","board":"","limit":50,"max_cost_credits":2}.
// The API key is read from TRENDRADAR_SOCIALTOAI_API_KEY.
func New(cfg source.Config) (source.Connector, error) {
	var conf config
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("socialtoai config: %w", err)
		}
	}
	platform := strings.ToLower(strings.TrimSpace(conf.Platform))
	if platform == "" {
		return nil, fmt.Errorf("socialtoai config: platform is required")
	}
	endpoint := strings.TrimSpace(conf.Endpoint)
	if endpoint == "" {
		endpoint = defaultBase
	}
	if _, err := url.ParseRequestURI(endpoint); err != nil {
		return nil, fmt.Errorf("socialtoai config: invalid endpoint: %w", err)
	}
	limit := conf.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	maxCost := conf.MaxCost
	if maxCost < 0 || maxCost > 500 {
		maxCost = 0
	}
	return &Connector{
		key: strings.TrimSpace(cfg.SocialToAIAPIKey), platform: platform,
		board: strings.TrimSpace(conf.Board), limit: limit, maxCost: maxCost,
		endpoint: endpoint, ua: cfg.UserAgent, client: source.NewHTTPClient(),
	}, nil
}

// NewWithClient is used by tests.
func NewWithClient(key, endpoint, platform, board string, limit, maxCost int, ua string, client source.HTTPDoer) *Connector {
	return &Connector{
		key: key, endpoint: endpoint, platform: platform, board: board,
		limit: limit, maxCost: maxCost, ua: ua, client: client,
	}
}

func (c *Connector) ID() string { return id }

type trendingItem struct {
	Platform string         `json:"platform"`
	Title    string         `json:"title"`
	URL      *string        `json:"url"`
	Rank     int            `json:"rank"`
	Heat     *float64       `json:"heat"`
	Fields   map[string]any `json:"fields"`
}

type response struct {
	RequestID   string         `json:"request_id"`
	Status      string         `json:"status"`
	Platform    string         `json:"platform"`
	Items       []trendingItem `json:"items"`
	Unavailable []string       `json:"unavailable"`
	Warnings    []string       `json:"warnings"`
	Page        struct {
		HasMore bool `json:"has_more"`
	} `json:"page"`
	CostCredits int `json:"cost_credits"`
}

// Fetch reads the configured provider board.
func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	items, err := c.fetch(ctx)
	if err != nil {
		return result, err
	}
	result.Items = items
	next := source.Cursor{
		"last_fetch_at": now.Format(time.RFC3339),
		"provider":      "socialtoai",
		"platform":      c.platform,
	}
	result.NextCursor = &next
	return result, nil
}

func (c *Connector) fetch(ctx context.Context) ([]source.RawItem, error) {
	if c.key == "" {
		return nil, source.NewClassified(source.ErrAuthRequired,
			errors.New("TRENDRADAR_SOCIALTOAI_API_KEY is not configured"))
	}
	body := map[string]any{
		"platform": c.platform,
		"limit":    c.limit,
	}
	if c.board != "" {
		body["board"] = c.board
	}
	if c.maxCost > 0 {
		body["max_cost_credits"] = c.maxCost
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	// Retries inside the same minute should replay the original charge.
	req.Header.Set("Idempotency-Key", fmt.Sprintf("trendradar-%s-%d", c.platform, time.Now().Unix()/60))
	respBody, _, err := source.DoRequest(ctx, c.client, req, c.ua)
	if err != nil {
		return nil, classify(err)
	}
	var payload response
	if err := json.Unmarshal(respBody, &payload); err != nil {
		return nil, source.NewClassified(source.ErrParser, fmt.Errorf("decode SocialToAI response: %w", err))
	}
	items := make([]source.RawItem, 0, len(payload.Items))
	for i, it := range payload.Items {
		title := strings.TrimSpace(it.Title)
		if title == "" {
			continue
		}
		rank := it.Rank
		if rank <= 0 {
			rank = i + 1
		}
		link := ""
		if it.URL != nil {
			link = strings.TrimSpace(*it.URL)
		}
		if link == "" {
			link = searchURL(c.platform, title)
		}
		score := float64(len(payload.Items) - i)
		if it.Heat != nil && *it.Heat > 0 {
			score = *it.Heat
		}
		sum := sha256.Sum256([]byte("socialtoai|" + c.platform + "|" + title))
		items = append(items, source.RawItem{
			ExternalID: "socialtoai:" + hex.EncodeToString(sum[:12]),
			Title:      title,
			URL:        link,
			Summary:    fmt.Sprintf("%s 热搜：%s（排名 %d）", platformName(c.platform), title, rank),
			Language:   "zh",
			Metrics: map[string]float64{
				"score": score,
				"rank":  float64(rank),
			},
			Metadata: map[string]any{
				"provider":    "socialtoai",
				"platform":    c.platform,
				"rank":        rank,
				"heat":        it.Heat,
				"fields":      it.Fields,
				"attribution": attribution,
			},
		})
	}
	if len(items) == 0 {
		return nil, source.NewClassified(source.ErrUnavailable,
			fmt.Errorf("SocialToAI returned no items for %s (status: %s; unavailable: %s; warnings: %s)",
				c.platform, payload.Status, strings.Join(payload.Unavailable, ", "),
				strings.Join(payload.Warnings, "; ")))
	}
	return items, nil
}

// HealthCheck makes a minimal paid request; callers should prefer to use the
// source health recorded by normal collection runs.
func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	_, err := c.fetch(ctx)
	lat := time.Since(start).Milliseconds()
	if err == nil {
		return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "SocialToAI API reachable"}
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
	case source.ErrUnavailable:
		status = "delayed"
	}
	return source.HealthResult{Status: status, LatencyMS: lat, Message: err.Error()}
}

func classify(err error) error {
	ce, ok := source.AsClassified(err)
	if !ok {
		return err
	}
	lower := strings.ToLower(ce.Message)
	switch {
	case strings.Contains(lower, "credit") || strings.Contains(lower, "balance") ||
		strings.Contains(lower, "insufficient") || strings.Contains(lower, "quota"):
		return &source.ClassifiedError{Kind: source.ErrAuthRequired, Message: ce.Message, Err: err}
	case strings.Contains(lower, "rate") || strings.Contains(lower, "limit"):
		return &source.ClassifiedError{Kind: source.ErrRateLimited, Message: ce.Message, RetryAfter: 15 * time.Minute, Err: err}
	}
	return err
}

func platformName(p string) string {
	switch p {
	case "weibo":
		return "微博"
	case "zhihu":
		return "知乎"
	case "douyin":
		return "抖音"
	case "xiaohongshu":
		return "小红书"
	default:
		return p
	}
}

func searchURL(platform, title string) string {
	q := url.QueryEscape(title)
	switch platform {
	case "weibo":
		return "https://s.weibo.com/weibo?q=" + q
	case "zhihu":
		return "https://www.zhihu.com/search?type=content&q=" + q
	case "douyin":
		return "https://www.douyin.com/search/" + q
	case "xiaohongshu":
		return "https://www.xiaohongshu.com/search_result?keyword=" + q
	default:
		return ""
	}
}
