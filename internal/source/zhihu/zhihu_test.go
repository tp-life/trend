package zhihu

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const fixture = `{"code":0,"message":"ok","data":{"items":[
 {"title":"如何评价新发布的开源模型？","url":"https://www.zhihu.com/question/123","thumbnail_url":"https://pic.example/1.jpg","summary":"热门讨论摘要"},
 {"title":"第二个热榜问题","url":"https://www.zhihu.com/question/456","thumbnail_url":"","summary":""}
]}}`

func TestFetchUsesOfficialHeadersAndParsesItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("Limit") != "2" {
			t.Errorf("expected Limit=2, got %q", r.URL.Query().Get("Limit"))
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Errorf("missing bearer token")
		}
		if r.Header.Get("X-Request-Timestamp") == "" {
			t.Errorf("missing timestamp header")
		}
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()

	connector := NewWithClient("secret", server.URL, 2, "ua", server.Client())
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(result.Items))
	}
	first := result.Items[0]
	if first.Title == "" || first.URL == "" || first.Language != "zh" {
		t.Fatalf("unexpected item: %+v", first)
	}
	if first.PublishedAt != nil {
		t.Fatal("hot list items have no publication time and must not fabricate one")
	}
	if first.Metrics["score"] <= result.Items[1].Metrics["score"] {
		t.Fatal("higher-ranked item should have a higher source-internal score")
	}
}

func TestMissingSecretIsAuthRequired(t *testing.T) {
	connector := NewWithClient("", "https://example.invalid", 30, "ua", nil)
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "auth_required") {
		t.Fatalf("expected auth_required, got %v", err)
	}
}

func TestRateLimitCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"code":30001,"message":"rate limit exceeded"}`)
	}))
	defer server.Close()
	connector := NewWithClient("secret", server.URL, 30, "ua", server.Client())
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "rate_limited") {
		t.Fatalf("expected rate_limited, got %v", err)
	}
}

func TestHealthCheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()
	connector := NewWithClient("secret", server.URL, 30, "ua", server.Client())
	if got := connector.HealthCheck(context.Background()); got.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", got)
	}
}
