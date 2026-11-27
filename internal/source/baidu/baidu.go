// Package baidu reads the public Baidu hot-search board. It uses the same
// public JSON board endpoint as top.baidu.com, without login, cookies,
// signatures or anti-bot bypass. Baidu publishes no formal public API for this
// board, so the source must be reviewed by the operator before enabling.
package baidu

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/source"
)

const (
	id          = "baidu_hot"
	defaultBase = "https://top.baidu.com/api/board"
	attribution = "Baidu Hot Search public board"
)

// Connector reads the public realtime board.
type Connector struct {
	endpoint string
	platform string
	tab      string
	limit    int
	ua       string
	client   source.HTTPDoer
}

type config struct {
	Endpoint string `json:"endpoint"`
	Platform string `json:"platform"`
	Tab      string `json:"tab"`
	Limit    int    `json:"limit"`
}

// New builds a connector from JSON config:
// {"endpoint":"https://top.baidu.com/api/board","platform":"wise","tab":"realtime","limit":50}.
func New(cfg source.Config) (source.Connector, error) {
	var conf config
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("baidu config: %w", err)
		}
	}
	endpoint := strings.TrimSpace(conf.Endpoint)
	if endpoint == "" {
		endpoint = defaultBase
	}
	if _, err := url.ParseRequestURI(endpoint); err != nil {
		return nil, fmt.Errorf("baidu config: invalid endpoint: %w", err)
	}
	platform := strings.TrimSpace(conf.Platform)
	if platform == "" {
		platform = "wise"
	}
	tab := strings.TrimSpace(conf.Tab)
	if tab == "" {
		tab = "realtime"
	}
	limit := conf.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	return &Connector{
		endpoint: endpoint, platform: platform, tab: tab, limit: limit,
		ua: cfg.UserAgent, client: source.NewHTTPClient(),
	}, nil
}

// NewWithClient is used by tests.
func NewWithClient(endpoint, platform, tab string, limit int, ua string, client source.HTTPDoer) *Connector {
	return &Connector{endpoint: endpoint, platform: platform, tab: tab, limit: limit, ua: ua, client: client}
}

func (c *Connector) ID() string { return id }

type boardItem struct {
	Word     string   `json:"word"`
	Title    string   `json:"title"`
	URL      string   `json:"url"`
	Index    int      `json:"index"`
	IsTop    bool     `json:"isTop"`
	HotTag   string   `json:"hotTag"`
	Desc     []string `json:"desc"`
	HotScore struct {
		Value string `json:"value"`
		Desc  string `json:"desc"`
	} `json:"hotScore"`
}

type response struct {
	Success bool            `json:"success"`
	Error   json.RawMessage `json:"error"`
	Data    struct {
		Cards []struct {
			Content []struct {
				Content []boardItem `json:"content"`
			} `json:"content"`
		} `json:"cards"`
	} `json:"data"`
}

// Fetch reads the current public board.
func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	items, err := c.fetch(ctx)
	if err != nil {
		return result, err
	}
	result.Items = items
	next := source.Cursor{"last_fetch_at": now.Format(time.RFC3339), "source": "baidu_public_board"}
	result.NextCursor = &next
	return result, nil
}

func (c *Connector) fetch(ctx context.Context) ([]source.RawItem, error) {
	u, err := url.Parse(c.endpoint)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	q := u.Query()
	q.Set("platform", c.platform)
	q.Set("tab", c.tab)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	body, _, err := source.DoRequest(ctx, c.client, req, c.ua)
	if err != nil {
		return nil, err
	}
	var payload response
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, source.NewClassified(source.ErrParser, fmt.Errorf("decode Baidu board: %w", err))
	}
	if !payload.Success {
		return nil, source.NewClassified(source.ErrUnavailable,
			fmt.Errorf("baidu board returned unsuccessful response: %s", truncate(string(payload.Error), 200)))
	}
	var raw []boardItem
	for _, card := range payload.Data.Cards {
		for _, content := range card.Content {
			raw = append(raw, content.Content...)
		}
	}
	if len(raw) == 0 {
		return nil, source.NewClassified(source.ErrUnavailable, fmt.Errorf("baidu board returned no items"))
	}
	seen := map[string]bool{}
	items := make([]source.RawItem, 0, minInt(len(raw), c.limit))
	for i, it := range raw {
		if len(items) >= c.limit {
			break
		}
		word := strings.TrimSpace(it.Word)
		if word == "" {
			word = strings.TrimSpace(it.Title)
		}
		if word == "" || seen[word] {
			continue
		}
		seen[word] = true
		link := strings.TrimSpace(it.URL)
		if link == "" {
			link = "https://www.baidu.com/s?wd=" + url.QueryEscape(word)
		}
		rank := it.Index
		if rank <= 0 {
			rank = i + 1
		}
		score := 0.0
		if v, err := strconv.ParseFloat(strings.TrimSpace(it.HotScore.Value), 64); err == nil {
			score = v
		}
		if score <= 0 {
			// The wise board does not expose an absolute heat value; use an
			// inverse rank as a source-internal attention signal.
			score = float64(len(raw) - i)
		}
		summary := fmt.Sprintf("百度热搜：%s（排名 %d）", word, rank)
		if len(it.Desc) > 0 {
			summary += "；" + strings.Join(it.Desc, " ")
		}
		sum := sha256.Sum256([]byte("baidu|" + word))
		items = append(items, source.RawItem{
			ExternalID: "baidu:" + hex.EncodeToString(sum[:12]),
			Title:      word,
			URL:        link,
			Summary:    truncate(summary, 500),
			Language:   "zh",
			Metrics: map[string]float64{
				"score": score,
				"rank":  float64(rank),
			},
			Metadata: map[string]any{
				"rank":        rank,
				"pinned":      it.IsTop,
				"hot_tag":     it.HotTag,
				"tab":         c.tab,
				"platform":    c.platform,
				"attribution": attribution,
			},
		})
	}
	return items, nil
}

// HealthCheck requests the board and confirms that it contains items.
func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	_, err := c.fetch(ctx)
	lat := time.Since(start).Milliseconds()
	if err == nil {
		return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "Baidu public board reachable"}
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

func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
