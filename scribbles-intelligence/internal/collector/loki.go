package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// LokiClient reads log lines for report context.
type LokiClient struct {
	BaseURL string
	HTTP    *http.Client
}

// QueryRange runs a LogQL range query over the last since duration, returning
// lines newest first.
func (c *LokiClient) QueryRange(ctx context.Context, query string, limit int, since time.Duration) ([]string, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("Loki is not configured")
	}
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("a LogQL query is required")
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if since <= 0 {
		since = 24 * time.Hour
	}
	end := time.Now()
	start := end.Add(-since)
	q := url.Values{}
	q.Set("query", query)
	q.Set("limit", strconv.Itoa(limit))
	q.Set("direction", "backward")
	q.Set("start", strconv.FormatInt(start.UnixNano(), 10))
	q.Set("end", strconv.FormatInt(end.UnixNano(), 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/loki/api/v1/query_range?"+q.Encode(), nil)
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
				Values [][]string `json:"values"`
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
	type line struct {
		ns  int64
		raw string
	}
	var lines []line
	for _, stream := range out.Data.Result {
		for _, pair := range stream.Values {
			if len(pair) != 2 {
				continue
			}
			ns, err := strconv.ParseInt(pair[0], 10, 64)
			if err != nil {
				continue
			}
			lines = append(lines, line{ns: ns, raw: pair[1]})
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].ns > lines[j].ns })
	if len(lines) > limit {
		lines = lines[:limit]
	}
	result := make([]string, 0, len(lines))
	for _, l := range lines {
		result = append(result, SanitizeLogLine(l.raw))
	}
	return result, nil
}

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

// SanitizeLogLine removes control characters, ANSI escapes and pathological
// lines before logs are shown to an LLM.
func SanitizeLogLine(v string) string {
	v = ansiPattern.ReplaceAllString(v, "")
	var b strings.Builder
	for _, r := range v {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(' ')
		case unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	v = strings.Join(strings.Fields(b.String()), " ")
	if len(v) > 500 {
		v = v[:500] + "…"
	}
	return v
}

// QueryForJob filters every stream for the job id, because Loki label schemas
// differ between deployments.
func QueryForJob(jobID string) string {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return `{job=~".+"}`
	}
	return `{job=~".+"} |= "` + strings.ReplaceAll(jobID, `"`, `\"`) + `"`
}
