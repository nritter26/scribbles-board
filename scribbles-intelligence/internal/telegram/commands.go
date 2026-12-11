package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CommandHandler answers one allow-listed command. The returned text is sent
// back to the chat by the bot.
type CommandHandler interface {
	HandleCommand(ctx context.Context, command string, args []string) (string, error)
}

// Update is the subset of a Telegram update the bot uses.
type Update struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		MessageID int64  `json:"message_id"`
		Text      string `json:"text"`
		Chat      struct {
			ID int64 `json:"id"`
		} `json:"chat"`
	} `json:"message"`
}

// Updates fetches pending messages. offset -1 asks Telegram for the last
// update, which RunCommands uses to skip a backlog after a restart.
func (c *Client) Updates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("Telegram is not configured")
	}
	seconds := int(timeout.Seconds())
	if seconds < 0 {
		seconds = 0
	}
	q := url.Values{}
	q.Set("offset", strconv.FormatInt(offset, 10))
	q.Set("timeout", strconv.Itoa(seconds))
	q.Set("limit", "20")
	q.Set("allowed_updates", `["message"]`)
	endpoint := c.BaseURL + "/bot" + c.Token + "/getUpdates?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		OK          bool     `json:"ok"`
		Description string   `json:"description"`
		Result      []Update `json:"result"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode Telegram updates: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !out.OK {
		return nil, fmt.Errorf("Telegram getUpdates %d: %s", resp.StatusCode, out.Description)
	}
	return out.Result, nil
}

// RunCommands polls until the context is cancelled. Only the configured chat id
// is accepted; all other chats are silently ignored.
func (c *Client) RunCommands(ctx context.Context, handler CommandHandler, logger *log.Logger) {
	if !c.Enabled() || handler == nil {
		return
	}
	if logger == nil {
		logger = log.Default()
	}
	offset := int64(0)
	// Skip messages that arrived while the service was offline.
	if last, err := c.Updates(ctx, -1, 0); err == nil && len(last) > 0 {
		offset = last[len(last)-1].UpdateID + 1
	}
	for {
		updates, err := c.Updates(ctx, offset, 25*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Printf("telegram commands: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, update := range updates {
			offset = update.UpdateID + 1
			c.handleUpdate(ctx, update, handler)
		}
	}
}

func (c *Client) handleUpdate(ctx context.Context, update Update, handler CommandHandler) {
	if update.Message == nil {
		return
	}
	if strconv.FormatInt(update.Message.Chat.ID, 10) != c.ChatID {
		return
	}
	command, args, ok := ParseCommand(update.Message.Text)
	if !ok {
		return
	}
	reply, err := handler.HandleCommand(ctx, command, args)
	if err != nil {
		reply = "Command failed: " + err.Error()
	}
	if strings.TrimSpace(reply) == "" {
		reply = "No data available."
	}
	if _, err := c.Send(ctx, reply); err != nil {
		// Delivery errors are surfaced by the caller's logs; command handling
		// must keep polling.
		return
	}
}

// ParseCommand extracts "/daily@mybot arg" into ("daily", ["arg"], true).
func ParseCommand(text string) (string, []string, bool) {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return "", nil, false
	}
	command := strings.TrimPrefix(fields[0], "/")
	if i := strings.Index(command, "@"); i >= 0 {
		command = command[:i]
	}
	command = strings.ToLower(command)
	if command == "" {
		return "", nil, false
	}
	return command, fields[1:], true
}
