package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSendSplitsLongReports(t *testing.T) {
	var messages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botTOKEN/sendMessage" {
			t.Errorf("path = %s", r.URL.Path)
		}
		var body struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.ChatID != "42" {
			t.Errorf("chat = %q", body.ChatID)
		}
		messages = append(messages, body.Text)
		json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "result": map[string]any{"message_id": len(messages)},
		})
	}))
	defer srv.Close()
	c := New("TOKEN", "42", 5*time.Second)
	c.BaseURL = srv.URL
	id, err := c.Send(context.Background(), strings.Repeat("report line\n", 1000))
	if err != nil {
		t.Fatal(err)
	}
	if id != int64(len(messages)) || len(messages) < 2 {
		t.Fatalf("id=%d messages=%d", id, len(messages))
	}
	for _, m := range messages {
		if len([]rune(m)) > 4000 {
			t.Errorf("message too long: %d", len([]rune(m)))
		}
	}
}

func TestSendRetriesRateLimit(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			json.NewEncoder(w).Encode(map[string]any{
				"ok": false, "description": "Too Many Requests",
				"parameters": map[string]any{"retry_after": 0},
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 9}})
	}))
	defer srv.Close()
	c := New("t", "1", 5*time.Second)
	c.BaseURL = srv.URL
	id, err := c.Send(context.Background(), "hello report")
	if err != nil {
		t.Fatal(err)
	}
	if id != 9 || calls.Load() != 2 {
		t.Errorf("id=%d calls=%d", id, calls.Load())
	}
}

func TestSendErrors(t *testing.T) {
	if _, err := New("", "1", time.Second).Send(context.Background(), "x"); err == nil {
		t.Error("expected unconfigured error")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "chat not found"})
	}))
	defer srv.Close()
	c := New("t", "bad", time.Second)
	c.BaseURL = srv.URL
	if _, err := c.Send(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "chat not found") {
		t.Errorf("err = %v", err)
	}
}
