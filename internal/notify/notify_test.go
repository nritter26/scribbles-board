package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type fakeLoader struct{ values map[string]string }

func (f fakeLoader) GetSetting(_ context.Context, key, def string) (string, error) {
	if v, ok := f.values[key]; ok {
		return v, nil
	}
	return def, nil
}

func TestLoadDefaultsKeepChannelsOff(t *testing.T) {
	s := Load(context.Background(), fakeLoader{}, "http://192.168.1.121:8091", "", "", "")
	if s.NtfyEnabled || s.TelegramEnabled {
		t.Fatal("channels must default to off")
	}
	if s.NtfyURL != "http://192.168.1.121:8091" {
		t.Fatalf("NtfyURL = %q", s.NtfyURL)
	}
	if !wants(s.NtfyEvents, "job.failed") || wants(s.NtfyEvents, "job.succeeded") {
		t.Fatalf("ntfy default events = %v", s.NtfyEvents)
	}
	if !wants(s.TelegramEvents, "job.succeeded") {
		t.Fatalf("telegram should notify when training finishes, events = %v", s.TelegramEvents)
	}
}

func TestLoadStoredSettingsOverrideEnv(t *testing.T) {
	loader := fakeLoader{values: map[string]string{
		KeyNtfyEnabled:    "1",
		KeyNtfyURL:        "http://ntfy.local:8091",
		KeyNtfyTopic:      "ai",
		KeyNtfyEvents:     "job.succeeded,all",
		KeyTelegramOn:     "1",
		KeyTelegramToken:  "123:abc",
		KeyTelegramChatID: "42",
	}}
	s := Load(context.Background(), loader, "http://env", "envtopic", "envtoken", "envchat")
	if !s.NtfyEnabled || s.NtfyURL != "http://ntfy.local:8091" || s.NtfyTopic != "ai" {
		t.Fatalf("ntfy = %+v", s)
	}
	if !s.TelegramEnabled || s.TelegramToken != "123:abc" || s.TelegramChatID != "42" {
		t.Fatalf("telegram = %+v", s)
	}
	if !s.NtfyReady() || !s.TelegramReady() {
		t.Fatal("both channels should be ready")
	}
	if !wants(s.NtfyEvents, "reminder") || !wants(s.NtfyEvents, "anything") {
		t.Fatalf("events = %v", s.NtfyEvents)
	}
}

func TestSendRespectsEnabledChannelsAndKinds(t *testing.T) {
	var mu sync.Mutex
	var ntfyCalls, telegramCalls int
	var ntfyTitle string
	var telegramText string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/bot"):
			telegramCalls++
			var payload struct {
				ChatID string `json:"chat_id"`
				Text   string `json:"text"`
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &payload)
			if payload.ChatID != "42" {
				t.Errorf("chat_id = %q", payload.ChatID)
			}
			telegramText = payload.Text
		default:
			ntfyCalls++
			ntfyTitle = r.Header.Get("Title")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	loader := fakeLoader{values: map[string]string{
		KeyNtfyEnabled:    "1",
		KeyNtfyURL:        srv.URL,
		KeyNtfyTopic:      "ai",
		KeyNtfyEvents:     "job.failed",
		KeyTelegramOn:     "1",
		KeyTelegramToken:  "123:abc",
		KeyTelegramChatID: "42",
		KeyTelegramEvents: "job.succeeded",
	}}
	n := New(loader, nil, "", "", "", "")
	n.TelegramBase = srv.URL

	if err := n.Test(t.Context(), "ntfy"); err != nil {
		t.Fatalf("ntfy test: %v", err)
	}
	if err := n.Test(t.Context(), "telegram"); err != nil {
		t.Fatalf("telegram test: %v", err)
	}
	mu.Lock()
	if ntfyCalls != 1 || telegramCalls != 1 {
		t.Fatalf("test calls ntfy=%d telegram=%d", ntfyCalls, telegramCalls)
	}
	ntfyCalls, telegramCalls = 0, 0
	mu.Unlock()

	if !n.Enabled(t.Context(), "job.failed") || !n.Enabled(t.Context(), "job.succeeded") {
		t.Fatal("both kinds should be enabled on their channel")
	}
	if n.Enabled(t.Context(), "worker.offline") {
		t.Fatal("worker.offline is not subscribed on either channel")
	}

	// Generic events go to ntfy only; the bot is reserved for reports.
	n.Send(t.Context(), "job.succeeded", "Training finished", "#21 mnist_mlp on gtx-1650", "white_check_mark")
	mu.Lock()
	if ntfyCalls != 0 {
		t.Errorf("ntfy got a succeeded event: %d", ntfyCalls)
	}
	if telegramCalls != 0 {
		t.Errorf("telegram mirrored a generic event: %d", telegramCalls)
	}
	mu.Unlock()

	n.SendReport(t.Context(), "job.succeeded", "Scribbles Cloud — Training Report\nFinal accuracy: 94.6%")
	mu.Lock()
	if telegramCalls != 1 {
		t.Fatalf("telegram reports = %d, want 1", telegramCalls)
	}
	if !strings.Contains(telegramText, "Training Report") || !strings.Contains(telegramText, "94.6%") {
		t.Errorf("telegram report = %q", telegramText)
	}
	if ntfyCalls != 0 {
		t.Errorf("report leaked to ntfy: %d", ntfyCalls)
	}
	telegramCalls = 0
	mu.Unlock()

	// A kind the channel is not subscribed to sends nothing.
	n.SendReport(t.Context(), "worker.offline", "should not be sent")
	mu.Lock()
	if telegramCalls != 0 {
		t.Errorf("unsubscribed report sent: %d", telegramCalls)
	}
	mu.Unlock()

	n.Send(t.Context(), "job.failed", "Job failed", "#22 mnist_mlp", "rotating_light")
	mu.Lock()
	if ntfyCalls != 1 {
		t.Errorf("ntfy calls = %d, want 1", ntfyCalls)
	}
	if ntfyTitle != "Job failed" {
		t.Errorf("ntfy title = %q", ntfyTitle)
	}
	mu.Unlock()
}

func TestTestRejectsIncompleteConfig(t *testing.T) {
	n := New(fakeLoader{}, nil, "", "", "", "")
	if err := n.Test(t.Context(), "ntfy"); err == nil {
		t.Fatal("expected an error without URL/topic")
	}
	if err := n.Test(t.Context(), "telegram"); err == nil {
		t.Fatal("expected an error without token/chat id")
	}
	if err := n.Test(t.Context(), "carrier-pigeon"); err == nil {
		t.Fatal("expected an error for an unknown channel")
	}
}

func TestMaskSecret(t *testing.T) {
	if got := MaskSecret(""); got != "" {
		t.Errorf("empty = %q", got)
	}
	if got := MaskSecret("short"); got != "••••" {
		t.Errorf("short = %q", got)
	}
	got := MaskSecret("123456:ABCDEFGHIJ")
	if strings.Contains(got, "ABCDEFGHIJ") || !strings.HasPrefix(got, "1234") {
		t.Errorf("masked = %q", got)
	}
}

func TestSubscribeParsesNtfyPoll(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ai/json" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(
			"{\"id\":\"a1\",\"time\":1700000000,\"event\":\"message\",\"topic\":\"ai\",\"title\":\"T1\",\"message\":\"hello\",\"tags\":[\"warning\"],\"priority\":4}\n" +
				"{\"id\":\"\",\"event\":\"keepalive\",\"topic\":\"ai\"}\n" +
				"{\"id\":\"a2\",\"time\":1700000001,\"event\":\"message\",\"topic\":\"ai\",\"message\":\"world\"}\n"))
	}))
	defer srv.Close()

	loader := fakeLoader{values: map[string]string{
		KeyNtfyURL:   srv.URL,
		KeyNtfyTopic: "ai",
	}}
	n := New(loader, nil, "", "", "", "")
	msgs, err := n.Subscribe(t.Context(), "1700000000")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("messages = %d, want 2", len(msgs))
	}
	if msgs[0].ID != "a1" || msgs[0].Title != "T1" || msgs[0].Message != "hello" || msgs[0].Priority != 4 {
		t.Fatalf("first = %+v", msgs[0])
	}
	if len(msgs[0].Tags) != 1 || msgs[0].Tags[0] != "warning" {
		t.Fatalf("tags = %v", msgs[0].Tags)
	}
	if gotQuery != "poll=1&since=1700000000" {
		t.Fatalf("query = %q", gotQuery)
	}
}

func TestSubscribeNeedsServerAndTopic(t *testing.T) {
	n := New(fakeLoader{}, nil, "", "", "", "")
	if _, err := n.Subscribe(t.Context(), ""); err == nil {
		t.Fatal("expected an error without URL/topic")
	}
}
