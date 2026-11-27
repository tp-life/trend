// Package connectors wires the concrete source adapters into a registry. It
// exists as a separate package so the shared source contract stays free of
// imports from its implementations.
package connectors

import (
	"fmt"

	"github.com/tping/trendradar/internal/source"
	"github.com/tping/trendradar/internal/source/baidu"
	"github.com/tping/trendradar/internal/source/gdelt"
	"github.com/tping/trendradar/internal/source/github"
	"github.com/tping/trendradar/internal/source/hackernews"
	"github.com/tping/trendradar/internal/source/mastodon"
	"github.com/tping/trendradar/internal/source/restricted"
	"github.com/tping/trendradar/internal/source/rss"
	"github.com/tping/trendradar/internal/source/socialtoai"
	"github.com/tping/trendradar/internal/source/weibo"
	"github.com/tping/trendradar/internal/source/wikipedia"
	"github.com/tping/trendradar/internal/source/youtube"
	"github.com/tping/trendradar/internal/source/zhihu"
)

// Registry maps a stable source code to its connector factory.
type Registry map[string]source.Factory

// rssPublisherCodes share the RSS/Atom parser but keep independent source
// rows, authorization decisions, schedules and health records. This matters
// because publisher terms must be reviewed per site.
var rssPublisherCodes = []string{
	"36kr", "ifanr", "ithome", "sspai", "solidot", "infoq_cn",
	"oschina", "tmtpost", "geekpark", "leiphone",
	"people_cn", "xinhua", "chinanews",
}

// Default returns the P0 connectors, the P1 connectors and the domestic
// publisher feeds. Every registered code must have a matching source row.
func Default() Registry {
	r := Registry{
		"rss":        rss.New,
		"github":     github.New,
		"gdelt":      gdelt.New,
		"hackernews": hackernews.New,
		"wikipedia":  wikipedia.New,
		"youtube":    youtube.New,
		"mastodon":   mastodon.New,
		"weibo":      weibo.New,
		"zhihu":      zhihu.New,
		"baidu_hot":  baidu.New,
		// Paid third-party provider alternatives. These use the provider's
		// documented JSON API, not platform scraping.
		"weibo_socialtoai":       socialtoai.New,
		"zhihu_socialtoai":       socialtoai.New,
		"douyin_socialtoai":      socialtoai.New,
		"xiaohongshu_socialtoai": socialtoai.New,
		// P2 platforms without an authorized public hot-list API. These
		// connectors refuse to collect instead of scraping.
		"douyin":      restricted.New,
		"xiaohongshu": restricted.New,
	}
	for _, code := range rssPublisherCodes {
		r[code] = rss.New
	}
	return r
}

// Build constructs a connector or returns a descriptive error.
func (r Registry) Build(code string, cfg source.Config) (source.Connector, error) {
	factory, ok := r[code]
	if !ok {
		return nil, fmt.Errorf("no connector registered for source %q", code)
	}
	cfg.SourceCode = code
	c, err := factory(cfg)
	if err != nil {
		return nil, fmt.Errorf("build %s connector: %w", code, err)
	}
	return c, nil
}

// Codes returns the registered source codes (used for diagnostics).
func (r Registry) Codes() []string {
	out := make([]string, 0, len(r))
	for code := range r {
		out = append(out, code)
	}
	return out
}
