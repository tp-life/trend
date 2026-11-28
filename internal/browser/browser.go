// Package browser manages headless Chrome/Chromium sessions over the Chrome
// DevTools Protocol (chromedp). It supports both local Chrome/Chromium
// executables (auto-detected on macOS and Linux) and remote CDP WebSocket
// endpoints (such as a Chromium sidecar container in Docker Compose).
//
// Concurrency is bounded by a semaphore so worker memory stays predictable.
// No CAPTCHA solving or anti-bot bypass is performed; if a page presents a
// login wall or verification challenge, callers receive the rendered page
// metadata and report a clear operator-facing error.
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

// ErrBrowserNotFound indicates no Chrome/Chromium executable or remote CDP URL
// is available.
var ErrBrowserNotFound = errors.New("headless browser not found: install Chrome/Chromium or set TRENDRADAR_BROWSER_PATH / TRENDRADAR_BROWSER_WS_URL")

// Config controls how the browser client launches or connects to Chrome.
type Config struct {
	ExecPath          string
	WSURL             string
	Headless          bool
	Timeout           time.Duration
	MaxConcurrency    int
	UserAgent         string
	ProxyURL          string
	DefaultProfileDir string
}

// Status describes browser runtime readiness for diagnostics and the Web UI.
type Status struct {
	Available      bool   `json:"available"`
	Mode           string `json:"mode"` // remote_cdp | local_binary | unavailable
	Target         string `json:"target"`
	Headless       bool   `json:"headless"`
	MaxConcurrency int    `json:"max_concurrency"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Message        string `json:"message"`
}

// FetchRequest describes a single headless page render and extraction task.
type FetchRequest struct {
	URL          string
	WaitSelector string
	WaitMS       int
	ScrollTimes  int
	Cookies      string
	Headers      map[string]string
	UserDataDir  string
	UserAgent    string
	ExtractJS    string
}

// FetchResponse holds the rendered page state and JS extraction output.
type FetchResponse struct {
	FinalURL  string          `json:"final_url"`
	Title     string          `json:"title"`
	BodyText  string          `json:"body_text"`
	Extracted json.RawMessage `json:"extracted"`
}

// Fetcher abstracts headless page loading so connectors can be unit tested
// without spawning a real browser.
type Fetcher interface {
	FetchPage(ctx context.Context, req FetchRequest) (*FetchResponse, error)
}

// Client executes headless browser fetches with bounded concurrency.
type Client struct {
	cfg Config
	sem chan struct{}
}

// NewClient builds a bounded headless browser client.
func NewClient(cfg Config) *Client {
	if cfg.MaxConcurrency < 1 {
		cfg.MaxConcurrency = 2
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 45 * time.Second
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	}
	return &Client{
		cfg: cfg,
		sem: make(chan struct{}, cfg.MaxConcurrency),
	}
}

// Inspect checks whether a local browser binary or remote CDP endpoint is configured.
func Inspect(cfg Config) Status {
	maxConc := cfg.MaxConcurrency
	if maxConc < 1 {
		maxConc = 2
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	st := Status{
		Headless:       cfg.Headless,
		MaxConcurrency: maxConc,
		TimeoutSeconds: int(timeout.Seconds()),
	}
	if ws := strings.TrimSpace(cfg.WSURL); ws != "" {
		st.Available = true
		st.Mode = "remote_cdp"
		st.Target = redactURL(ws)
		st.Message = "已配置远程 CDP 无头浏览器端点"
		return st
	}
	path, err := DetectExecutable(cfg.ExecPath)
	if err != nil {
		st.Available = false
		st.Mode = "unavailable"
		st.Message = err.Error()
		return st
	}
	st.Available = true
	st.Mode = "local_binary"
	st.Target = path
	st.Message = "已检测到本机 Chrome/Chromium 浏览器"
	return st
}

// DetectExecutable locates a Chrome/Chromium/Edge binary on the host.
func DetectExecutable(explicit string) (string, error) {
	if p := strings.TrimSpace(explicit); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
		return "", fmt.Errorf("configured TRENDRADAR_BROWSER_PATH %q does not exist", p)
	}
	candidates := []string{
		"google-chrome",
		"google-chrome-stable",
		"chromium",
		"chromium-browser",
		"microsoft-edge",
		"msedge",
	}
	for _, name := range candidates {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	var paths []string
	switch runtime.GOOS {
	case "darwin":
		paths = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
		}
	case "linux":
		paths = []string{
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/google-chrome",
			"/usr/bin/google-chrome-stable",
			"/snap/bin/chromium",
		}
	}
	for _, p := range paths {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", ErrBrowserNotFound
}

// FetchPage renders req.URL in a headless Chrome/Chromium tab and executes req.ExtractJS.
func (c *Client) FetchPage(ctx context.Context, req FetchRequest) (*FetchResponse, error) {
	parsedURL, err := url.ParseRequestURI(strings.TrimSpace(req.URL))
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return nil, fmt.Errorf("invalid target URL %q", req.URL)
	}

	// Acquire concurrency slot while respecting caller cancellation.
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	timeout := c.cfg.Timeout
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem < timeout {
			timeout = rem
		}
	}
	runCtx, cancelRun := context.WithTimeout(ctx, timeout)
	defer cancelRun()

	allocCtx, cancelAlloc, err := c.newAllocator(runCtx, req)
	if err != nil {
		return nil, err
	}
	defer cancelAlloc()

	tabCtx, cancelTab := chromedp.NewContext(allocCtx)
	defer cancelTab()

	var steps []chromedp.Action[chromedp.Void]
	steps = append(steps, chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
		_, err := chromedp.Call(ctx, network.Enable, network.EnableParams{})
		return err
	}))

	if len(req.Headers) > 0 {
		headers := network.Headers{}
		for k, v := range req.Headers {
			if strings.TrimSpace(k) != "" {
				headers[k] = v
			}
		}
		if len(headers) > 0 {
			steps = append(steps, chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
				_, err := chromedp.Call(ctx, network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{
					Headers: headers,
				})
				return err
			}))
		}
	}

	if cookieStr := strings.TrimSpace(req.Cookies); cookieStr != "" {
		cookies := parseCookieHeader(cookieStr, parsedURL)
		secure := parsedURL.Scheme == "https"
		baseURL := parsedURL.Scheme + "://" + parsedURL.Host + "/"
		expires := cdp.TimeSinceEpoch(float64(time.Now().Add(24 * time.Hour).Unix()))
		for _, ck := range cookies {
			ck := ck
			steps = append(steps, chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
				_, err := chromedp.Call(ctx, network.SetCookie, network.SetCookieParams{
					Name:    ck.name,
					Value:   ck.value,
					URL:     baseURL,
					Secure:  &secure,
					Expires: expires,
				})
				return err
			}))
		}
	}

	steps = append(steps,
		chromedp.Navigate(parsedURL.String()),
		chromedp.WaitReady(chromedp.CSS("body")),
	)

	if err := chromedp.Do(tabCtx, steps...); err != nil {
		return nil, fmt.Errorf("navigate %s: %w", parsedURL.Host, err)
	}

	// Best-effort wait for optional target selector so slow SPAs finish rendering
	// without failing the whole fetch when a login wall appears instead.
	if sel := strings.TrimSpace(req.WaitSelector); sel != "" {
		waitTimeout := 10 * time.Second
		if dl, ok := tabCtx.Deadline(); ok {
			if rem := time.Until(dl) / 3; rem > 2*time.Second && rem < waitTimeout {
				waitTimeout = rem
			}
		}
		selCtx, cancelSel := context.WithTimeout(tabCtx, waitTimeout)
		_ = chromedp.Do(selCtx, chromedp.WaitVisible(chromedp.CSS(sel)))
		cancelSel()
	}

	scrollTimes := req.ScrollTimes
	if scrollTimes < 0 {
		scrollTimes = 0
	}
	if scrollTimes > 5 {
		scrollTimes = 5
	}
	for i := 0; i < scrollTimes; i++ {
		_, _ = chromedp.Run(tabCtx, chromedp.Evaluate[any](`window.scrollBy(0, Math.max(600, window.innerHeight * 0.85))`))
		_ = chromedp.Do(tabCtx, chromedp.Sleep(700*time.Millisecond))
	}

	waitMS := req.WaitMS
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS > 15000 {
		waitMS = 15000
	}
	if waitMS > 0 {
		if err := chromedp.Do(tabCtx, chromedp.Sleep(time.Duration(waitMS)*time.Millisecond)); err != nil {
			return nil, err
		}
	}

	type pageMeta struct {
		FinalURL string `json:"final_url"`
		Title    string `json:"title"`
		BodyText string `json:"body_text"`
	}
	metaScript := `(() => ({
		final_url: window.location.href || "",
		title: document.title || "",
		body_text: (document.body && document.body.innerText ? document.body.innerText : "").slice(0, 4000)
	}))()`
	meta, err := chromedp.Run(tabCtx, chromedp.Evaluate[pageMeta](metaScript))
	if err != nil {
		return nil, fmt.Errorf("read page metadata: %w", err)
	}

	resp := &FetchResponse{
		FinalURL: meta.FinalURL,
		Title:    meta.Title,
		BodyText: meta.BodyText,
	}

	if js := strings.TrimSpace(req.ExtractJS); js != "" {
		extracted, err := chromedp.Run(tabCtx, chromedp.Evaluate[json.RawMessage](js))
		if err != nil {
			return resp, fmt.Errorf("extract page data: %w", err)
		}
		resp.Extracted = extracted
	}

	return resp, nil
}

func (c *Client) newAllocator(ctx context.Context, req FetchRequest) (context.Context, context.CancelFunc, error) {
	if ws := strings.TrimSpace(c.cfg.WSURL); ws != "" {
		resolved, err := resolveRemoteWSURL(ctx, ws)
		if err != nil {
			return nil, nil, err
		}
		allocCtx, cancel := remote.NewAllocator(ctx, resolved)
		return allocCtx, cancel, nil
	}

	execPath, err := DetectExecutable(c.cfg.ExecPath)
	if err != nil {
		return nil, nil, err
	}

	ua := strings.TrimSpace(req.UserAgent)
	if ua == "" {
		ua = c.cfg.UserAgent
	}
	profileDir := strings.TrimSpace(req.UserDataDir)
	if profileDir == "" {
		profileDir = strings.TrimSpace(c.cfg.DefaultProfileDir)
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(execPath),
		chromedp.UserAgent(ua),
		chromedp.WindowSize(1440, 900),
		chromedp.Flag("headless", c.cfg.Headless),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("no-default-browser-check", true),
		chromedp.Flag("disable-background-networking", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("lang", "zh-CN,zh;q=0.9,en;q=0.8"),
	)
	if profileDir != "" {
		opts = append(opts, chromedp.UserDataDir(profileDir))
	}
	if proxy := strings.TrimSpace(c.cfg.ProxyURL); proxy != "" {
		opts = append(opts, chromedp.ProxyServer(proxy))
	}

	allocCtx, cancel := chromedp.NewExecAllocator(ctx, opts...)
	return allocCtx, cancel, nil
}

// resolveRemoteWSURL accepts either a ws:// / wss:// debugger URL directly or
// an http://host:port Chrome DevTools base URL and queries /json/version.
func resolveRemoteWSURL(ctx context.Context, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "ws://") || strings.HasPrefix(raw, "wss://") {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid TRENDRADAR_BROWSER_WS_URL: %w", err)
	}
	if u.Scheme == "" {
		u.Scheme = "http"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	httpClient := &http.Client{Timeout: 5 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("connect remote CDP %s: %w", u.Host, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("remote CDP %s returned HTTP %d", u.Host, resp.StatusCode)
	}
	var info struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return "", fmt.Errorf("decode remote CDP /json/version: %w", err)
	}
	if strings.TrimSpace(info.WebSocketDebuggerURL) == "" {
		return "", fmt.Errorf("remote CDP /json/version missing webSocketDebuggerUrl")
	}
	// If Chrome advertises 127.0.0.1 inside Docker, rewrite host to the configured host.
	wsParsed, err := url.Parse(info.WebSocketDebuggerURL)
	if err == nil && (wsParsed.Hostname() == "127.0.0.1" || wsParsed.Hostname() == "localhost") && u.Host != "" {
		wsParsed.Host = u.Host
		return wsParsed.String(), nil
	}
	return info.WebSocketDebuggerURL, nil
}

type cookieKV struct {
	name  string
	value string
}

func parseCookieHeader(raw string, target *url.URL) []cookieKV {
	_ = target
	parts := strings.Split(raw, ";")
	out := make([]cookieKV, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		eq := strings.Index(p, "=")
		if eq <= 0 {
			continue
		}
		name := strings.TrimSpace(p[:eq])
		val := strings.TrimSpace(p[eq+1:])
		if name == "" {
			continue
		}
		out = append(out, cookieKV{name: name, value: val})
	}
	return out
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Redacted()
}
