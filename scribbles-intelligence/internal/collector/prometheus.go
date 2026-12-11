package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// PrometheusClient queries a Prometheus-compatible API.
type PrometheusClient struct {
	BaseURL string
	HTTP    *http.Client
}

// Scalar runs an instant query and returns the first finite sample.
func (c *PrometheusClient) Scalar(ctx context.Context, expr string) (float64, bool, error) {
	if c == nil || c.BaseURL == "" {
		return 0, false, fmt.Errorf("Prometheus is not configured")
	}
	endpoint := c.BaseURL + "/api/v1/query?query=" + url.QueryEscape(expr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, false, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	var out struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, false, fmt.Errorf("decode Prometheus response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, false, fmt.Errorf("Prometheus answered %d: %s", resp.StatusCode, out.Error)
	}
	if out.Status != "success" {
		return 0, false, fmt.Errorf("Prometheus: %s", out.Error)
	}
	for _, r := range out.Data.Result {
		if len(r.Value) != 2 {
			continue
		}
		raw, ok := r.Value[1].(string)
		if !ok {
			continue
		}
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil || f != f {
			continue
		}
		return f, true, nil
	}
	return 0, false, nil
}
