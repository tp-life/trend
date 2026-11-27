// Package hackernews implements a connector for the official Hacker News
// Firebase API. It fetches story IDs from the configured lists and then the
// item details, with bounded concurrency and no high-frequency polling.
package hackernews

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tping/trendradar/internal/source"
)

const (
	id            = "hackernews"
	apiBase       = "https://hacker-news.firebaseio.com/v0"
	maxConcurrent = 6
)

var tagRE = regexp.MustCompile(`<[^>]+>`)
var spaceRE = regexp.MustCompile(`\s+`)

// Connector talks to the Hacker News Firebase API.
type Connector struct {
	lists  []string
	limit  int
	ua     string
	client source.HTTPDoer
	base   string
}

// New creates the connector from JSON config {"lists":[...],"limit":30}.
func New(cfg source.Config) (source.Connector, error) {
	var conf struct {
		Lists []string `json:"lists"`
		Limit int      `json:"limit"`
	}
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("hackernews config: %w", err)
		}
	}
	if len(conf.Lists) == 0 {
		conf.Lists = []string{"topstories", "newstories"}
	}
	allowed := map[string]bool{"topstories": true, "newstories": true, "beststories": true, "askstories": true, "showstories": true}
	lists := make([]string, 0, len(conf.Lists))
	for _, l := range conf.Lists {
		if allowed[l] {
			lists = append(lists, l)
		}
	}
	if len(lists) == 0 {
		lists = []string{"topstories"}
	}
	limit := conf.Limit
	if limit <= 0 {
		limit = cfg.HackerNewsLimit
	}
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	return &Connector{lists: lists, limit: limit, ua: cfg.UserAgent, client: source.NewHTTPClient(), base: apiBase}, nil
}

// NewWithClient is used by tests.
func NewWithClient(lists []string, limit int, ua string, client source.HTTPDoer) *Connector {
	return &Connector{lists: lists, limit: limit, ua: ua, client: client, base: apiBase}
}

func (c *Connector) ID() string { return id }

type hnItem struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	By          string `json:"by"`
	Time        int64  `json:"time"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Text        string `json:"text"`
	Score       int    `json:"score"`
	Descendants int    `json:"descendants"`
	Dead        bool   `json:"dead"`
	Deleted     bool   `json:"deleted"`
}

func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	idSet := map[int64]bool{}
	var listIDs []int64
	var firstErr error
	for _, list := range c.lists {
		ids, err := c.fetchList(ctx, list)
		result.RequestCount++
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s: %v", list, err))
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if len(ids) > c.limit {
			ids = ids[:c.limit]
		}
		for _, n := range ids {
			if !idSet[n] {
				idSet[n] = true
				listIDs = append(listIDs, n)
			}
		}
	}

	type fetchOut struct {
		item *hnItem
		err  error
	}
	out := make(chan fetchOut, len(listIDs))
	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for _, itemID := range listIDs {
		itemID := itemID
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				out <- fetchOut{err: ctx.Err()}
				return
			}
			defer func() { <-sem }()
			it, err := c.fetchItem(ctx, itemID)
			out <- fetchOut{item: it, err: err}
		}()
	}
	wg.Wait()
	close(out)

	var itemErr error
	for r := range out {
		result.RequestCount++
		if r.err != nil {
			result.Warnings = append(result.Warnings, r.err.Error())
			if itemErr == nil {
				itemErr = r.err
			}
			continue
		}
		if r.item == nil {
			continue
		}
		raw, ok := toRawItem(*r.item, now)
		if ok {
			result.Items = append(result.Items, raw)
		}
	}
	next := source.Cursor{"last_run_at": now.Format(time.RFC3339)}
	result.NextCursor = &next
	if len(result.Items) == 0 {
		if firstErr != nil {
			return result, firstErr
		}
		if itemErr != nil {
			return result, itemErr
		}
	}
	return result, nil
}

func (c *Connector) fetchList(ctx context.Context, list string) ([]int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/"+list+".json", nil)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	var ids []int64
	if _, err := source.DoJSON(ctx, c.client, req, c.ua, &ids); err != nil {
		return nil, err
	}
	return ids, nil
}

func (c *Connector) fetchItem(ctx context.Context, itemID int64) (*hnItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/item/"+strconv.FormatInt(itemID, 10)+".json", nil)
	if err != nil {
		return nil, source.NewClassified(source.ErrInvalidConfig, err)
	}
	var item hnItem
	if _, err := source.DoJSON(ctx, c.client, req, c.ua, &item); err != nil {
		return nil, fmt.Errorf("item %d: %w", itemID, err)
	}
	if item.ID == 0 {
		return nil, nil
	}
	return &item, nil
}

func toRawItem(it hnItem, now time.Time) (source.RawItem, bool) {
	if it.Dead || it.Deleted {
		return source.RawItem{}, false
	}
	switch it.Type {
	case "story", "poll", "job":
	case "":
		if it.Title == "" {
			return source.RawItem{}, false
		}
	default:
		return source.RawItem{}, false
	}
	title := strings.TrimSpace(it.Title)
	if title == "" {
		return source.RawItem{}, false
	}
	url := strings.TrimSpace(it.URL)
	if url == "" {
		url = "https://news.ycombinator.com/item?id=" + strconv.FormatInt(it.ID, 10)
	}
	published := time.Unix(it.Time, 0).UTC()
	if it.Time == 0 {
		published = now
	}
	summary := cleanText(it.Text)
	if len([]rune(summary)) > 500 {
		summary = string([]rune(summary)[:500]) + "…"
	}
	return source.RawItem{
		ExternalID:  strconv.FormatInt(it.ID, 10),
		Title:       title,
		URL:         url,
		Summary:     summary,
		Language:    "en",
		PublishedAt: &published,
		Metrics: map[string]float64{
			"score":    float64(it.Score),
			"comments": float64(it.Descendants),
		},
		Metadata: map[string]any{
			"author": it.By,
			"type":   it.Type,
		},
	}, true
}

func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/maxitem.json", nil)
	if err != nil {
		return source.HealthResult{Status: "parser_error", Message: err.Error()}
	}
	var maxItem int64
	_, err = source.DoJSON(ctx, c.client, req, c.ua, &maxItem)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		kind := source.KindOf(err)
		return source.HealthResult{Status: healthStatus(kind), LatencyMS: lat, Message: err.Error()}
	}
	return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "Firebase API reachable"}
}

func healthStatus(kind source.ErrorKind) string {
	switch kind {
	case source.ErrRateLimited:
		return "rate_limited"
	case source.ErrAuthRequired:
		return "auth_required"
	case source.ErrParser:
		return "parser_error"
	case source.ErrTimeout, source.ErrUnavailable:
		return "delayed"
	default:
		return "delayed"
	}
}

func cleanText(v string) string {
	v = html.UnescapeString(v)
	v = tagRE.ReplaceAllString(v, " ")
	v = spaceRE.ReplaceAllString(v, " ")
	return strings.TrimSpace(v)
}
