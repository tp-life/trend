package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tping/trendradar/internal/source"
)

func TestFetchRepositories(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/vnd.github+json" {
			t.Errorf("unexpected accept header %q", r.Header.Get("Accept"))
		}
		w.Header().Set("X-RateLimit-Remaining", "7")
		_, _ = w.Write([]byte(`{"total_count":1,"items":[{
		  "id":42,"full_name":"acme/rocket","html_url":"https://github.com/acme/rocket",
		  "description":"A rocket toolkit","language":"Go","created_at":"2026-01-01T00:00:00Z",
		  "pushed_at":"2026-01-02T10:00:00Z","stargazers_count":123,"forks_count":9,
		  "open_issues_count":4,"topics":["rocket","go"],"owner":{"login":"acme"},
		  "license":{"spdx_id":"MIT"}
		}]}`))
	}))
	defer server.Close()
	connector := NewWithClient("stars:>50", 20, "", "ua", server.Client())
	connector.base = server.URL
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 {
		t.Fatalf("expected one repo, got %d", len(result.Items))
	}
	item := result.Items[0]
	if item.ExternalID != "github:42" || item.Metrics["stars"] != 123 {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.PublishedAt == nil {
		t.Fatal("expected pushed_at as published time")
	}
	if result.RateLimitRemaining == nil || *result.RateLimitRemaining != 7 {
		t.Fatalf("expected rate limit remaining 7")
	}
}

func TestGitHubRateLimitIsClassified(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1900000000")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	}))
	defer server.Close()
	connector := NewWithClient("q", 20, "", "ua", server.Client())
	connector.base = server.URL
	_, err := connector.Fetch(context.Background(), nil)
	var ce *source.ClassifiedError
	if !errors.As(err, &ce) || ce.Kind != source.ErrRateLimited {
		t.Fatalf("expected rate-limited error, got %v", err)
	}
}
