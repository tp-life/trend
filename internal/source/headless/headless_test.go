package headless

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tping/trendradar/internal/browser"
	"github.com/tping/trendradar/internal/source"
)

type fakeFetcher struct {
	resp *browser.FetchResponse
	err  error
	last browser.FetchRequest
}

func (f *fakeFetcher) FetchPage(_ context.Context, req browser.FetchRequest) (*browser.FetchResponse, error) {
	f.last = req
	return f.resp, f.err
}

func TestFetchExtractsPresetItems(t *testing.T) {
	payload, _ := json.Marshal([]extractedItem{
		{Title: "AI 开源模型发布", URL: "https://s.weibo.com/weibo?q=AI", ScoreText: "128.5万", Rank: 1, Tag: "爆", Summary: "微博热搜：AI 开源模型发布"},
		{Title: "芯片国产替代进展", URL: "https://s.weibo.com/weibo?q=chip", ScoreText: "456000", Rank: 2, Tag: "热"},
	})
	ff := &fakeFetcher{
		resp: &browser.FetchResponse{
			FinalURL:  "https://s.weibo.com/top/summary",
			Title:     "微博热搜榜",
			Extracted: payload,
		},
	}
	conn, err := NewWithFetcher("weibo", Config{Preset: "weibo", Limit: 10}, ff)
	if err != nil {
		t.Fatalf("NewWithFetcher: %v", err)
	}
	res, err := conn.Fetch(context.Background(), nil)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("got %d items, want 2", len(res.Items))
	}
	if res.Items[0].Metrics["score"] != 1285000 {
		t.Fatalf("got score %v, want 1285000", res.Items[0].Metrics["score"])
	}
	if ff.last.URL != "https://s.weibo.com/top/summary" {
		t.Fatalf("unexpected url %q", ff.last.URL)
	}
}

func TestFetchDetectsLoginWallAndVerificationGate(t *testing.T) {
	loginFetcher := &fakeFetcher{
		resp: &browser.FetchResponse{
			FinalURL:  "https://www.zhihu.com/signin",
			Title:     "知乎 - 扫码登录",
			BodyText:  "请先登录查看完整热榜",
			Extracted: json.RawMessage(`[]`),
		},
	}
	conn, err := NewWithFetcher("custom_login_site", Config{Preset: "generic", URL: "https://example.com/news"}, loginFetcher)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Fetch(context.Background(), nil)
	if source.KindOf(err) != source.ErrAuthRequired {
		t.Fatalf("expected ErrAuthRequired, got %v (%v)", source.KindOf(err), err)
	}

	gateFetcher := &fakeFetcher{
		resp: &browser.FetchResponse{
			FinalURL:  "https://www.douyin.com/hot",
			Title:     "安全验证",
			BodyText:  "请完成滑动验证以继续访问",
			Extracted: json.RawMessage(`[]`),
		},
	}
	conn2, err := NewWithFetcher("douyin", Config{Preset: "douyin"}, gateFetcher)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn2.Fetch(context.Background(), nil)
	if source.KindOf(err) != source.ErrRateLimited {
		t.Fatalf("expected ErrRateLimited for verification gate, got %v (%v)", source.KindOf(err), err)
	}
	if !strings.Contains(err.Error(), "未执行绕过") {
		t.Fatalf("expected operator-facing message in error, got %q", err.Error())
	}

	// A login redirect containing SMS "获取验证码" must be classified
	// as ErrAuthRequired (login wall), not ErrRateLimited (CAPTCHA).
	smsLoginFetcher := &fakeFetcher{
		resp: &browser.FetchResponse{
			FinalURL:  "https://example.com/login?redirectPath=%2Ffeed",
			Title:     "登录",
			BodyText:  "登录后推荐更懂你的内容\n手机号登录\n+86\n获取验证码\n登录",
			Extracted: json.RawMessage(`[]`),
		},
	}
	conn3, err := NewWithFetcher("custom_sms_site", Config{Preset: "generic", URL: "https://example.com/feed"}, smsLoginFetcher)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn3.Fetch(context.Background(), nil)
	if source.KindOf(err) != source.ErrAuthRequired {
		t.Fatalf("expected ErrAuthRequired for SMS login page, got %v (%v)", source.KindOf(err), err)
	}
	if !strings.Contains(err.Error(), "Cookie") {
		t.Fatalf("expected cookie/profile guidance in error, got %q", err.Error())
	}
}

func TestParseHeatScore(t *testing.T) {
	cases := map[string]float64{
		"123.5万热度": 1235000,
		"2.5亿":     250000000,
		"12,345":   12345,
		"3.2k":     3200,
		"无数字":      0,
	}
	for in, want := range cases {
		if got := parseHeatScore(in); got != want {
			t.Errorf("parseHeatScore(%q) = %v, want %v", in, got, want)
		}
	}
}
