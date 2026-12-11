package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"scribbles/internal/store"
)

// NotificationsPageView is the received-alerts page payload.
type NotificationsPageView struct {
	Messages  []store.Notification
	Enabled   bool
	Ready     bool
	ServerURL string
	Topic     string
	LastError string
}

// StartNtfySubscriber polls the configured ntfy topic when subscription is
// enabled in settings. It keeps running while the context lives and reports
// connectivity problems on the notifications page instead of spamming logs.
func (s *Server) StartNtfySubscriber(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		var lastErr string
		poll := func() {
			settings := s.notifier.Settings(ctx)
			if !settings.NtfySubscribe || !settings.NtfyReady() {
				return
			}
			since := ""
			if ts, err := s.store.LastNotificationTime(ctx); err == nil && ts != "" {
				if at, err := time.Parse(time.RFC3339, ts); err == nil {
					since = strconv.FormatInt(at.Unix(), 10)
				}
			}
			pollCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			messages, err := s.notifier.Subscribe(pollCtx, since)
			if err != nil {
				if err.Error() != lastErr {
					s.logger.Printf("ntfy subscribe: %v", err)
					lastErr = err.Error()
				}
				return
			}
			lastErr = ""
			for _, msg := range messages {
				received := time.Now().UTC().Format(time.RFC3339)
				if msg.Time > 0 {
					received = time.Unix(msg.Time, 0).UTC().Format(time.RFC3339)
				}
				if err := s.store.SaveNotification(ctx, store.Notification{
					ID: msg.ID, Source: "ntfy", Topic: msg.Topic, Title: msg.Title,
					Message: msg.Message, Tags: strings.Join(msg.Tags, ","),
					Priority: msg.Priority, ReceivedAt: received,
				}); err != nil {
					s.logger.Printf("ntfy subscribe: save %s: %v", msg.ID, err)
				}
			}
		}
		poll()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				poll()
			}
		}
	}()
}

// handleNotifications lists messages received from the subscribed topic.
func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	settings := s.notifier.Settings(r.Context())
	messages, _ := s.store.ListNotifications(r.Context(), 200)
	view := NotificationsPageView{
		Messages: messages, Enabled: settings.NtfySubscribe,
		Ready: settings.NtfyReady(), ServerURL: settings.NtfyURL, Topic: settings.NtfyTopic,
	}
	if settings.NtfySubscribe && !settings.NtfyReady() {
		view.LastError = "Subscription is on, but the ntfy server URL or topic is empty."
	}
	s.render(w, r, "notifications", "Notifications", view)
}

func (s *Server) handleNotificationsClear(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	if err := s.store.ClearNotifications(r.Context()); err != nil {
		s.errorRedirect(w, r, "/notifications", err)
		return
	}
	s.flashRedirect(w, r, "/notifications", "Received notifications cleared")
}
