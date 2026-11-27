package restricted

import (
	"context"
	"strings"
	"testing"

	"github.com/tping/trendradar/internal/source"
)

func TestRestrictedConnectorNeverScrapes(t *testing.T) {
	connector, err := New(source.Config{SourceCode: "douyin"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = connector.Fetch(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "auth_required") {
		t.Fatalf("expected auth_required, got %v", err)
	}
	if got := connector.HealthCheck(context.Background()); got.Status != "auth_required" {
		t.Fatalf("expected auth_required health, got %+v", got)
	}
}
