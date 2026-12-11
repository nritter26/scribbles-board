// Package config loads the intelligence service settings from the environment.
// Every value has a safe home-lab default so a container can start with only
// the API and Telegram credentials supplied.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the complete runtime configuration.
type Config struct {
	ScribblesURL     string
	ScribblesToken   string
	MLflowURL        string
	PrometheusURL    string
	LokiURL          string
	LlamaSwapURL     string
	LLMModel         string
	LLMEnabled       bool
	TelegramToken    string
	TelegramChatID   string
	TelegramCommands bool

	DBPath         string
	PollInterval   time.Duration
	DailyAt        string
	WeeklyAt       string
	FleetInterval  time.Duration
	Timezone       string
	HTTPAddr       string
	LogTailLines   int
	RequestTimeout time.Duration
}

// Defaults are the values used when the environment does not override them.
const (
	DefaultScribblesURL  = "http://192.168.1.121:8181"
	DefaultMLflowURL     = "http://mlflow:5000"
	DefaultPrometheusURL = "http://prometheus:9090"
	DefaultLokiURL       = "http://loki:3100"
	DefaultLlamaSwapURL  = "http://192.168.1.121:11435"
	DefaultLLMModel      = "qwen2.5-0.5b"
	DefaultDBPath        = "./data/intelligence.db"
)

// Load reads the environment. It does not require credentials: collectors and
// Telegram report each become unavailable individually.
func Load() (Config, error) {
	cfg := Config{
		ScribblesURL:     env("SCRIBBLES_API_URL", DefaultScribblesURL),
		ScribblesToken:   firstEnv("SCRIBBLES_API_TOKEN", "WORKER_TOKEN"),
		MLflowURL:        env("MLFLOW_URL", DefaultMLflowURL),
		PrometheusURL:    env("PROMETHEUS_URL", DefaultPrometheusURL),
		LokiURL:          env("LOKI_URL", DefaultLokiURL),
		LlamaSwapURL:     env("LLAMA_SWAP_URL", DefaultLlamaSwapURL),
		LLMModel:         env("LLM_MODEL", DefaultLLMModel),
		LLMEnabled:       boolEnv("LLM_ENABLED", true),
		TelegramToken:    strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		TelegramChatID:   strings.TrimSpace(os.Getenv("TELEGRAM_CHAT_ID")),
		TelegramCommands: boolEnv("TELEGRAM_COMMANDS", false),
		DBPath:           env("INTELLIGENCE_DB_PATH", DefaultDBPath),
		DailyAt:          env("DAILY_AT", "08:00"),
		WeeklyAt:         env("WEEKLY_AT", "Mon 08:00"),
		Timezone:         env("TIMEZONE", "UTC"),
		HTTPAddr:         env("HTTP_ADDR", ":8090"),
	}

	var err error
	if cfg.PollInterval, err = durationEnv("POLL_INTERVAL", time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.FleetInterval, err = durationEnv("FLEET_INTERVAL", 6*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.RequestTimeout, err = durationEnv("REQUEST_TIMEOUT", 15*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.LogTailLines, err = intEnv("LOG_TAIL_LINES", 80); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate rejects values that would make the scheduler spin or silently stop
// reporting.
func (c Config) Validate() error {
	if strings.TrimSpace(c.ScribblesURL) == "" {
		return fmt.Errorf("SCRIBBLES_API_URL is required")
	}
	if c.PollInterval < 5*time.Second {
		return fmt.Errorf("POLL_INTERVAL must be at least 5s")
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return fmt.Errorf("TIMEZONE %q: %w", c.Timezone, err)
	}
	if _, _, err := ParseClock(c.DailyAt); err != nil {
		return fmt.Errorf("DAILY_AT: %w", err)
	}
	if _, _, err := ParseWeekly(c.WeeklyAt); err != nil {
		return fmt.Errorf("WEEKLY_AT: %w", err)
	}
	if err := os.MkdirAll(dirOf(c.DBPath), 0o755); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	return nil
}

// Location resolves the configured report timezone.
func (c Config) Location() *time.Location {
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// TelegramEnabled reports whether reports can be delivered.
func (c Config) TelegramEnabled() bool {
	return c.TelegramToken != "" && c.TelegramChatID != ""
}

// ParseClock parses a 24-hour HH:MM value.
func ParseClock(v string) (hour, minute int, err error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, 0, fmt.Errorf("time is empty")
	}
	t, err := time.Parse("15:04", v)
	if err != nil {
		return 0, 0, fmt.Errorf("want HH:MM, got %q", v)
	}
	return t.Hour(), t.Minute(), nil
}

// ParseWeekly parses "Mon 08:00" (weekday is case-insensitive).
func ParseWeekly(v string) (time.Weekday, [2]int, error) {
	fields := strings.Fields(strings.TrimSpace(v))
	if len(fields) != 2 {
		return 0, [2]int{}, fmt.Errorf("want \"Mon 08:00\", got %q", v)
	}
	day, err := parseWeekday(fields[0])
	if err != nil {
		return 0, [2]int{}, err
	}
	hour, minute, err := ParseClock(fields[1])
	if err != nil {
		return 0, [2]int{}, err
	}
	return day, [2]int{hour, minute}, nil
}

func parseWeekday(v string) (time.Weekday, error) {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(v, d.String()[:3]) || strings.EqualFold(v, d.String()) {
			return d, nil
		}
	}
	return 0, fmt.Errorf("unknown weekday %q", v)
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func firstEnv(keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

func boolEnv(key string, fallback bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return d, nil
}

func intEnv(key string, fallback int) (int, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return n, nil
}

func dirOf(path string) string {
	if i := strings.LastIndexAny(path, "/\\"); i >= 0 {
		return path[:i]
	}
	return "."
}
