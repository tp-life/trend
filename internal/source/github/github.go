// Package github implements a connector for the GitHub REST search API. It
// reads public repository metadata only. Authentication is optional but
// strongly recommended; the anonymous search quota is very small.
package github

import (
	"context"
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
	id      = "github"
	apiBase = "https://api.github.com"
)

// Connector fetches repositories matching an operator-configured query.
type Connector struct {
	query   string
	sort    string
	perPage int
	token   string
	ua      string
	client  source.HTTPDoer
	base    string
}

// New creates the connector from JSON config:
// {"query":"stars:>100","sort":"stars","per_page":20}.
// When query is empty or the legacy default, Fetch dynamically queries
// repositories created within the last 30 days with >=100 stars sorted by
// stars so results reflect genuinely trending new projects rather than old
// repos that happened to receive a minor commit.
func New(cfg source.Config) (source.Connector, error) {
	var conf struct {
		Query   string `json:"query"`
		Sort    string `json:"sort"`
		PerPage int    `json:"per_page"`
	}
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("github config: %w", err)
		}
	}
	q := strings.TrimSpace(conf.Query)
	sortBy := strings.TrimSpace(conf.Sort)
	if q == "" || q == "stars:>50 pushed:>2026-01-01" {
		q = ""
		if sortBy == "" {
			sortBy = "stars"
		}
	}
	if sortBy == "" {
		sortBy = "stars"
	}
	if conf.PerPage <= 0 || conf.PerPage > 50 {
		conf.PerPage = 20
	}
	return &Connector{
		query:   q,
		sort:    sortBy,
		perPage: conf.PerPage,
		token:   cfg.GitHubToken,
		ua:      cfg.UserAgent,
		client:  source.NewHTTPClient(),
		base:    apiBase,
	}, nil
}

// NewWithClient is used by tests.
func NewWithClient(query string, perPage int, token, ua string, client source.HTTPDoer) *Connector {
	return &Connector{query: query, sort: "stars", perPage: perPage, token: token, ua: ua, client: client, base: apiBase}
}

func (c *Connector) ID() string { return id }

type searchResponse struct {
	TotalCount        int    `json:"total_count"`
	IncompleteResults bool   `json:"incomplete_results"`
	Items             []repo `json:"items"`
}

type repo struct {
	ID              int64    `json:"id"`
	FullName        string   `json:"full_name"`
	HTMLURL         string   `json:"html_url"`
	Description     string   `json:"description"`
	Language        string   `json:"language"`
	CreatedAt       string   `json:"created_at"`
	PushedAt        string   `json:"pushed_at"`
	UpdatedAt       string   `json:"updated_at"`
	StargazersCount int      `json:"stargazers_count"`
	ForksCount      int      `json:"forks_count"`
	OpenIssuesCount int      `json:"open_issues_count"`
	Topics          []string `json:"topics"`
	Owner           struct {
		Login string `json:"login"`
	} `json:"owner"`
	License *struct {
		SPDXID string `json:"spdx_id"`
	} `json:"license"`
}

func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now}
	effectiveQuery := c.query
	if effectiveQuery == "" {
		since := now.AddDate(0, 0, -30).Format("2006-01-02")
		effectiveQuery = "stars:>100 created:>" + since
	}
	sortBy := c.sort
	if sortBy == "" {
		sortBy = "stars"
	}
	q := url.Values{}
	q.Set("q", effectiveQuery)
	q.Set("sort", sortBy)
	q.Set("order", "desc")
	q.Set("per_page", strconv.Itoa(c.perPage))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/search/repositories?"+q.Encode(), nil)
	if err != nil {
		return result, source.NewClassified(source.ErrInvalidConfig, err)
	}
	c.setHeaders(req)
	var resp searchResponse
	httpResp, err := source.DoJSON(ctx, c.client, req, c.ua, &resp)
	result.RequestCount = 1
	if httpResp != nil {
		result.RateLimitRemaining = source.RateLimitRemaining(httpResp.Header)
	}
	if err != nil {
		return result, c.classify(httpResp, err)
	}
	if resp.IncompleteResults {
		result.Warnings = append(result.Warnings, "GitHub reported incomplete results")
	}
	for _, r := range resp.Items {
		if r.ID == 0 || r.FullName == "" {
			continue
		}
		summary := strings.TrimSpace(r.Description)
		if len(r.Topics) > 0 {
			if summary != "" {
				summary += " "
			}
			summary += "[" + strings.Join(r.Topics, ", ") + "]"
		}
		url := r.HTMLURL
		if url == "" {
			url = "https://github.com/" + r.FullName
		}
		published := parseGitHubTime(firstNonEmpty(r.PushedAt, r.UpdatedAt, r.CreatedAt))
		metrics := map[string]float64{
			"stars":       float64(r.StargazersCount),
			"forks":       float64(r.ForksCount),
			"open_issues": float64(r.OpenIssuesCount),
		}
		meta := map[string]any{
			"owner":      r.Owner.Login,
			"topics":     r.Topics,
			"query":      effectiveQuery,
			"created_at": r.CreatedAt,
		}
		if r.License != nil {
			meta["license"] = r.License.SPDXID
		}
		if r.Language != "" {
			meta["primary_language"] = r.Language
		}
		title := r.FullName
		if summary != "" {
			title = r.FullName + " — " + truncate(summary, 120)
		}
		result.Items = append(result.Items, source.RawItem{
			ExternalID:  "github:" + strconv.FormatInt(r.ID, 10),
			Title:       title,
			URL:         url,
			Summary:     summary,
			PublishedAt: published,
			Metrics:     metrics,
			Metadata:    meta,
		})
	}
	next := source.Cursor{"last_run_at": now.Format(time.RFC3339), "query": effectiveQuery}
	result.NextCursor = &next
	return result, nil
}

func (c *Connector) setHeaders(req *http.Request) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
}

func (c *Connector) classify(resp *http.Response, err error) error {
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		return err
	}
	remaining := 0
	if r := source.RateLimitRemaining(resp.Header); r != nil {
		remaining = *r
	}
	resetIn := rateLimitReset(resp)
	if remaining == 0 {
		return &source.ClassifiedError{
			Kind: source.ErrRateLimited, Message: "GitHub rate limit exhausted",
			RetryAfter: resetIn, Err: err,
		}
	}
	return err
}

func rateLimitReset(resp *http.Response) time.Duration {
	if resp == nil {
		return time.Minute
	}
	if v := resp.Header.Get("X-RateLimit-Reset"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			if d := time.Until(time.Unix(n, 0)); d > 0 {
				return d
			}
		}
	}
	return time.Minute
}

func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/rate_limit", nil)
	if err != nil {
		return source.HealthResult{Status: "parser_error", Message: err.Error()}
	}
	c.setHeaders(req)
	var out struct {
		Resources map[string]struct {
			Limit     int   `json:"limit"`
			Remaining int   `json:"remaining"`
			Reset     int64 `json:"reset"`
		} `json:"resources"`
	}
	_, err = source.DoJSON(ctx, c.client, req, c.ua, &out)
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
	search := out.Resources["search"]
	remaining := search.Remaining
	return source.HealthResult{
		Status:             "healthy",
		LatencyMS:          lat,
		Message:            fmt.Sprintf("search quota remaining: %d/%d", search.Remaining, search.Limit),
		RateLimitRemaining: &remaining,
	}
}

func parseGitHubTime(v string) *time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02"} {
		if t, err := time.Parse(layout, v); err == nil {
			u := t.UTC()
			return &u
		}
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
