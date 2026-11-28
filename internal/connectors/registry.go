// Package connectors wires the concrete zero-authentication source adapters
// into a registry. It exists as a separate package so the shared source
// contract stays free of imports from its implementations.
package connectors

import (
	"fmt"

	"github.com/tping/trendradar/internal/source"
	"github.com/tping/trendradar/internal/source/baidu"
	"github.com/tping/trendradar/internal/source/hackernews"
	"github.com/tping/trendradar/internal/source/headless"
	"github.com/tping/trendradar/internal/source/rss"
)

// Registry maps a stable source code to its connector factory.
type Registry map[string]source.Factory

// rssPublisherCodes share the RSS/Atom parser while keeping independent source
// rows, schedules, and health records.
var rssPublisherCodes = []string{
	"chinanews", "xinhua", "thepaper",
	"36kr", "tmtpost", "ithome", "infoq_cn",
	"bbc_world", "bbc_tech", "cnbc", "techcrunch",
}

// Default returns the curated zero-authentication mainstream news and hot-list
// connectors. Any source with access_method="headless_browser" or "rss" is also
// routed automatically in Build so custom user-added sources work seamlessly.
func Default() Registry {
	r := Registry{
		"rss":        rss.New,
		"hackernews": hackernews.New,
		"baidu_hot":  baidu.New,
		"weibo":      headless.New,
		"douyin":     headless.New,
	}
	for _, code := range rssPublisherCodes {
		r[code] = rss.New
	}
	return r
}

// Build constructs a connector or returns a descriptive error. Sources whose
// access_method is "headless_browser" or "rss" are routed directly to the
// unified headless browser or RSS connector so both built-in platforms and
// user-defined news sources work seamlessly without authentication keys.
func (r Registry) Build(code string, cfg source.Config) (source.Connector, error) {
	cfg.SourceCode = code
	switch cfg.AccessMethod {
	case "headless_browser":
		c, err := headless.New(cfg)
		if err != nil {
			return nil, fmt.Errorf("build %s headless connector: %w", code, err)
		}
		return c, nil
	case "rss":
		c, err := rss.New(cfg)
		if err != nil {
			return nil, fmt.Errorf("build %s rss connector: %w", code, err)
		}
		return c, nil
	}
	factory, ok := r[code]
	if !ok {
		return nil, fmt.Errorf("no connector registered for source %q", code)
	}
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
