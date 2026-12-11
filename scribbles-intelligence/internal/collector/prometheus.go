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

// Sample is one labeled Prometheus series sample.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// Scalar runs an instant query and returns the first finite sample.
func (c *PrometheusClient) Scalar(ctx context.Context, expr string) (float64, bool, error) {
	samples, err := c.Query(ctx, expr)
	if err != nil {
		return 0, false, err
	}
	if len(samples) == 0 {
		return 0, false, nil
	}
	return samples[0].Value, true, nil
}

// Query runs an instant query and returns every finite sample with its labels.
// Callers use the labels to split metrics per worker or per exporter.
func (c *PrometheusClient) Query(ctx context.Context, expr string) ([]Sample, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("Prometheus is not configured")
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
	var out struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []any             `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode Prometheus response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Prometheus answered %d: %s", resp.StatusCode, out.Error)
	}
	if out.Status != "success" {
		return nil, fmt.Errorf("Prometheus: %s", out.Error)
	}
	samples := make([]Sample, 0, len(out.Data.Result))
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
		samples = append(samples, Sample{Labels: r.Metric, Value: f})
	}
	return samples, nil
}
