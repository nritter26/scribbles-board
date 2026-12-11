package collector

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// MetricHistory loads the step/value history for one MLflow metric key. The
// dashboard uses it for the two relevant training curves.
func (c *MLflowClient) MetricHistory(ctx context.Context, runID, key string) ([]MetricPoint, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("MLflow is not configured")
	}
	q := "/api/2.0/mlflow/metrics/get-history?run_id=" + url.QueryEscape(runID) +
		"&metric_key=" + url.QueryEscape(key) + "&max_results=500"
	var out struct {
		Metrics []struct {
			Key       string  `json:"key"`
			Value     float64 `json:"value"`
			Timestamp int64   `json:"timestamp"`
			Step      int     `json:"step"`
		} `json:"metrics"`
	}
	if err := c.decode(ctx, http.MethodGet, q, nil, &out); err != nil {
		return nil, err
	}
	points := make([]MetricPoint, 0, len(out.Metrics))
	for _, m := range out.Metrics {
		points = append(points, MetricPoint{Key: m.Key, Step: m.Step, Value: m.Value, TS: timeFromMillis(m.Timestamp)})
	}
	sort.SliceStable(points, func(i, j int) bool { return points[i].Step < points[j].Step })
	return points, nil
}

// PickMetricKeys chooses one loss and one accuracy key from the run's latest
// values, without assuming a fixed logging convention.
func PickMetricKeys(run MLflowRun) (lossKey, accKey string) {
	for _, m := range run.Metrics {
		key := strings.ToLower(m.Key)
		if lossKey == "" && strings.Contains(key, "loss") {
			lossKey = m.Key
		}
		if accKey == "" && (strings.Contains(key, "acc") || strings.Contains(key, "accuracy")) {
			accKey = m.Key
		}
	}
	return lossKey, accKey
}
