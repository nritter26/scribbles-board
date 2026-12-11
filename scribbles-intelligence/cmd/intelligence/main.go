// Command intelligence runs the Scribbles training intelligence service.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"scribbles-intelligence/config"
	"scribbles-intelligence/internal/collector"
	"scribbles-intelligence/internal/dashboard"
	"scribbles-intelligence/internal/llm"
	"scribbles-intelligence/internal/scheduler"
	"scribbles-intelligence/internal/state"
	"scribbles-intelligence/internal/telegram"
)

func main() {
	logger := log.New(os.Stdout, "intelligence ", log.LstdFlags|log.LUTC)
	cfg, err := config.Load()
	if err != nil {
		logger.Fatalf("config: %v", err)
	}
	store, err := state.Open(cfg.DBPath)
	if err != nil {
		logger.Fatalf("state: %v", err)
	}
	defer store.Close()

	collectors := collector.New(collector.Options{
		ScribblesURL: cfg.ScribblesURL, ScribblesToken: cfg.ScribblesToken,
		MLflowURL: cfg.MLflowURL, PrometheusURL: cfg.PrometheusURL, LokiURL: cfg.LokiURL,
		HTTPTimeout: cfg.RequestTimeout, LogTailLines: cfg.LogTailLines,
	})
	narrator := llm.New(cfg.LlamaSwapURL, cfg.LLMModel, cfg.LLMEnabled, 20*time.Second)
	// Long polling holds the request for 25s, so the client timeout must be
	// longer than the poll timeout.
	bot := telegram.New(cfg.TelegramToken, cfg.TelegramChatID, 40*time.Second)
	if !bot.Enabled() {
		logger.Printf("Telegram is not configured; reports will be skipped. Set TELEGRAM_BOT_TOKEN and TELEGRAM_CHAT_ID.")
	}
	if !narrator.Enabled {
		logger.Printf("LLM narration is disabled; reports use deterministic analysis.")
	}
	sched := scheduler.New(cfg, store, scheduler.NewCollectorSource(collectors), narrator, bot, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		if err := sched.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Printf("scheduler stopped: %v", err)
		}
	}()
	if cfg.TelegramCommands && bot.Enabled() {
		go bot.RunCommands(ctx, sched, logger)
		logger.Printf("Telegram commands enabled for chat %s", cfg.TelegramChatID)
	}

	handler := dashboard.New(dashboard.CollectorSource{Collector: collectors})
	mux := http.NewServeMux()
	mux.Handle("/", handler)
	mux.Handle("/dashboard", handler)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"status":          "ok",
			"time":            time.Now().UTC().Format(time.RFC3339),
			"reports_sent":    sched.Stats().Reports.Load(),
			"errors":          sched.Stats().Errors.Load(),
			"telegram":        bot.Enabled(),
			"llm":             narrator.Enabled,
			"mlflow":          cfg.MLflowURL,
			"prometheus":      cfg.PrometheusURL,
			"loki":            cfg.LokiURL,
			"report_timezone": cfg.Timezone,
			"daily_at":        cfg.DailyAt,
			"weekly_at":       cfg.WeeklyAt,
		})
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, "# HELP scribbles_intelligence_reports_total Reports delivered.\n")
		fmt.Fprintf(w, "# TYPE scribbles_intelligence_reports_total counter\nscribbles_intelligence_reports_total %d\n", sched.Stats().Reports.Load())
		fmt.Fprintf(w, "# HELP scribbles_intelligence_errors_total Scheduler errors.\n")
		fmt.Fprintf(w, "# TYPE scribbles_intelligence_errors_total counter\nscribbles_intelligence_errors_total %d\n", sched.Stats().Errors.Load())
		fmt.Fprintf(w, "# HELP scribbles_intelligence_last_report_timestamp_seconds Unix time of the last delivery.\n")
		fmt.Fprintf(w, "# TYPE scribbles_intelligence_last_report_timestamp_seconds gauge\nscribbles_intelligence_last_report_timestamp_seconds %d\n", sched.Stats().LastSent.Load())
	})

	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		logger.Printf("dashboard listening on %s (dashboard, /healthz, /metrics)", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatalf("http: %v", err)
		}
	}()

	<-ctx.Done()
	logger.Printf("shutting down")
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}
