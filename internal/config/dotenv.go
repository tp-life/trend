package config

import (
	"bufio"
	"os"
	"strings"
)

// loadDotEnv loads key=value pairs from the first existing env file into the
// current process environment without overriding variables already set in the
// environment (so CLI overrides and Docker Compose environment blocks always win).
//
// Search order:
//  1. TRENDRADAR_ENV_FILE (if explicitly set; missing file returns an error)
//  2. .env
//  3. .env.native (legacy fallback for older setups)
func loadDotEnv() error {
	if explicit := strings.TrimSpace(os.Getenv("TRENDRADAR_ENV_FILE")); explicit != "" {
		return parseEnvFile(explicit, true)
	}
	for _, candidate := range []string{".env", ".env.native"} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return parseEnvFile(candidate, false)
		}
	}
	return nil
}

func parseEnvFile(path string, mustExist bool) error {
	f, err := os.Open(path)
	if err != nil {
		if !mustExist && os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		if key == "" {
			continue
		}
		val := parseEnvValue(strings.TrimSpace(line[eq+1:]))
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
	return scanner.Err()
}

func parseEnvValue(raw string) string {
	if len(raw) >= 2 {
		if (raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'') {
			unq := raw[1 : len(raw)-1]
			if raw[0] == '"' {
				unq = strings.ReplaceAll(unq, `\"`, `"`)
				unq = strings.ReplaceAll(unq, `\n`, "\n")
			}
			return unq
		}
	}
	// Strip inline comments (# ...) only when preceded by whitespace in unquoted values.
	for i := 1; i < len(raw); i++ {
		if raw[i] == '#' && (raw[i-1] == ' ' || raw[i-1] == '\t') {
			return strings.TrimSpace(raw[:i])
		}
	}
	return raw
}
