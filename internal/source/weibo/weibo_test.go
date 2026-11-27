package weibo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const fixture = `{"data":[
 {"id":0,"word":"置顶热搜","num":123456,"flag":1,"app_link":"weibo://detail?q=1","h5_link":"https://s.weibo.com/weibo?q=1"},
 {"id":1,"word":"普通热搜","num":98765,"flag":2,"app_link":"","h5_link":""}
]}`

func TestFetchParsesOfficialHotWords(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("access_token") != "token" || r.URL.Query().Get("count") != "2" {
			t.Errorf("unexpected query %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()

	connector := NewWithClient("token", server.URL, 2, "ua", server.Client())
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(result.Items))
	}
	first := result.Items[0]
	if first.Title != "置顶热搜" || first.Language != "zh" {
		t.Fatalf("unexpected item: %+v", first)
	}
	if first.PublishedAt != nil {
		t.Fatal("hot words have no publication time and must not fabricate one")
	}
	if first.Metrics["score"] != 123456 {
		t.Fatalf("unexpected metrics: %+v", first.Metrics)
	}
	if result.Items[1].URL == "" || !strings.Contains(result.Items[1].URL, "s.weibo.com") {
		t.Fatalf("expected fallback Weibo search URL, got %q", result.Items[1].URL)
	}
}

func TestMissingTokenIsAuthRequired(t *testing.T) {
	connector := NewWithClient("", "https://example.invalid", 50, "ua", nil)
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "auth_required") {
		t.Fatalf("expected auth_required, got %v", err)
	}
}

func TestPermissionErrorIsAuthRequired(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"permission denied","error_code":21400}`))
	}))
	defer server.Close()
	connector := NewWithClient("token", server.URL, 50, "ua", server.Client())
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "auth_required") {
		t.Fatalf("expected auth_required, got %v", err)
	}
}

func TestHealthCheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()
	connector := NewWithClient("token", server.URL, 50, "ua", server.Client())
	if got := connector.HealthCheck(context.Background()); got.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", got)
	}
}
