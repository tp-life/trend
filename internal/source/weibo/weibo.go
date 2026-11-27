// Package weibo implements the official Weibo commercial hot-word API
// (C/2/search/hot_word/biz). The official endpoint requires an OAuth access
// token with commercial hot-word permission. The undocumented weibo.com AJAX
// endpoint and browser scraping are deliberately not used.
package weibo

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
	id          = "weibo"
	defaultBase = "https://api.weibo.com/2/search/hot_word/biz.json"
	attribution = "Weibo Open Platform"
)

// Connector reads the official Weibo hot-word list.
type Connector struct {
	token    string
	endpoint string
	count    int
	ua       string
	client   source.HTTPDoer
}

type config struct {
	Endpoint string `json:"endpoint"`
	Count    int    `json:"count"`
}

// New builds a connector from JSON config:
// {"endpoint":"https://api.weibo.com/2/search/hot_word/biz.json","count":50}.
// The access token is read from TRENDRADAR_WEIBO_ACCESS_TOKEN.
func New(cfg source.Config) (source.Connector, error) {
	var conf config
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("weibo config: %w", err)
		}
	}
	endpoint := strings.TrimSpace(conf.Endpoint)
	if endpoint == "" {
		endpoint = defaultBase
	}
	if _, err := url.ParseRequestURI(endpoint); err != nil {
		return nil, fmt.Errorf("weibo config: invalid endpoint: %w", err)
	}
	count := conf.Count
	if count <= 0 || count > 50 {
		count = 50
	}
	return &Connector{
		token: strings.TrimSpace(cfg.WeiboAccessToken), endpoint: endpoint,
		count: count, ua: cfg.UserAgent, client: source.NewHTTPClient(),
	}, nil
}

// NewWithClient is used by tests.
func NewWithClient(token, endpoint string, count int, ua string, client source.HTTPDoer) *Connector {
	return &Connector{token: token, endpoint: endpoint, count: count, ua: ua, client: client}
}

func (c *Connector) ID() string { return id }

type hotWord struct {
	ID      int     `json:"id"`
	Word    string  `json:"word"`
	Num     float64 `json:"num"`
	Flag    int     `json:"flag"`
	AppLink string  `json:"app_link"`
	H5Link  string  `json:"h5_link"`
}

type response struct {
	Data      []hotWord `json:"data"`
	Error     string    `json:"error"`
	ErrorCode int       `json:"error_code"`
}

// Fetch reads the current official hot-word list.
func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	items, err := c.fetch(ctx, c.count)
	if err != nil {
		return result, err
	}
	result.Items = items
	next := source.Cursor{"last_fetch_at": now.Format(time.RFC3339), "source": "weibo_official_hotword"}
	result.NextCursor = &next
	return result, nil
}

func (c *Connector) fetch(ctx context.Context, count int) ([]source.RawItem, error) {
	if c.token == "" {
		return nil, source.NewClassified(source.ErrAuthRequired,
			errors.New("TRENRADAR_WEIBO_ACCESS_TOKEN is not configured"))
	}
	u, err := url.Parse(c.endpoint)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	q := u.Query()
	q.Set("access_token", c.token)
	q.Set("count", strconv.Itoa(count))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	body, _, err := source.DoRequest(ctx, c.client, req, c.ua)
	if err != nil {
		return nil, classify(err)
	}
	var payload response
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, source.NewClassified(source.ErrParser, fmt.Errorf("decode Weibo hot words: %w", err))
	}
	if payload.ErrorCode != 0 || payload.Error != "" {
		return nil, classifyCode(payload.ErrorCode, payload.Error)
	}
	items := make([]source.RawItem, 0, len(payload.Data))
	for i, hw := range payload.Data {
		word := strings.TrimSpace(hw.Word)
		if word == "" {
			continue
		}
		sum := sha256.Sum256([]byte("weibo|" + word))
		link := strings.TrimSpace(hw.H5Link)
		if !strings.HasPrefix(link, "http") {
			link = "https://s.weibo.com/weibo?q=" + url.QueryEscape("#"+word+"#")
		}
		items = append(items, source.RawItem{
			ExternalID: "weibo:" + hex.EncodeToString(sum[:12]),
			Title:      word,
			URL:        link,
			Summary:    fmt.Sprintf("微博热搜：%s（热度 %s）", word, formatHeat(hw.Num)),
			Language:   "zh",
			Metrics: map[string]float64{
				"score": hw.Num,
				"rank":  float64(i + 1),
			},
			Metadata: map[string]any{
				"rank":        i + 1,
				"flag":        hw.Flag,
				"pinned":      hw.ID == 0,
				"app_link":    hw.AppLink,
				"attribution": attribution,
				"api":         "official_hot_word_biz",
			},
		})
	}
	return items, nil
}

// HealthCheck makes a one-item official API request.
func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	if c.token == "" {
		return source.HealthResult{Status: "auth_required", Message: "TRENRADAR_WEIBO_ACCESS_TOKEN is not configured"}
	}
	_, err := c.fetch(ctx, 1)
	lat := time.Since(start).Milliseconds()
	if err == nil {
		return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "Weibo official hot-word API reachable"}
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
	if strings.Contains(lower, "limit") || strings.Contains(lower, "frequency") {
		return &source.ClassifiedError{Kind: source.ErrRateLimited, Message: ce.Message, RetryAfter: 15 * time.Minute, Err: err}
	}
	if strings.Contains(lower, "token") || strings.Contains(lower, "expired") ||
		strings.Contains(lower, "auth") || strings.Contains(lower, "permission") {
		return &source.ClassifiedError{Kind: source.ErrAuthRequired, Message: ce.Message, Err: err}
	}
	return err
}

func classifyCode(code int, message string) error {
	lower := strings.ToLower(message)
	switch {
	case code == 10022 || code == 10023 || code == 10024 || strings.Contains(lower, "limit"):
		return &source.ClassifiedError{
			Kind: source.ErrRateLimited, Message: fmt.Sprintf("weibo API code %d: %s", code, message),
			RetryAfter: 15 * time.Minute, Err: errors.New("weibo rate limited"),
		}
	case code == 21314 || code == 21315 || code == 21316 || code == 21317 ||
		code == 21327 || code == 21332 || code == 21400 || code == 401 || code == 403 ||
		strings.Contains(lower, "token") || strings.Contains(lower, "permission") || strings.Contains(lower, "auth"):
		return &source.ClassifiedError{
			Kind: source.ErrAuthRequired, Message: fmt.Sprintf("weibo API code %d: %s", code, message),
			Err: errors.New("weibo authorization failed"),
		}
	default:
		return &source.ClassifiedError{
			Kind: source.ErrParser, Message: fmt.Sprintf("weibo API code %d: %s", code, message),
			Err: errors.New("weibo API error"),
		}
	}
}

func formatHeat(v float64) string {
	return strconv.FormatFloat(v, 'f', 0, 64)
}
