package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseEnvFileRespectsExistingEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := `
# Core settings
TRENDRADAR_TEST_ALPHA=from_file
export TRENDRADAR_TEST_BETA="quoted value # not comment"
TRENDRADAR_TEST_GAMMA=inline_val # trailing comment
TRENDRADAR_TEST_EXISTING=from_file
`
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRENDRADAR_TEST_EXISTING", "already_set")
	defer func() {
		_ = os.Unsetenv("TRENDRADAR_TEST_ALPHA")
		_ = os.Unsetenv("TRENDRADAR_TEST_BETA")
		_ = os.Unsetenv("TRENDRADAR_TEST_GAMMA")
	}()

	if err := parseEnvFile(envPath, true); err != nil {
		t.Fatalf("parseEnvFile: %v", err)
	}
	if got := os.Getenv("TRENDRADAR_TEST_ALPHA"); got != "from_file" {
		t.Errorf("ALPHA = %q, want from_file", got)
	}
	if got := os.Getenv("TRENDRADAR_TEST_BETA"); got != "quoted value # not comment" {
		t.Errorf("BETA = %q", got)
	}
	if got := os.Getenv("TRENDRADAR_TEST_GAMMA"); got != "inline_val" {
		t.Errorf("GAMMA = %q, want inline_val", got)
	}
	if got := os.Getenv("TRENDRADAR_TEST_EXISTING"); got != "already_set" {
		t.Errorf("EXISTING was overwritten: %q", got)
	}
}
