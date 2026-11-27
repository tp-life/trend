// Package zhihu implements the official Zhihu Data Open Platform hot-list
// connector. It requires an access secret and sends the timestamp header the
// official API mandates. Only hot-list titles, links and summaries are stored.
// The undocumented public web endpoint is deliberately not used.
package zhihu

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/source"
)

const (
	id          = "zhihu"
	defaultBase = "https://developer.zhihu.com/api/v1/content/hot_list"
	attribution = "Zhihu Data Open Platform"
)

// Connector reads the official hot list.
type Connector struct {
	secret   string
	endpoint string
	limit    int
	ua       string
	client   source.HTTPDoer
}

type config struct {
	Endpoint string `json:"endpoint"`
	Limit    int    `json:"limit"`
}

// New builds a connector from JSON config:
// {"endpoint":"https://developer.zhihu.com/api/v1/content/hot_list","limit":30}.
// The access secret is read from TRENRADAR_ZHIHU_ACCESS_SECRET.
func New(cfg source.Config) (source.Connector, error) {
	var conf config
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("zhihu config: %w", err)
		}
	}
	endpoint := strings.TrimSpace(conf.Endpoint)
	if endpoint == "" {
		endpoint = defaultBase
	}
	if _, err := url.ParseRequestURI(endpoint); err != nil {
		return nil, fmt.Errorf("zhihu config: invalid endpoint: %w", err)
	}
	limit := conf.Limit
	if limit <= 0 || limit > 30 {
		limit = 30
	}
	return &Connector{
		secret: strings.TrimSpace(cfg.ZhihuAccessSecret), endpoint: endpoint,
		limit: limit, ua: cfg.UserAgent, client: source.NewHTTPClient(),
	}, nil
}

// NewWithClient is used by tests.
func NewWithClient(secret, endpoint string, limit int, ua string, client source.HTTPDoer) *Connector {
	return &Connector{secret: secret, endpoint: endpoint, limit: limit, ua: ua, client: client}
}

func (c *Connector) ID() string { return id }

type hotItem struct {
	Title        string `json:"title"`
	URL          string `json:"url"`
	ThumbnailURL string `json:"thumbnail_url"`
	Summary      string `json:"summary"`
}

type response struct {
	Data struct {
		Items []hotItem `json:"items"`
	} `json:"data"`
	Items     []hotItem `json:"items"`
	Code      int       `json:"code"`
	Message   string    `json:"message"`
	ItemCount int       `json:"item_count"`
}

// Fetch reads the current official hot list.
func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	items, err := c.fetch(ctx, c.limit)
	if err != nil {
		return result, err
	}
	result.Items = items
	next := source.Cursor{"last_fetch_at": now.Format(time.RFC3339), "source": "zhihu_official"}
	result.NextCursor = &next
	return result, nil
}

func (c *Connector) fetch(ctx context.Context, limit int) ([]source.RawItem, error) {
	if c.secret == "" {
		return nil, source.NewClassified(source.ErrAuthRequired,
			errors.New("TRENRADAR_ZHIHU_ACCESS_SECRET is not configured"))
	}
	u, err := url.Parse(c.endpoint)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	q := u.Query()
	q.Set("Limit", strconv.Itoa(limit))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("X-Request-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	req.Header.Set("Content-Type", "application/json")
	body, _, err := source.DoRequest(ctx, c.client, req, c.ua)
	if err != nil {
		return nil, classify(err)
	}
	var payload response
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, source.NewClassified(source.ErrParser, fmt.Errorf("decode Zhihu hot list: %w", err))
	}
	if payload.Code != 0 {
		return nil, classifyCode(payload.Code, payload.Message)
	}
	rawItems := payload.Data.Items
	if len(rawItems) == 0 {
		rawItems = payload.Items
	}
	items := make([]source.RawItem, 0, len(rawItems))
	for i, it := range rawItems {
		title := strings.TrimSpace(it.Title)
		link := strings.TrimSpace(it.URL)
		if title == "" || link == "" {
			continue
		}
		sum := sha256.Sum256([]byte("zhihu|" + link + "|" + title))
		items = append(items, source.RawItem{
			ExternalID: "zhihu:" + hex.EncodeToString(sum[:12]),
			Title:      title,
			URL:        link,
			Summary:    truncate(strings.TrimSpace(it.Summary), 500),
			Language:   "zh",
			Metrics: map[string]float64{
				// The official hot list has no absolute heat value. Use an
				// inverse rank as the source-internal attention signal.
				"score": float64(len(rawItems) - i),
				"rank":  float64(i + 1),
			},
			Metadata: map[string]any{
				"thumbnail_url": it.ThumbnailURL,
				"rank":          i + 1,
				"attribution":   attribution,
				"api":           "official_hot_list",
			},
		})
	}
	return items, nil
}

// HealthCheck makes a one-item official API request.
func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	if c.secret == "" {
		return source.HealthResult{Status: "auth_required", Message: "TRENRADAR_ZHIHU_ACCESS_SECRET is not configured"}
	}
	_, err := c.fetch(ctx, 1)
	lat := time.Since(start).Milliseconds()
	if err == nil {
		return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "Zhihu official hot-list API reachable"}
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

func classify(err error) error {
	ce, ok := source.AsClassified(err)
	if !ok {
		return err
	}
	lower := strings.ToLower(ce.Message)
	if strings.Contains(lower, "limit") || strings.Contains(lower, "quota") {
		return &source.ClassifiedError{Kind: source.ErrRateLimited, Message: ce.Message, RetryAfter: 6 * time.Hour, Err: err}
	}
	if strings.Contains(lower, "token") || strings.Contains(lower, "auth") || strings.Contains(lower, "secret") {
		return &source.ClassifiedError{Kind: source.ErrAuthRequired, Message: ce.Message, Err: err}
	}
	return err
}

func classifyCode(code int, message string) error {
	lower := strings.ToLower(message)
	switch {
	case code == 30001 || strings.Contains(lower, "limit") || strings.Contains(lower, "quota"):
		return &source.ClassifiedError{
			Kind: source.ErrRateLimited, Message: fmt.Sprintf("zhihu API code %d: %s", code, message),
			RetryAfter: 6 * time.Hour, Err: errors.New("zhihu rate limited"),
		}
	case code == 401 || code == 403 || strings.Contains(lower, "auth") ||
		strings.Contains(lower, "token") || strings.Contains(lower, "secret"):
		return &source.ClassifiedError{
			Kind: source.ErrAuthRequired, Message: fmt.Sprintf("zhihu API code %d: %s", code, message),
			Err: errors.New("zhihu authorization failed"),
		}
	default:
		return &source.ClassifiedError{
			Kind: source.ErrParser, Message: fmt.Sprintf("zhihu API code %d: %s", code, message),
			Err: errors.New("zhihu API error"),
		}
	}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
