package youtube

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const fixture = `{"items":[
 {"id":"abc123","snippet":{"publishedAt":"2026-11-10T08:00:00Z","title":"AI &amp; the future","description":"A   description\nwith lines","channelId":"c1","channelTitle":"Example Channel","tags":["ai","tech"],"categoryId":"28","defaultAudioLanguage":"zh-Hans","liveBroadcastContent":"none"},"statistics":{"viewCount":"12345","likeCount":"678","commentCount":"90"}},
 {"id":"def456","snippet":{"publishedAt":"2026-11-10T09:00:00Z","title":"Second video","description":"Another description","channelId":"c2","channelTitle":"Second Channel","defaultLanguage":"en"},"statistics":{"viewCount":"42"}}
]}`

func TestFetchParsesVideosAndMetrics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/videos" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("chart") != "mostPopular" || r.URL.Query().Get("regionCode") != "HK" {
			t.Errorf("unexpected query %s", r.URL.RawQuery)
		}
		if r.URL.Query().Get("key") != "test-key" {
			t.Errorf("missing API key")
		}
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()

	connector := NewWithClient("test-key", "HK", 25, "ua", server.URL, server.Client())
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("expected 2 videos, got %d", len(result.Items))
	}
	first := result.Items[0]
	if first.Title != "AI & the future" || first.Language != "zh-Hans" {
		t.Fatalf("unexpected first item: %+v", first)
	}
	if first.Metrics["views"] != 12345 || first.Metrics["likes"] != 678 {
		t.Fatalf("unexpected metrics: %+v", first.Metrics)
	}
	if first.URL != "https://www.youtube.com/watch?v=abc123" {
		t.Fatalf("unexpected URL %s", first.URL)
	}
	if first.PublishedAt == nil {
		t.Fatal("expected publication time")
	}
	if second := result.Items[1]; second.Metrics["comments"] != 0 {
		t.Fatalf("missing counter should be omitted, got %+v", second.Metrics)
	}
}

func TestFetchRequiresAPIKey(t *testing.T) {
	connector := NewWithClient("", "HK", 25, "ua", "https://example.invalid", nil)
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "auth_required") {
		t.Fatalf("expected auth_required, got %v", err)
	}
}

func TestQuotaErrorIsRateLimited(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"error":{"code":403,"message":"The request cannot be completed because you have exceeded your quota.","errors":[{"reason":"quotaExceeded"}]}}`)
	}))
	defer server.Close()
	connector := NewWithClient("key", "HK", 25, "ua", server.URL, server.Client())
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "rate_limited") {
		t.Fatalf("expected rate_limited, got %v", err)
	}
}

func TestInvalidKeyIsAuthRequired(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"error":{"code":403,"message":"API key not valid. Please pass a valid API key.","errors":[{"reason":"keyInvalid"}]}}`)
	}))
	defer server.Close()
	connector := NewWithClient("bad", "HK", 25, "ua", server.URL, server.Client())
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "auth_required") {
		t.Fatalf("expected auth_required, got %v", err)
	}
}

func TestHealthCheckWithoutKey(t *testing.T) {
	connector := NewWithClient("", "HK", 25, "ua", "https://example.invalid", nil)
	health := connector.HealthCheck(context.Background())
	if health.Status != "auth_required" {
		t.Fatalf("expected auth_required, got %+v", health)
	}
}
