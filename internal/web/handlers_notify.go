package web

import (
	"errors"
	"net/http"
	"strings"

	"scribbles/internal/notify"
)

var errBadChannel = errors.New("unknown notification channel")

// handleNotificationSettings saves one notification channel. Both channels are
// optional and off by default; the form only writes the keys it owns.
func (s *Server) handleNotificationSettings(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	channel := strings.ToLower(strings.TrimSpace(r.PostFormValue("channel")))
	enabled := r.PostFormValue("enabled") != ""
	events := filterEventKinds(r.PostForm["events"])
	eventsValue := strings.Join(events, ",")

	ctx := r.Context()
	set := func(key, value string) {
		if err := s.store.SetSetting(ctx, key, value); err != nil {
			s.logger.Printf("settings: %s: %v", key, err)
		}
	}
	switch channel {
	case "ntfy":
		url := strings.TrimSpace(r.PostFormValue("ntfy_url"))
		topic := strings.TrimSpace(r.PostFormValue("ntfy_topic"))
		set(notify.KeyNtfyURL, url)
		set(notify.KeyNtfyTopic, topic)
		set(notify.KeyNtfyEvents, eventsValue)
		set(notify.KeyNtfyEnabled, boolSetting(enabled && url != "" && topic != ""))
		set(notify.KeyNtfySubscribe, boolSetting(r.PostFormValue("subscribe") != "" && url != "" && topic != ""))
		s.flashRedirect(w, r, "/settings", "Notifications updated")
	case "telegram":
		current := s.notifier.Settings(ctx).TelegramToken
		token := strings.TrimSpace(r.PostFormValue("telegram_token"))
		switch {
		case r.PostFormValue("clear_token") != "":
			set(notify.KeyTelegramToken, "")
		case token != "" && token != notify.MaskSecret(current):
			set(notify.KeyTelegramToken, token)
		}
		chatID := strings.TrimSpace(r.PostFormValue("telegram_chat_id"))
		set(notify.KeyTelegramChatID, chatID)
		set(notify.KeyTelegramEvents, eventsValue)
		readyToken := token != "" || (current != "" && r.PostFormValue("clear_token") == "")
		set(notify.KeyTelegramOn, boolSetting(enabled && readyToken && chatID != ""))
		s.flashRedirect(w, r, "/settings", "Notifications updated")
	default:
		s.errorRedirect(w, r, "/settings", errBadChannel)
	}
}

// handleNotificationTest sends one test message to a channel, ignoring its
// enabled toggle but using the stored configuration.
func (s *Server) handleNotificationTest(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	channel := strings.ToLower(strings.TrimSpace(r.PostFormValue("channel")))
	if err := s.notifier.Test(r.Context(), channel); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	s.flashRedirect(w, r, "/settings", "Test notification sent via "+channel)
}

func boolSetting(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// filterEventKinds keeps only known event kinds, in the canonical order.
func filterEventKinds(values []string) []string {
	seen := map[string]bool{}
	for _, v := range values {
		seen[v] = true
	}
	var out []string
	for _, kind := range notify.DefaultEventKinds {
		if seen[kind] {
			out = append(out, kind)
		}
	}
	return out
}
