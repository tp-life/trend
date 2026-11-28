// Package headless implements a generic and preset-driven headless browser
// connector powered by Chrome DevTools Protocol (internal/browser).
//
// It renders dynamic web pages in a real headless Chromium/Chrome instance so
// sources whose standard APIs are restricted or return incomplete payloads can
// still be collected reliably on a configurable schedule.
package headless

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tping/trendradar/internal/browser"
	"github.com/tping/trendradar/internal/source"
)

// Config is the per-source JSON configuration stored in sources.config when
// access_method = 'headless_browser'.
type Config struct {
	Preset          string            `json:"preset"`
	URL             string            `json:"url"`
	WaitSelector    string            `json:"wait_selector"`
	WaitMS          int               `json:"wait_ms"`
	ScrollTimes     int               `json:"scroll_times"`
	Limit           int               `json:"limit"`
	Language        string            `json:"language"`
	Cookies         string            `json:"cookies"`
	UserDataDir     string            `json:"user_data_dir"`
	Headers         map[string]string `json:"headers"`
	ItemSelector    string            `json:"item_selector"`
	TitleSelector   string            `json:"title_selector"`
	LinkSelector    string            `json:"link_selector"`
	SummarySelector string            `json:"summary_selector"`
	ScoreSelector   string            `json:"score_selector"`
	TimeSelector    string            `json:"time_selector"`
}

// Connector collects items from a rendered web page via a browser.Fetcher.
type Connector struct {
	code    string
	conf    Config
	preset  *Preset
	fetcher browser.Fetcher
	ua      string
}

// New constructs a headless browser connector from source.Config.
func New(cfg source.Config) (source.Connector, error) {
	var conf Config
	if len(cfg.ConfigJSON) > 0 {
		if err := json.Unmarshal(cfg.ConfigJSON, &conf); err != nil {
			return nil, fmt.Errorf("headless config: %w", err)
		}
	}

	presetName := strings.TrimSpace(strings.ToLower(conf.Preset))
	if presetName == "" {
		if _, ok := builtInPresets[cfg.SourceCode]; ok {
			presetName = cfg.SourceCode
		} else {
			presetName = "generic"
		}
	}
	conf.Preset = presetName

	var presetPtr *Preset
	if p, ok := builtInPresets[presetName]; ok {
		pCopy := p
		presetPtr = &pCopy
		if strings.TrimSpace(conf.URL) == "" {
			conf.URL = p.DefaultURL
		}
		if strings.TrimSpace(conf.WaitSelector) == "" && strings.TrimSpace(conf.ItemSelector) == "" {
			conf.WaitSelector = p.WaitSelector
		}
		if conf.WaitMS <= 0 {
			conf.WaitMS = p.WaitMS
		}
		if conf.ScrollTimes == 0 {
			conf.ScrollTimes = p.ScrollTimes
		}
		if strings.TrimSpace(conf.Language) == "" {
			conf.Language = p.Language
		}
	}
	if strings.TrimSpace(conf.URL) == "" {
		return nil, fmt.Errorf("headless config for %s: url is required", cfg.SourceCode)
	}
	if conf.Limit <= 0 || conf.Limit > 200 {
		conf.Limit = 50
	}
	if conf.WaitMS <= 0 {
		conf.WaitMS = 2000
	}

	fetcher := cfg.BrowserFetcher
	if fetcher == nil {
		fetcher = browser.NewClient(cfg.Browser)
	}
	ua := cfg.Browser.UserAgent
	if strings.TrimSpace(ua) == "" {
		ua = cfg.UserAgent
	}
	code := cfg.SourceCode
	if code == "" {
		code = presetName
	}

	return &Connector{
		code:    code,
		conf:    conf,
		preset:  presetPtr,
		fetcher: fetcher,
		ua:      ua,
	}, nil
}

// NewWithFetcher creates a connector with a custom Fetcher (used in tests).
func NewWithFetcher(code string, conf Config, fetcher browser.Fetcher) (*Connector, error) {
	raw, _ := json.Marshal(conf)
	c, err := New(source.Config{
		SourceCode:     code,
		AccessMethod:   "headless_browser",
		ConfigJSON:     raw,
		BrowserFetcher: fetcher,
	})
	if err != nil {
		return nil, err
	}
	return c.(*Connector), nil
}

func (c *Connector) ID() string { return c.code }

type extractedItem struct {
	ExternalID  string `json:"external_id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Summary     string `json:"summary"`
	ScoreText   string `json:"score_text"`
	Rank        int    `json:"rank"`
	Tag         string `json:"tag"`
	Pinned      bool   `json:"pinned"`
	PublishedAt string `json:"published_at"`
}

// Fetch renders the target page in a headless browser and extracts items.
func (c *Connector) Fetch(ctx context.Context, cursor source.Cursor) (source.FetchResult, error) {
	now := time.Now().UTC()
	result := source.FetchResult{FetchedAt: now, RequestCount: 1}

	extractJS := c.extractScript()
	resp, err := c.fetcher.FetchPage(ctx, browser.FetchRequest{
		URL:          c.conf.URL,
		WaitSelector: c.conf.WaitSelector,
		WaitMS:       c.conf.WaitMS,
		ScrollTimes:  c.conf.ScrollTimes,
		Cookies:      c.conf.Cookies,
		Headers:      c.conf.Headers,
		UserDataDir:  c.conf.UserDataDir,
		UserAgent:    c.ua,
		ExtractJS:    extractJS,
	})
	if err != nil {
		return result, classifyBrowserErr(err)
	}

	var rows []extractedItem
	if len(resp.Extracted) > 0 && string(resp.Extracted) != "null" {
		if err := json.Unmarshal(resp.Extracted, &rows); err != nil {
			return result, source.NewClassified(source.ErrParser, fmt.Errorf("decode headless items: %w", err))
		}
	}

	if len(rows) == 0 {
		if gateErr := detectAccessGate(resp); gateErr != nil {
			return result, gateErr
		}
		return result, source.NewClassified(source.ErrParser,
			fmt.Errorf("无头浏览器渲染 %s 成功，但未提取到条目（页面标题：%q），请检查选择器或登录态配置",
				resp.FinalURL, truncate(resp.Title, 80)))
	}

	attribution := "Headless Browser"
	if c.preset != nil && c.preset.Attribution != "" {
		attribution = c.preset.Attribution
	}

	seen := map[string]bool{}
	items := make([]source.RawItem, 0, minInt(len(rows), c.conf.Limit))
	for i, row := range rows {
		if len(items) >= c.conf.Limit {
			break
		}
		title := strings.TrimSpace(row.Title)
		if title == "" || isBoilerplateTitle(title) {
			continue
		}
		link := strings.TrimSpace(row.URL)
		if link == "" {
			link = resp.FinalURL
		}
		dedupeKey := strings.ToLower(title)
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true

		rank := row.Rank
		if rank <= 0 {
			rank = i + 1
		}
		score := parseHeatScore(row.ScoreText)
		if score <= 0 {
			score = float64(maxInt(len(rows)-i, 1))
		}
		extID := strings.TrimSpace(row.ExternalID)
		if extID == "" {
			sum := sha256.Sum256([]byte(c.code + "|" + title))
			extID = c.code + ":" + hex.EncodeToString(sum[:12])
		}
		summary := truncate(strings.TrimSpace(row.Summary), 500)
		pub := parseFlexibleTime(row.PublishedAt)

		meta := map[string]any{
			"rank":         rank,
			"fetch_method": "headless_browser",
			"preset":       c.conf.Preset,
			"page_url":     resp.FinalURL,
			"attribution":  attribution,
		}
		if row.Tag != "" {
			meta["hot_tag"] = row.Tag
		}
		if row.Pinned {
			meta["pinned"] = true
		}
		if row.ScoreText != "" {
			meta["score_text"] = row.ScoreText
		}

		items = append(items, source.RawItem{
			ExternalID:  extID,
			Title:       title,
			URL:         link,
			Summary:     summary,
			Language:    c.conf.Language,
			PublishedAt: pub,
			Metrics: map[string]float64{
				"score": score,
				"rank":  float64(rank),
			},
			Metadata: meta,
		})
	}

	if len(items) == 0 {
		return result, source.NewClassified(source.ErrParser,
			fmt.Errorf("提取结果过滤后为空（%s）", resp.FinalURL))
	}

	result.Items = items
	next := source.Cursor{
		"last_fetch_at": now.Format(time.RFC3339),
		"fetch_method":  "headless_browser",
		"preset":        c.conf.Preset,
		"item_count":    len(items),
	}
	result.NextCursor = &next
	return result, nil
}

// HealthCheck probes whether the page renders and yields items.
func (c *Connector) HealthCheck(ctx context.Context) source.HealthResult {
	start := time.Now()
	res, err := c.Fetch(ctx, nil)
	lat := time.Since(start).Milliseconds()
	if err == nil {
		return source.HealthResult{
			Status:    "healthy",
			LatencyMS: lat,
			Message:   fmt.Sprintf("无头浏览器采集正常（%d 条）", len(res.Items)),
		}
	}
	status := "delayed"
	switch source.KindOf(err) {
	case source.ErrRateLimited:
		status = "rate_limited"
	case source.ErrAuthRequired:
		status = "auth_required"
	case source.ErrParser:
		status = "parser_error"
	case source.ErrInvalidConfig:
		status = "disabled"
	}
	return source.HealthResult{Status: status, LatencyMS: lat, Message: err.Error()}
}

func (c *Connector) extractScript() string {
	// If operator provided custom CSS selectors, use the generic rule extractor
	// even when attached to an existing source code.
	if strings.TrimSpace(c.conf.ItemSelector) != "" {
		return buildGenericExtractJS(
			c.conf.ItemSelector,
			c.conf.TitleSelector,
			c.conf.LinkSelector,
			c.conf.SummarySelector,
			c.conf.ScoreSelector,
			c.conf.TimeSelector,
		)
	}
	if c.preset != nil && c.preset.ExtractJS != "" {
		return c.preset.ExtractJS
	}
	return buildGenericExtractJS(
		c.conf.ItemSelector,
		c.conf.TitleSelector,
		c.conf.LinkSelector,
		c.conf.SummarySelector,
		c.conf.ScoreSelector,
		c.conf.TimeSelector,
	)
}

func classifyBrowserErr(err error) error {
	if errors.Is(err, browser.ErrBrowserNotFound) {
		return source.NewClassified(source.ErrInvalidConfig, err)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return source.NewClassified(source.ErrTimeout, err)
	}
	return source.NewClassified(source.ErrNetwork, err)
}

func isBoilerplateTitle(title string) bool {
	if len([]rune(title)) < 2 {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(title))
	switch lower {
	case "首页", "登录", "注册", "登录/注册", "查看更多", "更多", "热搜", "热搜榜",
		"我的", "下载", "帮助", "反馈", "关于我们", "隐私政策", "用户协议", "广告":
		return true
	}
	return false
}

func detectAccessGate(resp *browser.FetchResponse) error {
	if resp == nil {
		return nil
	}
	urlLower := strings.ToLower(resp.FinalURL)
	titleLower := strings.ToLower(resp.Title)
	bodyLower := strings.ToLower(resp.BodyText)
	combined := urlLower + "\n" + titleLower + "\n" + bodyLower

	// Check explicit anti-bot / human-verification challenges first.
	// Note: bare "验证码" is intentionally excluded because Chinese SMS login
	// pages ("获取验证码" / "验证码登录") are normal login walls, not CAPTCHAs.
	captchaSignals := []string{
		"/unhuman", "captcha", "verify you are human", "just a moment", "security check",
		"安全验证", "人机验证", "滑动验证", "请完成验证", "行为验证", "点选验证",
	}
	for _, sig := range captchaSignals {
		if strings.Contains(combined, sig) {
			needLogin := strings.Contains(urlLower, "need_login=true") ||
				strings.Contains(urlLower, "/signin") ||
				strings.Contains(urlLower, "/login") ||
				strings.Contains(bodyLower, "登录后")
			msg := fmt.Sprintf("页面触发站点人机/安全验证（%s），系统遵守规范未执行绕过；请降低采集频率、配置个人 Cookie/Chrome Profile，或改用免登录热榜源（如微博热搜、百度热搜、抖音热榜、36氪）", resp.FinalURL)
			if needLogin {
				msg = fmt.Sprintf("站点要求登录并触发安全验证（%s），未执行绕过；请在「配置时机与方式 → 无头浏览器 / 采集方式」填写个人 Cookie 或本机 Chrome Profile 目录，或改用微博热搜/百度热搜/抖音热榜/36氪等免登录热榜源", resp.FinalURL)
			}
			return &source.ClassifiedError{
				Kind:       source.ErrRateLimited,
				Message:    msg,
				RetryAfter: 30 * time.Minute,
				Err:        errors.New("verification gate encountered"),
			}
		}
	}

	loginURLSignals := []string{
		"/signin", "/login", "passport.weibo", "passport.", "need_login=true",
	}
	for _, sig := range loginURLSignals {
		if strings.Contains(urlLower, sig) {
			return &source.ClassifiedError{
				Kind:    source.ErrAuthRequired,
				Message: fmt.Sprintf("页面跳转至登录页（%s），需登录后才能查看；请在后台该数据源的「无头浏览器 / 采集方式」中填写个人 Cookie 或本机 Chrome Profile 目录", resp.FinalURL),
				Err:     errors.New("login required"),
			}
		}
	}

	loginTextSignals := []string{
		"扫码登录", "请先登录", "登录后查看", "登录后推荐", "请您登录后", "登录即可", "账号登录", "手机号登录",
	}
	for _, sig := range loginTextSignals {
		if strings.Contains(bodyLower, sig) || strings.Contains(titleLower, sig) {
			return &source.ClassifiedError{
				Kind:    source.ErrAuthRequired,
				Message: fmt.Sprintf("页面需要登录才能查看完整内容（%s），请在后台该数据源的「无头浏览器 / 采集方式」中填写个人 Cookie 或本机 Chrome Profile 目录", resp.FinalURL),
				Err:     errors.New("login required"),
			}
		}
	}
	return nil
}

var numUnitRE = regexp.MustCompile(`(?i)([\d,]+(?:\.\d+)?)\s*(亿|万|w|k|m)?`)

// parseHeatScore converts localized score strings such as "123.4万", "2.1亿",
// "45,678 热度", or "12.5k" into numeric values.
func parseHeatScore(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	m := numUnitRE.FindStringSubmatch(raw)
	if len(m) < 2 {
		return 0
	}
	numStr := strings.ReplaceAll(m[1], ",", "")
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0
	}
	switch strings.ToLower(m[2]) {
	case "亿":
		return val * 1e8
	case "万", "w":
		return val * 1e4
	case "m":
		return val * 1e6
	case "k":
		return val * 1e3
	default:
		return val
	}
}

var timeLayouts = []string{
	time.RFC3339,
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006/01/02 15:04:05",
	"2006/01/02",
}

func parseFlexibleTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, raw); err == nil {
			u := t.UTC()
			return &u
		}
	}
	return nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
