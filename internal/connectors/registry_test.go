package connectors

import "testing"

func TestDefaultRegistryContainsP0AndP1Sources(t *testing.T) {
	r := Default()
	for _, code := range []string{
		"rss", "hackernews", "github", "gdelt",
		"wikipedia", "youtube", "mastodon", "weibo", "zhihu",
		"douyin", "xiaohongshu", "baidu_hot",
		"weibo_socialtoai", "zhihu_socialtoai", "douyin_socialtoai", "xiaohongshu_socialtoai",
		"36kr", "ifanr", "ithome", "sspai", "solidot", "infoq_cn",
		"oschina", "tmtpost", "geekpark", "leiphone",
		"people_cn", "xinhua", "chinanews",
	} {
		if _, ok := r[code]; !ok {
			t.Errorf("registry is missing %q", code)
		}
	}
}
