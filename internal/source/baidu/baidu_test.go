package baidu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const fixture = `{"success":true,"data":{"cards":[{"content":[{"content":[
 {"isTop":true,"word":"置顶热搜","url":"https://m.baidu.com/s?word=1"},
 {"index":1,"word":"普通热搜","url":"https://m.baidu.com/s?word=2","hotTag":"1"},
 {"index":2,"word":"另一条热搜","url":"","desc":["相关说明"]}
]}]}]}}`

func TestFetchParsesPublicBoard(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("platform") != "wise" || r.URL.Query().Get("tab") != "realtime" {
			t.Errorf("unexpected query %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()

	connector := NewWithClient(server.URL, "wise", "realtime", 50, "ua", server.Client())
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(result.Items))
	}
	first := result.Items[0]
	if first.Title != "置顶热搜" || first.Language != "zh" {
		t.Fatalf("unexpected item: %+v", first)
	}
	if first.PublishedAt != nil {
		t.Fatal("public board items have no publication time and must not fabricate one")
	}
	if first.Metrics["score"] <= result.Items[2].Metrics["score"] {
		t.Fatal("higher-ranked item should have a higher source-internal score")
	}
	if !strings.Contains(result.Items[2].URL, "baidu.com/s?wd=") {
		t.Fatalf("expected fallback search URL, got %q", result.Items[2].URL)
	}
}

func TestFetchRejectsUnsuccessfulResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"error":"blocked"}`))
	}))
	defer server.Close()
	connector := NewWithClient(server.URL, "wise", "realtime", 50, "ua", server.Client())
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("expected unavailable error, got %v", err)
	}
}

func TestHealthCheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()
	connector := NewWithClient(server.URL, "wise", "realtime", 50, "ua", server.Client())
	if got := connector.HealthCheck(context.Background()); got.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", got)
	}
}
