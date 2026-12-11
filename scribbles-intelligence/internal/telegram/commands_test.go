package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseCommand(t *testing.T) {
	cases := map[string]string{
		"/daily":           "daily",
		"/compare@bot 1 2": "compare",
		" /STATUS ":        "status",
	}
	for input, want := range cases {
		got, _, ok := ParseCommand(input)
		if !ok || got != want {
			t.Errorf("ParseCommand(%q) = %q %v", input, got, ok)
		}
	}
	if _, _, ok := ParseCommand("hello"); ok {
		t.Error("plain text should not parse as a command")
	}
}

type handlerFunc func(context.Context, string, []string) (string, error)

func (f handlerFunc) HandleCommand(ctx context.Context, command string, args []string) (string, error) {
	return f(ctx, command, args)
}

func TestHandleUpdateAllowlistedChat(t *testing.T) {
	var gotText string
	var called bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		gotText = body.Text
		if body.ChatID != "42" {
			t.Errorf("chat = %q", body.ChatID)
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
	}))
	defer srv.Close()
	c := New("t", "42", 5*time.Second)
	c.BaseURL = srv.URL
	update := Update{UpdateID: 1, Message: &struct {
		MessageID int64  `json:"message_id"`
		Text      string `json:"text"`
		Chat      struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	}{Text: "/daily", Chat: struct {
		ID int64 `json:"id"`
	}{ID: 42}}}
	update.Message.Chat.ID = 42
	c.handleUpdate(context.Background(), update, handlerFunc(func(_ context.Context, command string, args []string) (string, error) {
		called = true
		if command != "daily" {
			t.Errorf("command = %q", command)
		}
		return "Daily report body", nil
	}))
	if !called || !strings.Contains(gotText, "Daily report body") {
		t.Errorf("called=%v text=%q", called, gotText)
	}
}

func TestHandleUpdateIgnoresOtherChat(t *testing.T) {
	called := false
	c := New("t", "42", time.Second)
	update := Update{Message: &struct {
		MessageID int64  `json:"message_id"`
		Text      string `json:"text"`
		Chat      struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	}{Text: "/status", Chat: struct {
		ID int64 `json:"id"`
	}{ID: 99}}}
	c.handleUpdate(context.Background(), update, handlerFunc(func(context.Context, string, []string) (string, error) {
		called = true
		return "x", nil
	}))
	if called {
		t.Error("command from a non-allowlisted chat was handled")
	}
}
