package connectors

import (
	"encoding/json"
	"testing"

	"github.com/tping/trendradar/internal/source"
)

func TestDefaultRegistryContainsCuratedZeroAuthSources(t *testing.T) {
	r := Default()
	for _, code := range []string{
		"chinanews", "xinhua", "thepaper",
		"36kr", "tmtpost", "ithome", "infoq_cn",
		"baidu_hot", "weibo", "douyin",
		"bbc_world", "bbc_tech", "cnbc", "techcrunch",
		"hackernews",
	} {
		if _, ok := r[code]; !ok {
			t.Errorf("registry is missing curated zero-auth source %q", code)
		}
	}
	for _, removed := range []string{
		"youtube", "weibo_socialtoai", "zhihu_socialtoai", "douyin_socialtoai", "xiaohongshu_socialtoai",
		"zhihu", "xiaohongshu", "wikipedia", "github", "gdelt", "mastodon",
	} {
		if _, ok := r[removed]; ok {
			t.Errorf("registry should not contain removed auth/noisy source %q", removed)
		}
	}
}

func TestRegistryBuildsHeadlessAndRSSForCustomAndBuiltInSources(t *testing.T) {
	r := Default()
	c, err := r.Build("weibo", source.Config{
		AccessMethod: "headless_browser",
		ConfigJSON:   json.RawMessage(`{"preset":"weibo"}`),
	})
	if err != nil {
		t.Fatalf("build builtin headless weibo: %v", err)
	}
	if c.ID() != "weibo" {
		t.Fatalf("got id %q, want weibo", c.ID())
	}

	custom, err := r.Build("custom_tech_site", source.Config{
		AccessMethod: "headless_browser",
		ConfigJSON:   json.RawMessage(`{"url":"https://example.com/news","item_selector":"article"}`),
	})
	if err != nil {
		t.Fatalf("build custom headless source: %v", err)
	}
	if custom.ID() != "custom_tech_site" {
		t.Fatalf("got id %q, want custom_tech_site", custom.ID())
	}

	customRSS, err := r.Build("custom_news_rss", source.Config{
		AccessMethod: "rss",
		ConfigJSON:   json.RawMessage(`{"feeds":["https://example.com/rss.xml"]}`),
	})
	if err != nil {
		t.Fatalf("build custom rss source: %v", err)
	}
	if customRSS == nil {
		t.Fatal("expected non-nil rss connector")
	}
}
