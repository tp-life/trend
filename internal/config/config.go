// Package config loads runtime configuration from environment variables.
// Every value has a safe local-development default so the stack can be
// started with `docker compose up` without editing a config file.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is shared by the API and the collector worker.
type Config struct {
	DatabaseURL string

	HTTPAddr        string
	WebDir          string
	AdminKey        string
	APIKey          string
	AllowedOrigin   string
	RateLimitPerMin int

	WorkerCount    int
	SchedulerTick  time.Duration
	JobTimeout     time.Duration
	SourceTimeout  time.Duration
	MaxJobAttempts int
	SnapshotEvery  time.Duration
	ReportHourUTC  int
	RetentionDays  int
	LogLevel       string
	UserAgent      string
	OllamaURL      string
	OllamaModel    string

	// RadarMinHot is the minimum hot score for an event to enter the radar
	// channel without multi-item, multi-source, or rising/peak support.
	RadarMinHot float64

	GitHubToken       string
	GDELTQuery        string
	HackerNewsLimit   int
	YouTubeAPIKey     string
	MastodonHost      string
	WeiboAccessToken  string
	ZhihuAccessSecret string
	SocialToAIAPIKey  string
	ProxyURL          string
	NoProxy           string

	RSSFeeds       []string
	RSSAutoApprove bool
}

// Load reads environment variables. It returns an error only for values that
// cannot be parsed; missing values fall back to defaults.
func Load() (Config, error) {
	c := Config{
		DatabaseURL:     env("TRENDRADAR_DATABASE_URL", "postgres://localhost:5432/trendradar?sslmode=disable"),
		HTTPAddr:        env("TRENDRADAR_HTTP_ADDR", ":8080"),
		WebDir:          os.Getenv("TRENDRADAR_WEB_DIR"),
		AdminKey:        os.Getenv("TRENDRADAR_ADMIN_KEY"),
		APIKey:          os.Getenv("TRENDRADAR_API_KEY"),
		AllowedOrigin:   env("TRENDRADAR_ALLOWED_ORIGIN", "http://localhost:5173"),
		RateLimitPerMin: envInt("TRENDRADAR_RATE_LIMIT_PER_MIN", 240),
		WorkerCount:     envInt("TRENDRADAR_WORKER_COUNT", 2),
		SchedulerTick:   envDuration("TRENDRADAR_SCHEDULER_TICK", 15*time.Second),
		JobTimeout:      envDuration("TRENDRADAR_JOB_TIMEOUT", 4*time.Minute),
		SourceTimeout:   envDuration("TRENDRADAR_SOURCE_TIMEOUT", 60*time.Second),
		MaxJobAttempts:  envInt("TRENDRADAR_MAX_JOB_ATTEMPTS", 3),
		SnapshotEvery:   envDuration("TRENDRADAR_SNAPSHOT_INTERVAL", 15*time.Minute),
		ReportHourUTC:   envInt("TRENDRADAR_REPORT_HOUR_UTC", 8),
		LogLevel:        env("TRENDRADAR_LOG_LEVEL", "info"),
		UserAgent:       env("TRENDRADAR_USER_AGENT", "TrendRadar/0.1 (+https://github.com/tping/trendradar; personal research)"),
		OllamaURL:       os.Getenv("TRENDRADAR_OLLAMA_URL"),
		OllamaModel:     env("TRENDRADAR_OLLAMA_MODEL", "qwen2.5:7b"),
		RadarMinHot:     envFloat("TRENDRADAR_RADAR_MIN_HOT", 0.45),

		GitHubToken:       os.Getenv("TRENDRADAR_GITHUB_TOKEN"),
		GDELTQuery:        env("TRENDRADAR_GDELT_QUERY", "(sourcelang:english OR sourcelang:chinese)"),
		HackerNewsLimit:   envInt("TRENDRADAR_HACKERNEWS_LIMIT", 30),
		YouTubeAPIKey:     os.Getenv("TRENDRADAR_YOUTUBE_API_KEY"),
		MastodonHost:      env("TRENDRADAR_MASTODON_INSTANCE", "https://m.cmx.im"),
		WeiboAccessToken:  os.Getenv("TRENDRADAR_WEIBO_ACCESS_TOKEN"),
		ZhihuAccessSecret: os.Getenv("TRENDRADAR_ZHIHU_ACCESS_SECRET"),
		SocialToAIAPIKey:  os.Getenv("TRENDRADAR_SOCIALTOAI_API_KEY"),
		ProxyURL:          os.Getenv("TRENDRADAR_PROXY_URL"),
		NoProxy:           env("TRENDRADAR_NO_PROXY", "localhost,127.0.0.1,::1"),

		RSSFeeds:       splitCSV(os.Getenv("TRENDRADAR_RSS_FEEDS")),
		RSSAutoApprove: envBool("TRENDRADAR_RSS_AUTO_APPROVE", false),
	}

	if c.DatabaseURL == "" {
		return c, fmt.Errorf("TRENDRADAR_DATABASE_URL must not be empty")
	}
	if c.WorkerCount < 1 {
		c.WorkerCount = 1
	}
	if c.MaxJobAttempts < 1 {
		c.MaxJobAttempts = 1
	}
	if c.ReportHourUTC < 0 || c.ReportHourUTC > 23 {
		return c, fmt.Errorf("TRENDRADAR_REPORT_HOUR_UTC must be between 0 and 23")
	}
	if c.RadarMinHot < 0 {
		c.RadarMinHot = 0
	}
	if c.RadarMinHot > 1 {
		c.RadarMinHot = 1
	}
	return c, nil
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		n, err := strconv.Atoi(v)
		if err == nil {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err == nil {
			return f
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		d, err := time.ParseDuration(v)
		if err == nil {
			return d
		}
	}
	return def
}

func splitCSV(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
