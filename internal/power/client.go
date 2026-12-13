// Package power talks to the ESP32-C power bridge that switches the opto
// coupler on each host. The Board never touches GPIO directly; it sends a
// small authenticated HTTP request to the bridge.
//
// Bridge contract:
//
//	GET  {base}/status            -> {"nodes":[{"name","power","reachable","last_seen","error"}]}
//	POST {base}/nodes/{name}/{action}  action = on | off | restart
//
// The status endpoint may also answer with a bare JSON array for simple
// firmware builds.
package power

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Node is one managed host as reported by the bridge.
type Node struct {
	Name      string `json:"name"`
	Power     string `json:"power"`
	Reachable bool   `json:"reachable"`
	LastSeen  string `json:"last_seen"`
	Error     string `json:"error"`
}

// Client is a minimal HTTP client for the bridge.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New builds a client with a short timeout; power commands must not hang a
// page request if the bridge is unreachable.
func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		HTTP:    &http.Client{Timeout: 6 * time.Second},
	}
}

// Enabled reports whether a bridge URL is configured.
func (c *Client) Enabled() bool { return c != nil && c.BaseURL != "" }

func (c *Client) do(ctx context.Context, method, path string) (*http.Response, error) {
	if !c.Enabled() {
		return nil, errors.New("power bridge URL is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// Status lists the nodes the bridge manages. Names configured on the Board but
// missing from the response are reported as unreachable so the page never
// hides a host.
func (c *Client) Status(ctx context.Context) ([]Node, error) {
	resp, err := c.do(ctx, http.MethodGet, "/status")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("power bridge status: %d %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var wrapped struct {
		Nodes []Node `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Nodes != nil {
		return wrapped.Nodes, nil
	}
	var list []Node
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("decode power status: %w", err)
	}
	return list, nil
}

// ValidAction reports whether the Board may send this command.
func ValidAction(action string) bool {
	switch action {
	case "on", "off", "restart":
		return true
	default:
		return false
	}
}

// Command asks the bridge to switch one node. The node name is escaped so a
// crafted path cannot reach another route.
func (c *Client) Command(ctx context.Context, node, action string) error {
	node = strings.TrimSpace(node)
	action = strings.ToLower(strings.TrimSpace(action))
	if node == "" {
		return errors.New("node name is required")
	}
	if !ValidAction(action) {
		return errors.New("action must be on, off or restart")
	}
	path := "/nodes/" + url.PathEscape(node) + "/" + action
	resp, err := c.do(ctx, http.MethodPost, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("power bridge %s %s: %d %s", node, action,
			resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
