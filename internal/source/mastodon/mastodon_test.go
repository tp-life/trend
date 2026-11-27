package mastodon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const fixture = `[
 {"id":"117597025471538978","created_at":"2026-11-11T09:09:29.000Z","content":"<p>今天聊聊 <strong>Go</strong> 并发的坑。</p>","spoiler_text":"","url":"https://bgme.me/@bgme/117597023074315926","uri":"https://bgme.me/users/bgme/statuses/117597023074315926","language":"zh","visibility":"public","sensitive":false,"favourites_count":12,"reblogs_count":4,"replies_count":2,"account":{"acct":"bgme@bgme.me","display_name":"bgme","url":"https://bgme.me/@bgme"},"tags":[{"name":"golang"}]},
 {"id":"2","created_at":"2026-11-11T10:00:00.000Z","content":"<p>Sensitive post</p>","spoiler_text":"","url":"https://m.cmx.im/@x/2","language":"zh","visibility":"public","sensitive":true,"favourites_count":1,"reblogs_count":0,"replies_count":0,"account":{"acct":"x","display_name":"x","url":"https://m.cmx.im/@x"},"tags":[]}
]`

func TestFetchSkipsSensitiveAndParsesStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/trends/statuses" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()

	connector := NewWithClient(server.URL, "trends", 20, "ua", server.Client())
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("expected 1 public status, got %d", len(result.Items))
	}
	item := result.Items[0]
	if !strings.Contains(item.Title, "Go") || item.Language != "zh" {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.Metrics["favourites"] != 12 || item.Metrics["reblogs"] != 4 {
		t.Fatalf("unexpected metrics: %+v", item.Metrics)
	}
	if item.URL != "https://bgme.me/@bgme/117597023074315926" {
		t.Fatalf("unexpected URL %s", item.URL)
	}
	if item.PublishedAt == nil {
		t.Fatal("expected published time")
	}
}

func TestHealthCheckUsesInstanceEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/instance" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"uri":"m.cmx.im"}`))
	}))
	defer server.Close()
	connector := NewWithClient(server.URL, "trends", 20, "ua", server.Client())
	if got := connector.HealthCheck(context.Background()); got.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", got)
	}
}

func TestNormalizeInstance(t *testing.T) {
	cases := map[string]string{
		"":                     "",
		"m.cmx.im":             "https://m.cmx.im",
		"https://m.cmx.im/":    "https://m.cmx.im",
		"http://example.test/": "http://example.test",
	}
	for in, want := range cases {
		if got := normalizeInstance(in); got != want {
			t.Errorf("normalizeInstance(%q)=%q want %q", in, got, want)
		}
	}
}
