package rss

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

const rssFixture = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/">
  <channel>
    <title>Example News</title>
    <item>
      <title>AI company launches new model</title>
      <link>https://example.com/a?utm_source=rss</link>
      <guid>urn:example:1</guid>
      <description><![CDATA[<p>A summary with <b>HTML</b>.</p>]]></description>
      <content:encoded><![CDATA[Full article body.]]></content:encoded>
      <pubDate>Fri, 02 Jan 2026 10:00:00 GMT</pubDate>
    </item>
    <item>
      <title>Second story</title>
      <link>https://example.com/b</link>
      <pubDate>Fri, 02 Jan 2026 11:00:00 GMT</pubDate>
    </item>
  </channel>
</rss>`

const atomFixture = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Atom Example</title>
  <entry>
    <title>Atom entry title</title>
    <link rel="alternate" href="https://example.com/atom/1"/>
    <id>tag:example.com,2026:1</id>
    <summary>Atom summary text</summary>
    <published>2026-01-02T12:00:00Z</published>
  </entry>
</feed>`

func TestParseFeedRSSAndAtom(t *testing.T) {
	items, err := ParseFeed([]byte(rssFixture), "https://example.com/feed")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	if items[0].ExternalID == "" || items[0].Title != "AI company launches new model" {
		t.Fatalf("unexpected item: %+v", items[0])
	}
	if items[0].PublishedAt == nil {
		t.Fatal("expected published time")
	}
	if items[0].Content == "" {
		t.Fatal("expected content:encoded to be parsed")
	}

	atomItems, err := ParseFeed([]byte(atomFixture), "https://example.com/atom")
	if err != nil {
		t.Fatal(err)
	}
	if len(atomItems) != 1 || atomItems[0].URL != "https://example.com/atom/1" {
		t.Fatalf("unexpected atom item: %+v", atomItems)
	}
}

func TestFetchConditionalGetAndCursor(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", "Fri, 02 Jan 2026 12:00:00 GMT")
		_, _ = w.Write([]byte(rssFixture))
	}))
	defer server.Close()

	connector := NewWithClient([]string{server.URL}, "test-agent", server.Client())
	first, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("unexpected first fetch: %d items", len(first.Items))
	}
	second, err := connector.Fetch(context.Background(), *first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 0 {
		t.Fatalf("304 must produce zero new items, got %d", len(second.Items))
	}
	if requests != 2 {
		t.Fatalf("expected 2 requests, got %d", requests)
	}
}

func TestHealthCheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(rssFixture))
	}))
	defer server.Close()
	connector := NewWithClient([]string{server.URL}, "ua", server.Client())
	health := connector.HealthCheck(context.Background())
	if health.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", health)
	}
}
