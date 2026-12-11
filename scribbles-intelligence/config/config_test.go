package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("INTELLIGENCE_DB_PATH", filepath.Join(t.TempDir(), "state.db"))
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MLflowURL != "http://mlflow:5000" {
		t.Errorf("MLflowURL = %q", cfg.MLflowURL)
	}
	if cfg.PrometheusURL != "http://prometheus:9090" {
		t.Errorf("PrometheusURL = %q", cfg.PrometheusURL)
	}
	if cfg.LokiURL != "http://loki:3100" {
		t.Errorf("LokiURL = %q", cfg.LokiURL)
	}
	if !cfg.LLMEnabled || cfg.LLMModel != "qwen2.5-0.5b" {
		t.Errorf("LLM defaults = enabled %v model %q", cfg.LLMEnabled, cfg.LLMModel)
	}
	if cfg.PollInterval != time.Minute || cfg.FleetInterval != 6*time.Hour {
		t.Errorf("intervals = %v %v", cfg.PollInterval, cfg.FleetInterval)
	}
	if cfg.TelegramEnabled() {
		t.Error("Telegram should be disabled without credentials")
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("INTELLIGENCE_DB_PATH", filepath.Join(t.TempDir(), "state.db"))
	t.Setenv("MLFLOW_URL", "http://mlflow.internal:5000")
	t.Setenv("LLM_ENABLED", "0")
	t.Setenv("POLL_INTERVAL", "30s")
	t.Setenv("TELEGRAM_BOT_TOKEN", "token")
	t.Setenv("TELEGRAM_CHAT_ID", "42")
	t.Setenv("SCRIBBLES_API_TOKEN", "")
	t.Setenv("WORKER_TOKEN", "worker-token")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MLflowURL != "http://mlflow.internal:5000" {
		t.Errorf("MLflowURL = %q", cfg.MLflowURL)
	}
	if cfg.LLMEnabled {
		t.Error("LLM_ENABLED=0 should disable narration")
	}
	if cfg.PollInterval != 30*time.Second {
		t.Errorf("PollInterval = %v", cfg.PollInterval)
	}
	if !cfg.TelegramEnabled() || cfg.TelegramChatID != "42" {
		t.Errorf("Telegram config = %+v", cfg)
	}
	if cfg.ScribblesToken != "worker-token" {
		t.Errorf("token fallback = %q", cfg.ScribblesToken)
	}
}

func TestParseClock(t *testing.T) {
	h, m, err := ParseClock("08:15")
	if err != nil || h != 8 || m != 15 {
		t.Fatalf("ParseClock = %d %d %v", h, m, err)
	}
	if _, _, err := ParseClock("25:00"); err == nil {
		t.Error("expected invalid time error")
	}
}

func TestParseWeekly(t *testing.T) {
	day, clock, err := ParseWeekly("Mon 08:00")
	if err != nil {
		t.Fatal(err)
	}
	if day != time.Monday || clock != [2]int{8, 0} {
		t.Errorf("ParseWeekly = %v %v", day, clock)
	}
	if _, _, err := ParseWeekly("Funday 08:00"); err == nil {
		t.Error("expected invalid weekday error")
	}
}

func TestValidateRejectsFastPolling(t *testing.T) {
	cfg := Config{
		ScribblesURL: "http://scribbles:8181",
		DBPath:       filepath.Join(t.TempDir(), "state.db"),
		PollInterval: time.Second,
		Timezone:     "UTC",
		DailyAt:      "08:00",
		WeeklyAt:     "Mon 08:00",
	}
	if err := cfg.Validate(); err == nil {
		t.Error("expected poll interval validation error")
	}
}
