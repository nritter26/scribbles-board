// Package prometheus is a tiny client for the instant query API used by the
// minimal cluster dashboard.
package prometheus

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client queries a Prometheus-compatible HTTP API.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// New builds a client with a short timeout suitable for a dashboard.
func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		HTTP:    &http.Client{Timeout: 5 * time.Second},
	}
}

// Sample is one vector element.
type Sample struct {
	Labels map[string]string
	Value  float64
}

type apiResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Value  []any             `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// Query runs an instant query and returns its samples.
func (c *Client) Query(ctx context.Context, expr string) ([]Sample, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("prometheus is not configured")
	}
	endpoint := c.BaseURL + "/api/v1/query?query=" + url.QueryEscape(expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out apiResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode prometheus response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("prometheus answered %d: %s", resp.StatusCode, out.Error)
	}
	if out.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s", out.Error)
	}
	samples := make([]Sample, 0, len(out.Data.Result))
	for _, r := range out.Data.Result {
		v, ok := parseValue(r.Value)
		if !ok {
			continue
		}
		samples = append(samples, Sample{Labels: r.Metric, Value: v})
	}
	return samples, nil
}

// RangeQuery runs a query_range and flattens the returned values in time
// order. Use it for one series at a time, such as a single GPU's history.
func (c *Client) RangeQuery(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]Sample, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("prometheus is not configured")
	}
	endpoint := c.BaseURL + "/api/v1/query_range?query=" + url.QueryEscape(expr) +
		"&start=" + strconv.FormatInt(start.Unix(), 10) +
		"&end=" + strconv.FormatInt(end.Unix(), 10) +
		"&step=" + strconv.FormatInt(int64(step.Seconds()), 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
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
				Metric map[string]string `json:"metric"`
				Values [][]any           `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode prometheus range response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || out.Status != "success" {
		return nil, fmt.Errorf("prometheus range query failed: %s", out.Error)
	}
	samples := make([]Sample, 0, len(out.Data.Result))
	for _, r := range out.Data.Result {
		for _, pair := range r.Values {
			v, ok := parseValue(pair)
			if !ok {
				continue
			}
			samples = append(samples, Sample{Labels: r.Metric, Value: v})
		}
	}
	return samples, nil
}

// Scalar returns the first sample value. ok is false when the query returned
// no series, which is normal for an absent exporter.
func (c *Client) Scalar(ctx context.Context, expr string) (value float64, ok bool, err error) {
	samples, err := c.Query(ctx, expr)
	if err != nil {
		return 0, false, err
	}
	if len(samples) == 0 {
		return 0, false, nil
	}
	return samples[0].Value, true, nil
}

// parseValue reads the [unix, "value"] pair Prometheus returns. NaN is
// reported as not ok so the UI can say "no data".
func parseValue(v []any) (float64, bool) {
	if len(v) != 2 {
		return 0, false
	}
	raw, ok := v[1].(string)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	if f != f { // NaN
		return 0, false
	}
	return f, true
}
