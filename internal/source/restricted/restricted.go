// Package restricted registers P2 platforms that do not currently have an
// authorized public hot-list API available to this project. The connector
// never scrapes: it returns an explicit auth_required error until an operator
// supplies official credentials or a licensed feed and a dedicated adapter is
// implemented.
package restricted

import (
	"context"
	"fmt"

	"github.com/tping/trendradar/internal/source"
)

var reasons = map[string]string{
	"douyin":      "official hot-list access requires an approved Douyin Open Platform app and data permission; no verified endpoint/credentials are configured",
	"xiaohongshu": "Xiaohongshu exposes no official public hot-list API; use a licensed data provider with explicit permission",
}

// Connector is a deliberately non-collecting placeholder.
type Connector struct {
	code   string
	reason string
}

// New builds the placeholder for a registered P2 source code.
func New(cfg source.Config) (source.Connector, error) {
	reason, ok := reasons[cfg.SourceCode]
	if !ok {
		reason = "this source has no authorized connector"
	}
	return &Connector{code: cfg.SourceCode, reason: reason}, nil
}

func (c *Connector) ID() string { return c.code }

// Fetch refuses to collect. Registering the source documents the authorization
// state without silently falling back to browser scraping.
func (c *Connector) Fetch(context.Context, source.Cursor) (source.FetchResult, error) {
	return source.FetchResult{}, source.NewClassified(source.ErrAuthRequired,
		fmt.Errorf("%s is restricted: %s", c.code, c.reason))
}

func (c *Connector) HealthCheck(context.Context) source.HealthResult {
	return source.HealthResult{Status: "auth_required", Message: c.reason}
}
