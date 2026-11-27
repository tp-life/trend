package gdelt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tping/trendradar/internal/source"
)

func TestNormalizeTimespanMinimum(t *testing.T) {
	if got := normalizeTimespan("30min"); got != "1h" {
		t.Fatalf("expected 1h, got %q", got)
	}
	if got := normalizeTimespan("2h"); got != "2h" {
		t.Fatalf("expected 2h, got %q", got)
	}
	if got := normalizeTimespan("1d"); got != "1d" {
		t.Fatalf("expected 1d, got %q", got)
	}
}

func TestFetchParsesArticles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"articles":[
		  {"url":"https://example.com/a","title":"AI &amp; markets","seendate":"20260102120000","domain":"example.com","language":"English","sourcecountry":"United States"},
		  {"url":"https://example.com/b","title":"中国发布新政策","seendate":"20260102120500","domain":"example.cn","language":"Chinese","sourcecountry":"China"}
		]}`))
	}))
	defer server.Close()
	connector := NewWithClient("test query", "30min", 10, "ua", server.Client())
	connector.base = server.URL
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(result.Items))
	}
	if result.Items[0].Language != "en" || result.Items[1].Language != "zh" {
		t.Fatalf("unexpected languages: %s %s", result.Items[0].Language, result.Items[1].Language)
	}
	if result.Items[0].Title != "AI & markets" {
		t.Fatalf("expected unescaped title, got %q", result.Items[0].Title)
	}
	if result.NextCursor == nil || (*result.NextCursor)["last_seen_date"] != "20260102120500" {
		t.Fatalf("unexpected cursor: %#v", result.NextCursor)
	}
}

func TestRateLimitPlainTextDetected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Please limit requests to one every 5 seconds or contact the GDELT team."))
	}))
	defer server.Close()
	connector := NewWithClient("q", "30min", 10, "ua", server.Client())
	connector.base = server.URL
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil {
		t.Fatal("expected rate limit error")
	}
	var ce *source.ClassifiedError
	if !errors.As(err, &ce) || ce.Kind != source.ErrRateLimited {
		t.Fatalf("expected rate-limited classification, got %v", err)
	}
	health := connector.HealthCheck(context.Background())
	if health.Status != "rate_limited" {
		t.Fatalf("expected rate_limited health, got %+v", health)
	}
}

func TestNoArticlesPlainTextIsEmptySuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("No articles match the query."))
	}))
	defer server.Close()
	connector := NewWithClient("q", "30min", 10, "ua", server.Client())
	connector.base = server.URL
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 {
		t.Fatalf("expected zero items, got %d", len(result.Items))
	}
}
