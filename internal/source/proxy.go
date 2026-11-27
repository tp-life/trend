package source

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"golang.org/x/net/http/httpproxy"
)

var (
	proxyMu      sync.RWMutex
	proxyFunc    func(*http.Request) (*url.URL, error)
	proxyEnabled bool
)

// ConfigureProxy sets the outbound proxy used by all connectors. When proxyURL
// is empty, connectors use the standard HTTP_PROXY / HTTPS_PROXY / NO_PROXY
// environment variables. A configured proxy applies to both HTTP and HTTPS.
func ConfigureProxy(proxyURL, noProxy string) error {
	proxyURL = strings.TrimSpace(proxyURL)
	noProxy = strings.TrimSpace(noProxy)
	if proxyURL == "" {
		proxyMu.Lock()
		proxyFunc = nil
		proxyEnabled = false
		proxyMu.Unlock()
		return nil
	}
	u, err := url.Parse(proxyURL)
	if err != nil {
		return fmt.Errorf("parse proxy url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("proxy url must include scheme and host")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return fmt.Errorf("unsupported proxy scheme %q", u.Scheme)
	}
	cfg := httpproxy.Config{
		HTTPProxy:  proxyURL,
		HTTPSProxy: proxyURL,
		NoProxy:    noProxy,
	}
	raw := cfg.ProxyFunc()
	fn := func(req *http.Request) (*url.URL, error) {
		return raw(req.URL)
	}
	proxyMu.Lock()
	proxyFunc = fn
	proxyEnabled = true
	proxyMu.Unlock()
	return nil
}

// ProxyEnabled reports whether an explicit proxy was configured.
func ProxyEnabled() bool {
	proxyMu.RLock()
	defer proxyMu.RUnlock()
	return proxyEnabled
}

func proxyForRequest(req *http.Request) (*url.URL, error) {
	proxyMu.RLock()
	fn := proxyFunc
	proxyMu.RUnlock()
	if fn != nil {
		return fn(req)
	}
	return http.ProxyFromEnvironment(req)
}
