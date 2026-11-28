// Package rss implements an RSS 2.0 / Atom / RSS 1.0 connector with
// conditional GET (ETag / Last-Modified), bounded responses and per-feed
// checkpoints. One connector can serve several feeds configured by the
// operator after a terms review.
package rss

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/source"
)

const id = "rss"

var tagRE = regexp.MustCompile(`<[^>]+>`)
var spaceRE = regexp.MustCompile(`\s+`)

type feedState struct {
	ETag          string `json:"etag,omitempty"`
	LastModified  string `json:"last_modified,omitempty"`
	LastPublished string `json:"last_published_at,omitempty"`
}

type cursorDoc struct {
	Feeds map[string]feedState `json:"feeds,omitempty"`
}

// Connector fetches a set of configured RSS/Atom feeds.
type Connector struct {
	feeds  []string
	ua     string
	client source.HTTPDoer
}

// New builds a connector from JSON config: {"feeds":["https://..."]}.
func New(cfg source.Config) (source.Connector, error) {
	var conf struct {
		Feeds []string `json:"feeds"`
	}
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("rss config: %w", err)
		}
	}
	feeds := dedupe(conf.Feeds)
	if len(feeds) == 0 {
		feeds = dedupe(cfg.FallbackRSSFeeds)
	}
	return &Connector{feeds: feeds, ua: cfg.UserAgent, client: source.NewHTTPClient()}, nil
}

// NewWithClient is used by tests to inject an HTTP client.
func NewWithClient(feeds []string, ua string, client source.HTTPDoer) *Connector {
	return &Connector{feeds: feeds, ua: ua, client: client}
}

func (c *Connector) ID() string { return id }

// FeedURLs exposes the configured feed list for the sources API.
func (c *Connector) FeedURLs() []string { return append([]string(nil), c.feeds...) }

func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	if len(c.feeds) == 0 {
		return source.FetchResult{FetchedAt: now}, source.NewClassified(source.ErrInvalidConfig, errors.New("no RSS feeds configured"))
	}
	state := cursorDoc{Feeds: map[string]feedState{}}
	if len(cursor) > 0 {
		raw, _ := json.Marshal(cursor)
		_ = json.Unmarshal(raw, &state)
	}
	if state.Feeds == nil {
		state.Feeds = map[string]feedState{}
	}

	result := source.FetchResult{FetchedAt: now}
	seen := map[string]bool{}
	var firstErr error
	for _, feedURL := range c.feeds {
		if err := ctx.Err(); err != nil {
			return result, source.NewClassified(source.ErrTimeout, err)
		}
		st := state.Feeds[feedURL]
		items, next, err := c.fetchFeed(ctx, feedURL, st)
		result.RequestCount++
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s: %v", feedURL, err))
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if next != (feedState{}) {
			state.Feeds[feedURL] = next
		}
		for _, it := range items {
			key := it.ExternalID
			if key == "" {
				key = it.URL + "|" + it.Title
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			result.Items = append(result.Items, it)
		}
	}
	nextCursor := source.Cursor{}
	raw, _ := json.Marshal(state)
	_ = json.Unmarshal(raw, &nextCursor)
	result.NextCursor = &nextCursor
	if firstErr != nil && len(result.Items) == 0 {
		return result, firstErr
	}
	return result, nil
}

func (c *Connector) fetchFeed(ctx context.Context, feedURL string, st feedState) ([]source.RawItem, feedState, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, st, source.NewClassified(source.ErrInvalidConfig, err)
	}
	if c.ua != "" {
		req.Header.Set("User-Agent", c.ua)
	}
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml, */*;q=0.5")
	if st.ETag != "" {
		req.Header.Set("If-None-Match", st.ETag)
	}
	if st.LastModified != "" {
		req.Header.Set("If-Modified-Since", st.LastModified)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, st, source.NewClassified(source.ErrNetwork, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return nil, st, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		he := &source.HTTPError{StatusCode: resp.StatusCode, URL: feedURL, Body: string(body)}
		class := he.Classify()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
			class.Kind = source.ErrUnavailable
		}
		return nil, st, class
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, source.MaxBodyBytes))
	if err != nil {
		return nil, st, source.NewClassified(source.ErrNetwork, err)
	}
	items, err := ParseFeed(body, feedURL)
	if err != nil {
		return nil, st, source.NewClassified(source.ErrParser, err)
	}

	next := st
	if v := resp.Header.Get("ETag"); v != "" {
		next.ETag = v
	}
	if v := resp.Header.Get("Last-Modified"); v != "" {
		next.LastModified = v
	}
	var latest time.Time
	for _, it := range items {
		if it.PublishedAt != nil && it.PublishedAt.After(latest) {
			latest = *it.PublishedAt
		}
	}
	if !latest.IsZero() {
		next.LastPublished = latest.Format(time.RFC3339)
	}
	return items, next, nil
}

func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	if len(c.feeds) == 0 {
		return source.HealthResult{Status: "disabled", Message: "no RSS feeds configured"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.feeds[0], nil)
	if err != nil {
		return source.HealthResult{Status: "parser_error", Message: err.Error()}
	}
	if c.ua != "" {
		req.Header.Set("User-Agent", c.ua)
	}
	resp, err := c.client.Do(req)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return source.HealthResult{Status: "delayed", LatencyMS: lat, Message: err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return source.HealthResult{Status: "rate_limited", LatencyMS: lat, Message: "HTTP 429"}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return source.HealthResult{Status: "auth_required", LatencyMS: lat, Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	case resp.StatusCode >= 500:
		return source.HealthResult{Status: "delayed", LatencyMS: lat, Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	case resp.StatusCode >= 400:
		return source.HealthResult{Status: "parser_error", LatencyMS: lat, Message: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	return source.HealthResult{Status: "healthy", LatencyMS: lat, Message: "feed reachable"}
}

// ParseFeed parses RSS 2.0, RSS 1.0 (RDF) and Atom documents.
func ParseFeed(data []byte, feedURL string) ([]source.RawItem, error) {
	var doc feedDocument
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	dec.Strict = false
	dec.CharsetReader = charsetReader
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse feed %s: %w", feedURL, err)
	}
	entries := doc.entries()
	if len(entries) == 0 {
		return nil, fmt.Errorf("feed %s contains no entries", feedURL)
	}
	feedTitle := strings.TrimSpace(firstNonEmpty(doc.Channel.Title, doc.Title))
	items := make([]source.RawItem, 0, len(entries))
	total := len(entries)
	for i, e := range entries {
		title := cleanText(firstNonEmpty(e.Title, e.Description))
		if title == "" {
			continue
		}
		link := e.link()
		summary := cleanSummaryBoilerplate(cleanText(firstNonEmpty(e.Description, e.Summary, e.ContentRaw, e.Content)))
		content := cleanSummaryBoilerplate(cleanText(firstNonEmpty(e.Content, e.ContentRaw)))
		pub := parseTime(firstNonEmpty(e.PubDate, e.Published, e.Updated, e.Date))
		guid := strings.TrimSpace(firstNonEmpty(e.GUID, e.ID, link, title))
		sum := sha256.Sum256([]byte(feedURL + "|" + guid))
		externalID := "rss:" + hex.EncodeToString(sum[:12])
		meta := map[string]any{
			"feed_url": feedURL,
			"rank":     i + 1,
		}
		if feedTitle != "" {
			meta["feed_title"] = feedTitle
		}
		lang := strings.TrimSpace(e.Language)
		items = append(items, source.RawItem{
			ExternalID:  externalID,
			Title:       title,
			URL:         link,
			Summary:     summary,
			Content:     content,
			Language:    lang,
			PublishedAt: pub,
			Metrics: map[string]float64{
				"score": float64(total - i),
				"rank":  float64(i + 1),
			},
			Metadata: meta,
		})
	}
	return items, nil
}

func cleanSummaryBoilerplate(s string) string {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "", "点击查看原文>", "点击查看原文", "查看原文", "阅读原文", "查看更多>", "查看更多", "read more", "continue reading":
		return ""
	}
	s = strings.TrimSuffix(s, "点击查看原文>")
	s = strings.TrimSuffix(s, "点击查看原文")
	s = strings.TrimSuffix(s, "查看原文")
	return strings.TrimSpace(s)
}

type feedDocument struct {
	XMLName xml.Name `xml:""`
	Title   string   `xml:"title"`
	Channel struct {
		Title string      `xml:"title"`
		Items []feedEntry `xml:"item"`
	} `xml:"channel"`
	Entries []feedEntry `xml:"entry"`
	Items   []feedEntry `xml:"item"`
}

func (d feedDocument) entries() []feedEntry {
	if len(d.Channel.Items) > 0 {
		return d.Channel.Items
	}
	if len(d.Entries) > 0 {
		return d.Entries
	}
	return d.Items
}

type feedEntry struct {
	Title       string     `xml:"title"`
	Links       []feedLink `xml:"link"`
	GUID        string     `xml:"guid"`
	ID          string     `xml:"id"`
	Description string     `xml:"description"`
	Summary     string     `xml:"summary"`
	ContentRaw  string     `xml:"content"`
	Content     string     `xml:"encoded"`
	PubDate     string     `xml:"pubDate"`
	Published   string     `xml:"published"`
	Updated     string     `xml:"updated"`
	Date        string     `xml:"date"`
	Language    string     `xml:"language"`
}

func (e feedEntry) link() string {
	var fallback string
	for _, l := range e.Links {
		if l.Href == "" {
			continue
		}
		if l.Rel == "" || l.Rel == "alternate" {
			return l.Href
		}
		if fallback == "" {
			fallback = l.Href
		}
	}
	return fallback
}

type feedLink struct {
	Rel  string
	Href string
}

func (l *feedLink) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for _, a := range start.Attr {
		switch strings.ToLower(a.Name.Local) {
		case "href":
			l.Href = strings.TrimSpace(a.Value)
		case "rel":
			l.Rel = strings.TrimSpace(a.Value)
		}
	}
	var text string
	if err := d.DecodeElement(&text, &start); err != nil {
		return err
	}
	if l.Href == "" {
		l.Href = strings.TrimSpace(text)
	}
	return nil
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	// encoding/xml only knows UTF-8/US-ASCII natively. Most modern feeds are
	// UTF-8; for other declared charsets, decode as UTF-8 rather than failing.
	// The normalizer replaces invalid runes with U+FFFD.
	_ = charset
	return input, nil
}

var timeLayouts = []string{
	time.RFC1123Z,
	time.RFC1123,
	time.RFC822Z,
	time.RFC822,
	time.RFC3339,
	"Mon, 02 Jan 2006 15:04:05 -0700",
	"Mon, 02 Jan 2006 15:04:05 MST",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02",
}

func parseTime(v string) *time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, v); err == nil {
			u := t.UTC()
			return &u
		}
	}
	return nil
}

func cleanText(v string) string {
	v = html.UnescapeString(v)
	v = tagRE.ReplaceAllString(v, " ")
	v = spaceRE.ReplaceAllString(v, " ")
	return strings.TrimSpace(v)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
