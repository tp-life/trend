package socialtoai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const fixture = `{"request_id":"r1","status":"ok","platform":"weibo","items":[
 {"title":"热搜一","url":"https://s.weibo.com/weibo?q=1","rank":1,"heat":12345},
 {"title":"热搜二","url":null,"rank":2,"heat":null}
],"unavailable":[],"warnings":[],"page":{"has_more":false},"cost_credits":2}`

func TestFetchSendsProviderRequestAndParsesItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/trending" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer key" || r.Header.Get("Idempotency-Key") == "" {
			t.Errorf("missing auth/idempotency headers")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["platform"] != "weibo" || body["limit"].(float64) != 2 || body["max_cost_credits"].(float64) != 2 {
			t.Errorf("unexpected body %#v", body)
		}
		_, _ = w.Write([]byte(fixture))
	}))
	defer server.Close()

	connector := NewWithClient("key", server.URL+"/v1/trending", "weibo", "", 2, 2, "ua", server.Client())
	result, err := connector.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(result.Items))
	}
	first := result.Items[0]
	if first.Title != "热搜一" || first.Language != "zh" || first.Metrics["score"] != 12345 {
		t.Fatalf("unexpected first item: %+v", first)
	}
	if first.PublishedAt != nil {
		t.Fatal("provider trend items have no publication time and must not fabricate one")
	}
	if !strings.Contains(result.Items[1].URL, "s.weibo.com") {
		t.Fatalf("expected platform search fallback URL, got %q", result.Items[1].URL)
	}
}

func TestMissingKeyIsAuthRequired(t *testing.T) {
	connector := NewWithClient("", "https://example.invalid", "weibo", "", 50, 2, "ua", nil)
	_, err := connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "auth_required") {
		t.Fatalf("expected auth_required, got %v", err)
	}
}

func TestProviderAuthError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"error":"invalid api key"}`)
	}))
	defer server.Close()
	connector := NewWithClient("bad", server.URL, "weibo", "", 50, 2, "ua", server.Client())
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
	connector := NewWithClient("key", server.URL, "weibo", "", 50, 2, "ua", server.Client())
	if got := connector.HealthCheck(context.Background()); got.Status != "healthy" {
		t.Fatalf("expected healthy, got %+v", got)
	}
}
