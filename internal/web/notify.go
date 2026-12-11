package web

import (
	"context"
	"strconv"
	"time"

	"scribbles/internal/store"
)

// StartReminders runs the optional due-date reminder loop. Reminders are sent
// through the same notifier as job alerts, so enabling ntfy in settings is all
// that is needed.
func (s *Server) StartReminders(ctx context.Context) {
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
	if s.notifier == nil || !s.notifier.Enabled(ctx, "reminder") {
		return
	}
	today := store.Today()
	items, err := s.store.ListDue(ctx, today)
	if err != nil {
		return
	}
	for _, it := range items {
		if it.CompletedAt != nil {
			continue
		}
		key := "ntfy_sent_" + strconv.FormatInt(it.ID, 10)
		last, _ := s.store.GetSetting(ctx, key, "")
		if last == today {
			continue
		}
		due := ""
		if it.DueDate != nil {
			due = " (due " + *it.DueDate + ")"
		}
		s.notifier.Send(ctx, "reminder", "Moscovy reminder", it.Key()+": "+it.Title+due, "warning")
		_ = s.store.SetSetting(ctx, key, today)
	}
}
