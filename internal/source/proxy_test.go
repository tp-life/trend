package source

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigureProxyRoutesHTTPRequests(t *testing.T) {
	var proxied bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied = true
		if r.URL.Host != "example.com" {
			t.Errorf("expected absolute proxy request for example.com, got %q", r.URL.String())
		}
		_, _ = io.WriteString(w, "proxied")
	}))
	defer proxy.Close()

	if err := ConfigureProxy(proxy.URL, ""); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ConfigureProxy("", ""); err != nil {
			t.Fatal(err)
		}
	}()
	if !ProxyEnabled() {
		t.Fatal("expected proxy to be enabled")
	}

	req, err := http.NewRequest(http.MethodGet, "http://example.com/feed", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := NewHTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !proxied || strings.TrimSpace(string(body)) != "proxied" {
		t.Fatalf("request did not use proxy: body=%q proxied=%v", body, proxied)
	}
}

func TestConfigureProxyHonorsNoProxy(t *testing.T) {
	var proxied bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied = true
		_, _ = io.WriteString(w, "proxy")
	}))
	defer proxy.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "direct")
	}))
	defer direct.Close()

	if err := ConfigureProxy(proxy.URL, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = ConfigureProxy("", "")
	}()

	resp, err := NewHTTPClient().Get(direct.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if proxied || strings.TrimSpace(string(body)) != "direct" {
		t.Fatalf("NO_PROXY not honored: body=%q proxied=%v", body, proxied)
	}
}

func TestConfigureProxyRejectsInvalidValues(t *testing.T) {
	if err := ConfigureProxy("not-a-proxy", ""); err == nil {
		t.Fatal("expected invalid proxy to be rejected")
	}
	if err := ConfigureProxy("ftp://example.com:21", ""); err == nil {
		t.Fatal("expected unsupported proxy scheme to be rejected")
	}
	if err := ConfigureProxy("", ""); err != nil {
		t.Fatal(err)
	}
}
