package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"scribbles/internal/store"
)

// StartReminders runs the optional ntfy due-date reminder loop.
func (s *Server) StartReminders(ctx context.Context) {
	if s.cfg.NtfyURL == "" || s.cfg.NtfyTopic == "" {
		return
	}
	go func() {
		s.sendReminders(ctx)
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.sendReminders(ctx)
			}
		}
	}()
}

func (s *Server) sendReminders(ctx context.Context) {
	today := store.Today()
	items, err := s.store.ListDue(ctx, today)
	if err != nil {
		return
	}
	base := strings.TrimRight(s.cfg.NtfyURL, "/")
	target := base + "/" + url.PathEscape(s.cfg.NtfyTopic)
	client := &http.Client{Timeout: 10 * time.Second}
	for _, it := range items {
		if it.CompletedAt != nil {
			continue
		}
		key := fmt.Sprintf("ntfy_sent_%d", it.ID)
		last, _ := s.store.GetSetting(ctx, key, "")
		if last == today {
			continue
		}
		due := ""
		if it.DueDate != nil {
			due = " (due " + *it.DueDate + ")"
		}
		body := fmt.Sprintf("%s: %s%s", it.Key(), it.Title, due)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewBufferString(body))
		if err != nil {
			return
		}
		req.Header.Set("Title", "Moscovy reminder")
		req.Header.Set("Tags", "warning")
		resp, err := client.Do(req)
		if err != nil {
			s.logger.Printf("ntfy: %v", err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			_ = s.store.SetSetting(ctx, key, today)
		}
	}
}
