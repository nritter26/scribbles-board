// Package notify delivers board notifications to ntfy and Telegram. Both
// channels are configured from settings stored in SQLite, so they can be turned
// on or off from the UI without restarting; the environment only seeds the
// first values.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"scribbles/internal/store"
)

// Setting keys. They are part of the stored schema even though they live in
// the generic settings table.
const (
	KeyNtfyEnabled    = "notify_ntfy_enabled"
	KeyNtfyURL        = "notify_ntfy_url"
	KeyNtfyTopic      = "notify_ntfy_topic"
	KeyNtfyEvents     = "notify_ntfy_events"
	KeyTelegramOn     = "notify_telegram_enabled"
	KeyTelegramToken  = "notify_telegram_token"
	KeyTelegramChatID = "notify_telegram_chat_id"
	KeyTelegramEvents = "notify_telegram_events"
)

// DefaultEventKinds are the notification kinds the board can send.
var DefaultEventKinds = []string{"job.succeeded", "job.failed", "job.group", "worker.offline", "job.queued", "reminder",
	"gpu.temperature", "node.notready", "battery.low", "artifact.failed"}

// EventLabels maps a kind to a readable label for the settings UI.
var EventLabels = map[string]string{
	"job.succeeded":   "Training finished",
	"job.failed":      "Training failed",
	"job.group":       "Sweep group finished",
	"worker.offline":  "Worker offline",
	"job.queued":      "Job stuck queued",
	"reminder":        "Due-date reminders",
	"gpu.temperature": "GPU temperature over threshold",
	"node.notready":   "Kubernetes node NotReady",
	"battery.low":     "Edge battery below threshold",
	"artifact.failed": "Artifact upload failed",
}

const (
	defaultNtfyEvents     = "job.failed,job.group,worker.offline,job.queued,reminder"
	defaultTelegramEvents = "job.succeeded,job.failed"
)

// Settings is the resolved notification configuration.
type Settings struct {
	NtfyEnabled     bool
	NtfyURL         string
	NtfyTopic       string
	NtfyEvents      []string
	TelegramEnabled bool
	TelegramToken   string
	TelegramChatID  string
	TelegramEvents  []string
	NtfySubscribe   bool
}

// Load reads the notification settings, falling back to the supplied defaults
// when a key has never been saved.
type Loader interface {
	GetSetting(ctx context.Context, key, def string) (string, error)
}

// Load resolves the stored settings. The env values are only defaults here;
// the UI writes the same keys.
func Load(ctx context.Context, store Loader, envNtfyURL, envNtfyTopic, envToken, envChatID string) Settings {
	get := func(key, def string) string {
		v, err := store.GetSetting(ctx, key, def)
		if err != nil || strings.TrimSpace(v) == "" {
			return def
		}
		return strings.TrimSpace(v)
	}
	s := Settings{
		NtfyEnabled:     get(KeyNtfyEnabled, "0") == "1",
		NtfyURL:         get(KeyNtfyURL, envNtfyURL),
		NtfyTopic:       get(KeyNtfyTopic, envNtfyTopic),
		NtfyEvents:      splitList(get(KeyNtfyEvents, defaultNtfyEvents)),
		TelegramEnabled: get(KeyTelegramOn, "0") == "1",
		TelegramToken:   get(KeyTelegramToken, envToken),
		TelegramChatID:  get(KeyTelegramChatID, envChatID),
		TelegramEvents:  splitList(get(KeyTelegramEvents, defaultTelegramEvents)),
		NtfySubscribe:   get(KeyNtfySubscribe, "0") == "1",
	}
	return s
}

// NtfyReady reports whether the ntfy channel has the minimum configuration.
func (s Settings) NtfyReady() bool {
	return s.NtfyURL != "" && s.NtfyTopic != ""
}

// TelegramReady reports whether the Telegram channel has the minimum
// configuration.
func (s Settings) TelegramReady() bool {
	return s.TelegramToken != "" && s.TelegramChatID != ""
}

// Subscribes reports whether an event list includes kind. It is exported for
// the settings page.
func Subscribes(events []string, kind string) bool { return wants(events, kind) }

// wants reports whether a channel subscribed to kind.
func wants(events []string, kind string) bool {
	for _, e := range events {
		e = strings.TrimSpace(e)
		if e == "all" || e == kind {
			return true
		}
	}
	return false
}

// Notifier sends notifications to the enabled channels.
type Notifier struct {
	store  Loader
	logger *log.Logger
	env    Settings

	HTTP *http.Client
	// TelegramBase is overridable for tests and self-hosted Bot API proxies.
	TelegramBase string
}

// New builds a notifier. The env values are used only when a setting has never
// been saved, which keeps existing deployments working.
func New(st Loader, logger *log.Logger, envURL, envTopic, envToken, envChatID string) *Notifier {
	if logger == nil {
		logger = log.Default()
	}
	return &Notifier{
		store:        st,
		logger:       logger,
		env:          Settings{NtfyURL: envURL, NtfyTopic: envTopic, TelegramToken: envToken, TelegramChatID: envChatID},
		HTTP:         &http.Client{Timeout: 10 * time.Second},
		TelegramBase: "https://api.telegram.org",
	}
}

// Settings resolves the current configuration.
func (n *Notifier) Settings(ctx context.Context) Settings {
	return Load(ctx, n.store, n.env.NtfyURL, n.env.NtfyTopic, n.env.TelegramToken, n.env.TelegramChatID)
}

// Enabled reports whether kind goes to at least one configured channel.
func (n *Notifier) Enabled(ctx context.Context, kind string) bool {
	s := n.Settings(ctx)
	if s.NtfyEnabled && s.NtfyReady() && wants(s.NtfyEvents, kind) {
		return true
	}
	return s.TelegramEnabled && s.TelegramReady() && wants(s.TelegramEvents, kind)
}

// Send delivers a notification asynchronously safe: errors are logged, never
// returned, because notifications must not fail a job update.
func (n *Notifier) Send(ctx context.Context, kind, title, body, tags string) {
	s := n.Settings(ctx)
	if s.NtfyEnabled && s.NtfyReady() && wants(s.NtfyEvents, kind) {
		if err := n.sendNtfy(ctx, s, title, body, tags); err != nil {
			n.logger.Printf("ntfy: %v", err)
		}
	}
}

// SendReport delivers a training summary to Telegram only. ntfy keeps the
// short event alerts; the bot is the report channel, so it never mirrors an
// ntfy notification.
func (n *Notifier) SendReport(ctx context.Context, kind, report string) {
	s := n.Settings(ctx)
	if !s.TelegramEnabled || !s.TelegramReady() || !wants(s.TelegramEvents, kind) {
		return
	}
	if err := n.sendTelegramText(ctx, s, report); err != nil {
		n.logger.Printf("telegram report: %v", err)
	}
}

// Test sends one message to a channel regardless of the enabled toggle, using
// the stored configuration. It is used by the settings page test button.
func (n *Notifier) Test(ctx context.Context, channel string) error {
	s := n.Settings(ctx)
	switch channel {
	case "ntfy":
		if !s.NtfyReady() {
			return fmt.Errorf("set the ntfy server URL and topic first")
		}
		return n.sendNtfy(ctx, s, "Scribbles Board test", "Notifications are configured correctly.", "test_tube")
	case "telegram":
		if !s.TelegramReady() {
			return fmt.Errorf("set the Telegram bot token and chat id first")
		}
		return n.sendTelegram(ctx, s, "Scribbles Board test", "Notifications are configured correctly.")
	default:
		return fmt.Errorf("unknown channel %q", channel)
	}
}

func (n *Notifier) sendNtfy(ctx context.Context, s Settings, title, body, tags string) error {
	target := strings.TrimRight(s.NtfyURL, "/") + "/" + url.PathEscape(s.NtfyTopic)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewBufferString(body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", title)
	if tags != "" {
		req.Header.Set("Tags", tags)
	}
	resp, err := n.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ntfy answered %d", resp.StatusCode)
	}
	return nil
}

func (n *Notifier) sendTelegram(ctx context.Context, s Settings, title, body string) error {
	return n.sendTelegramText(ctx, s, title+"\n\n"+body)
}

// sendTelegramText sends one plain-text message. Telegram rejects messages
// over 4096 characters, so long reports are truncated on a rune boundary.
func (n *Notifier) sendTelegramText(ctx context.Context, s Settings, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("empty message")
	}
	if runes := []rune(text); len(runes) > 4000 {
		text = string(runes[:3997]) + "…"
	}
	payload := map[string]any{
		"chat_id":                  s.TelegramChatID,
		"text":                     text,
		"disable_web_page_preview": true,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(n.TelegramBase, "/") + "/bot" + s.TelegramToken + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("telegram answered %d", resp.StatusCode)
	}
	return nil
}

func splitList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// Seed writes the environment values for keys that have never been saved, so
// the settings page starts with the deployment defaults instead of blanks. It
// never enables a channel.
func Seed(ctx context.Context, st *store.Store, envURL, envTopic, envToken, envChatID string) error {
	values := map[string]string{
		KeyNtfyURL:        envURL,
		KeyNtfyTopic:      envTopic,
		KeyNtfyEvents:     defaultNtfyEvents,
		KeyNtfyEnabled:    "0",
		KeyTelegramToken:  envToken,
		KeyTelegramChatID: envChatID,
		KeyTelegramEvents: defaultTelegramEvents,
		KeyTelegramOn:     "0",
	}
	for key, value := range values {
		if existing, err := st.GetSetting(ctx, key, ""); err != nil || existing != "" {
			continue
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		if err := st.SetSetting(ctx, key, value); err != nil {
			return err
		}
	}
	return nil
}

// MaskSecret hides a token in the UI while keeping enough to recognize it.
func MaskSecret(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if len(v) <= 8 {
		return "••••"
	}
	return v[:4] + "…" + v[len(v)-4:]
}

// ntfy subscription. Polling the JSON endpoint is the supported way to read a
// topic without a long-lived stream; the board polls on a timer.

// KeyNtfySubscribe enables receiving messages from the configured topic.
const KeyNtfySubscribe = "notify_ntfy_subscribe"

// Message is one ntfy publication.
type Message struct {
	ID       string   `json:"id"`
	Time     int64    `json:"time"`
	Event    string   `json:"event"`
	Topic    string   `json:"topic"`
	Title    string   `json:"title"`
	Message  string   `json:"message"`
	Tags     []string `json:"tags"`
	Priority int      `json:"priority"`
}

// Subscribe polls the configured ntfy topic. since accepts a duration such as
// "10m" or "all"; an empty value reads everything still cached by the server.
func (n *Notifier) Subscribe(ctx context.Context, since string) ([]Message, error) {
	s := n.Settings(ctx)
	if !s.NtfyReady() {
		return nil, fmt.Errorf("set the ntfy server URL and topic first")
	}
	target := strings.TrimRight(s.NtfyURL, "/") + "/" + url.PathEscape(s.NtfyTopic) + "/json?poll=1"
	if strings.TrimSpace(since) != "" {
		target += "&since=" + url.QueryEscape(since)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := n.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ntfy answered %d", resp.StatusCode)
	}
	dec := json.NewDecoder(resp.Body)
	var out []Message
	for {
		var msg Message
		if err := dec.Decode(&msg); err != nil {
			if err == io.EOF {
				break
			}
			return out, err
		}
		if msg.Event == "" || msg.Event == "message" {
			if msg.ID != "" {
				out = append(out, msg)
			}
		}
	}
	return out, nil
}
