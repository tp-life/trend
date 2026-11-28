package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tping/trendradar/internal/store"
)

func TestValidKeyBearerCaseInsensitiveAndConstantTime(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	req.Header.Set("Authorization", "bearer my-secret-token")
	if !validKey(req, "X-API-Key", "my-secret-token") {
		t.Fatal("expected lowercase bearer token to match")
	}
	if validKey(req, "X-API-Key", "wrong-token") {
		t.Fatal("expected wrong token to fail")
	}
}

func TestMultiOriginCORS(t *testing.T) {
	mw := cors("http://localhost:8080, http://localhost:5173")
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("got CORS origin %q, want http://localhost:5173", got)
	}

	reqBad := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	reqBad.Header.Set("Origin", "https://evil.example.com")
	recBad := httptest.NewRecorder()
	h.ServeHTTP(recBad, reqBad)
	if got := recBad.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unexpected CORS header for untrusted origin: %q", got)
	}
}

func TestRedactSourceConfigMasksCookies(t *testing.T) {
	raw := json.RawMessage(`{"url":"https://s.weibo.com/top/summary","cookies":"SUB=real_secret_cookie; SUBP=123"}`)
	redacted := redactSourceConfig(raw)
	if strings.Contains(string(redacted), "real_secret_cookie") {
		t.Fatalf("cookie leaked in redacted config: %s", string(redacted))
	}
	var m map[string]any
	if err := json.Unmarshal(redacted, &m); err != nil {
		t.Fatal(err)
	}
	if m["cookies"] != store.MaskedSecretPlaceholder || m["has_cookies"] != true {
		t.Fatalf("unexpected redacted map: %+v", m)
	}
}
