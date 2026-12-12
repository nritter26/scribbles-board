package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"scribbles/internal/loki"
)

// LogsView is the logs page payload.
type LogsView struct {
	BaseURL string
	Query   string
	Range   string
	JobID   string
	Entries []loki.Entry
	Error   string
}

var logRanges = map[string]time.Duration{
	"15m": 15 * time.Minute,
	"1h":  time.Hour,
	"6h":  6 * time.Hour,
	"24h": 24 * time.Hour,
	"7d":  7 * 24 * time.Hour,
}

// handleLogs renders recent Loki lines. The query comes from the log view form
// or from a job id, so a job's logs open with a matching line filter.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	q := r.URL.Query()
	view := LogsView{
		BaseURL: s.cfg.LinkLoki,
		Query:   strings.TrimSpace(q.Get("q")),
		Range:   strings.TrimSpace(q.Get("range")),
		JobID:   strings.TrimSpace(q.Get("job")),
	}
	if view.Query == "" {
		view.Query = loki.QueryForJob(view.JobID)
	}
	if _, ok := logRanges[view.Range]; !ok {
		view.Range = "1h"
	}
	limit := 200
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 1000 {
		limit = n
	}
	entries, err := loki.New(s.cfg.LokiBase()).Query(
		r.Context(),
							 view.Query,
						  limit,
						  logRanges[view.Range],
	)
	if err != nil {
		view.Error = err.Error()
	} else {
		view.Entries = entries
	}
	s.render(w, r, "logs", "Logs", view)
}

// logTime formats a log line timestamp for the table.
func logTime(t time.Time) string {
	return t.UTC().Format("15:04:05.000")
}
