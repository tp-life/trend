package database

import (
	"strings"
	"testing"
)

func TestRenderInitSQLIncludesAllMigrations(t *testing.T) {
	sqlText, err := RenderInitSQL("trendradar")
	if err != nil {
		t.Fatalf("RenderInitSQL failed: %v", err)
	}
	for _, marker := range []string{
		"CREATE TABLE IF NOT EXISTS schema_migrations",
		"0001_init.sql",
		"0007_headless_browser_and_schedule.sql",
		"headless_browser",
		"COMMIT;",
	} {
		if !strings.Contains(sqlText, marker) {
			t.Errorf("RenderInitSQL output missing %q", marker)
		}
	}
}
