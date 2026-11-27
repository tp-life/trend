package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MaxBodyBytes is a hard safety limit for all connector responses.
const MaxBodyBytes = 12 << 20

// HTTPDoer is implemented by *http.Client and by test doubles.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// NewHTTPClient returns a client with sensible connector timeouts and redirect
// limits. The caller sets a per-request context deadline as well. Outbound
// requests use TRENDRADAR_PROXY_URL when configured, otherwise the standard
// HTTP_PROXY / HTTPS_PROXY / NO_PROXY environment variables.
func NewHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = proxyForRequest
	return &http.Client{
		Timeout:   45 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// HTTPError describes a non-2xx source response.
type HTTPError struct {
	StatusCode int
	URL        string
	Body       string
	RetryAfter time.Duration
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("source returned HTTP %d: %s", e.StatusCode, truncate(e.Body, 300))
}

func (e *HTTPError) Classify() *ClassifiedError {
	ce := &ClassifiedError{Message: e.Error(), RetryAfter: e.RetryAfter}
	switch {
	case e.StatusCode == http.StatusTooManyRequests || e.StatusCode == http.StatusServiceUnavailable:
		ce.Kind = ErrRateLimited
	case e.StatusCode == http.StatusUnauthorized || e.StatusCode == http.StatusForbidden:
		ce.Kind = ErrAuthRequired
	case e.StatusCode >= 500:
		ce.Kind = ErrUnavailable
	default:
		ce.Kind = ErrNetwork
	}
	return ce
}

// DoRequest performs an HTTP request with the shared User-Agent, keeps the
// body bounded, and converts non-2xx responses into *HTTPError.
func DoRequest(ctx context.Context, client HTTPDoer, req *http.Request, userAgent string) ([]byte, *http.Response, error) {
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json, application/xml, text/xml, application/rss+xml, application/atom+xml, */*;q=0.5")
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, NewClassified(ErrTimeout, ctx.Err())
		}
		return nil, nil, NewClassified(ErrNetwork, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
	if err != nil {
		return nil, resp, NewClassified(ErrNetwork, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		he := &HTTPError{StatusCode: resp.StatusCode, URL: req.URL.String(), Body: strings.TrimSpace(string(body))}
		he.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
		return nil, resp, he.Classify()
	}
	return body, resp, nil
}

// DoJSON fetches and decodes a JSON response.
func DoJSON(ctx context.Context, client HTTPDoer, req *http.Request, userAgent string, out any) (*http.Response, error) {
	body, resp, err := DoRequest(ctx, client, req, userAgent)
	if err != nil {
		return resp, err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return resp, NewClassified(ErrParser, fmt.Errorf("decode json from %s: %w", req.URL.Redacted(), err))
	}
	return resp, nil
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// RateLimitRemaining extracts common rate-limit headers.
func RateLimitRemaining(h http.Header) *int {
	for _, key := range []string{"X-RateLimit-Remaining", "X-Rate-Limit-Remaining", "RateLimit-Remaining"} {
		if v := strings.TrimSpace(h.Get(key)); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				return &n
			}
		}
	}
	return nil
}

// IPageExists is a small helper for tests and pagination limits.
func PageURL(base string, params url.Values) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	for k, vals := range params {
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
