// Package telegram delivers reports through the Telegram Bot API.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"scribbles-intelligence/internal/reporter"
)

// Client sends plain-text messages.
type Client struct {
	Token   string
	ChatID  string
	BaseURL string
	HTTP    *http.Client
}

// New builds a client. BaseURL is overridable for tests.
func New(token, chatID string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Client{
		Token: strings.TrimSpace(token), ChatID: strings.TrimSpace(chatID),
		BaseURL: "https://api.telegram.org",
		HTTP:    &http.Client{Timeout: timeout},
	}
}

// Enabled reports whether credentials are present.
func (c *Client) Enabled() bool {
	return c != nil && c.Token != "" && c.ChatID != ""
}

// Send delivers a report, splitting messages under Telegram's 4096-rune
// limit. It returns the last message id.
func (c *Client) Send(ctx context.Context, text string) (int64, error) {
	if !c.Enabled() {
		return 0, fmt.Errorf("Telegram is not configured")
	}
	chunks := reporter.SplitMessage(text, 4000)
	if len(chunks) == 0 {
		return 0, fmt.Errorf("report is empty")
	}
	var last int64
	for _, chunk := range chunks {
		id, err := c.sendOne(ctx, chunk)
		if err != nil {
			return last, err
		}
		last = id
	}
	return last, nil
}

func (c *Client) sendOne(ctx context.Context, text string) (int64, error) {
	payload, _ := json.Marshal(map[string]any{
		"chat_id": c.ChatID,
		"text":    text,
	})
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			c.BaseURL+"/bot"+c.Token+"/sendMessage", bytes.NewReader(payload))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return 0, err
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		var out struct {
			OK          bool   `json:"ok"`
			Description string `json:"description"`
			Result      struct {
				MessageID int64 `json:"message_id"`
			} `json:"result"`
			Parameters struct {
				RetryAfter int `json:"retry_after"`
			} `json:"parameters"`
		}
		_ = json.Unmarshal(raw, &out)
		if resp.StatusCode == http.StatusTooManyRequests {
			wait := out.Parameters.RetryAfter
			if wait <= 0 || wait > 30 {
				wait = 1
			}
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(time.Duration(wait) * time.Second):
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || !out.OK {
			msg := strings.TrimSpace(out.Description)
			if msg == "" {
				msg = strings.TrimSpace(string(raw))
			}
			return 0, fmt.Errorf("Telegram answered %d: %s", resp.StatusCode, truncate(msg, 200))
		}
		return out.Result.MessageID, nil
	}
	return 0, fmt.Errorf("Telegram rate limit persisted")
}

func truncate(v string, n int) string {
	if len(v) <= n {
		return v
	}
	return v[:n]
}
