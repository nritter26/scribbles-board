// Package loki reads log lines from a Loki HTTP API for the board's log view.
package loki

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Client queries a Loki server.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// New builds a client with a short timeout.
func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		HTTP:    &http.Client{Timeout: 8 * time.Second},
	}
}

// Entry is one log line with its stream labels.
type Entry struct {
	Timestamp time.Time
	Line      string
	Labels    map[string]string
}

// LabelsText renders stream labels as key=value pairs.
func (e Entry) LabelsText() string {
	if len(e.Labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(e.Labels))
	for k := range e.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+e.Labels[k])
	}
	return strings.Join(parts, " ")
}

// Query runs a range query over the last since duration and returns the
// newest lines first.
func (c *Client) Query(ctx context.Context, query string, limit int, since time.Duration) ([]Entry, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("Loki is not configured; set BOARD_LINK_LOKI or the integration URL")
	}
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("a LogQL query is required")
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	if since <= 0 {
		since = time.Hour
	}
	end := time.Now()
	start := end.Add(-since)
	q := url.Values{}
	q.Set("query", query)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("direction", "backward")
	q.Set("start", strconv.FormatInt(start.UnixNano(), 10))
	q.Set("end", strconv.FormatInt(end.UnixNano(), 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.BaseURL+"/loki/api/v1/query_range?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Stream map[string]string `json:"stream"`
				Values [][]string        `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode Loki response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Loki answered %d: %s", resp.StatusCode, out.Error)
	}
	if out.Status != "success" {
		return nil, fmt.Errorf("Loki: %s", out.Error)
	}
	var entries []Entry
	for _, stream := range out.Data.Result {
		for _, pair := range stream.Values {
			if len(pair) != 2 {
				continue
			}
			ns, err := strconv.ParseInt(pair[0], 10, 64)
			if err != nil {
				continue
			}
			entries = append(entries, Entry{
				Timestamp: time.Unix(0, ns).UTC(),
				Line:      pair[1],
				Labels:    stream.Stream,
			})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Timestamp.After(entries[j].Timestamp) })
	if len(entries) > limit {
		entries = entries[:limit]
	}
	return entries, nil
}

// QueryForJob builds the default line-filter query used when a job card opens
// the log view. Loki labels vary by deployment, so this searches every stream
// for the job id instead of assuming a label schema.
func QueryForJob(jobID string) string {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return `{job=~".+"}`
	}
	return `{job=~".+"} |= "` + strings.ReplaceAll(jobID, `"`, `\"`) + `"`
}
