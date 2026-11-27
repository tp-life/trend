package wikipedia

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const fixture = `{"items":[{"project":"zh.wikipedia","access":"all-access","year":"2026","month":"11","day":"09","articles":[` +
	`{"article":"Wikipedia:首页","views":223992,"rank":1},` +
	`{"article":"黃仁勳","views":113076,"rank":2},` +
	`{"article":"Special:Search","views":40458,"rank":3},` +
	`{"article":"玫瑰戰爭_(無綫電視劇)","views":28292,"rank":5}]}]}`

func TestFetchFiltersNavigationPagesAndIsIdempotent(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if !strings.Contains(r.URL.Path, "/metrics/pageviews/top/zh.wikipedia/all-access/") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()

	connector := NewWithClient("zh.wikipedia", "all-access", 10, "test-agent", server.URL, server.Client())
	first, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 {
		t.Fatalf("expected 2 topical items, got %d", len(first.Items))
	}
	if first.Items[0].Title != "黃仁勳" || first.Items[0].Language != "zh" {
		t.Fatalf("unexpected first item: %+v", first.Items[0])
	}
	if first.Items[0].Metrics["pageviews"] != 113076 {
		t.Fatalf("unexpected metrics: %+v", first.Items[0].Metrics)
	}
	if first.Items[0].PublishedAt == nil {
		t.Fatal("expected a publication date")
	}
	if first.NextCursor == nil {
		t.Fatal("expected cursor")
	}
	second, err := connector.Fetch(context.Background(), *first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 0 {
		t.Fatalf("same aggregate date must not be re-fetched, got %d items", len(second.Items))
	}
	if requests != 1 {
		t.Fatalf("expected 1 request, got %d", requests)
	}
}

func TestFetchFallsBackWhenYesterdayIsNotPublished(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()

	connector := NewWithClient("zh.wikipedia", "all-access", 10, "ua", server.URL, server.Client())
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("expected fallback data, got %d", len(result.Items))
	}
	if requests != 2 {
		t.Fatalf("expected retry, got %d requests", requests)
	}
}

func TestFetchRejectsMalformedPayload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"items":`)
	}))
	defer server.Close()
	connector := NewWithClient("zh.wikipedia", "all-access", 10, "ua", server.URL, server.Client())
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "parser_error") {
		t.Fatalf("expected parser error, got %v", err)
	}
}

func TestHealthCheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()
	connector := NewWithClient("zh.wikipedia", "all-access", 10, "ua", server.URL, server.Client())
	health := connector.HealthCheck(context.Background())
	if health.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", health)
	}
}

func TestNormalizeProject(t *testing.T) {
	cases := map[string]string{
		"":                  "zh.wikipedia",
		"en.wikipedia":      "en.wikipedia",
		"en.wikipedia.org":  "en.wikipedia",
		"zh":                "zh.wikipedia",
		"commons.wikimedia": "commons.wikimedia",
	}
	for in, want := range cases {
		if got := normalizeProject(in); got != want {
			t.Errorf("normalizeProject(%q)=%q want %q", in, got, want)
		}
	}
}

func TestCursorDateFormat(t *testing.T) {
	if got := utcDay(time.Date(2026, 11, 10, 23, 59, 59, 0, time.FixedZone("CST", 8*3600))).Format(dayLayout); got != "2026-11-10" {
		t.Fatalf("unexpected UTC day %s", got)
	}
}
