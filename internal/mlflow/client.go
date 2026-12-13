// Package mlflow reads experiments, runs, metrics, parameters and artifacts
// from an MLflow tracking server. The board only reads; training writes runs.
package mlflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Client talks to the MLflow REST API.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// Experiment is an MLflow experiment
type Experiment struct {
	ID               string `json:"experiment_id"`
	Name             string `json:"name"`
	ArtifactLocation string `json:"artifact_location"`
	LifecycleStage   string `json:"lifecycle_stage"`
}

// New builds a client with a short timeout
func New(baseURL string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		HTTP:    &http.Client{Timeout: 8 * time.Second},
	}
}

// Metric is one logged metric value.
type Metric struct {
	Key       string  `json:"key"`
	Value     float64 `json:"value"`
	Timestamp int64   `json:"timestamp"`
	Step      int64   `json:"step"`
}

// Param is one logged hyperparameter.
type Param struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Run is the subset of an MLflow run the board renders.
type Run struct {
	ID           string   `json:"run_id"`
	Name         string   `json:"run_name"`
	Status       string   `json:"status"`
	ExperimentID string   `json:"experiment_id"`
	ArtifactURI  string   `json:"artifact_uri"`
	StartTime    string   `json:"start_time"`
	EndTime      string   `json:"end_time"`
	Metrics      []Metric `json:"metrics"`
	Params       []Param  `json:"params"`
	Tags         []Param  `json:"tags"`
}

// MetricValue returns a logged metric, preferring the highest step.
func (r Run) MetricValue(key string) (float64, bool) {
	var (
		value float64
		found bool
		step  int64 = -1
	)
	for _, m := range r.Metrics {
		if m.Key == key && m.Step >= step {
			value, found, step = m.Value, true, m.Step
		}
	}
	return value, found
}

// ParamValue returns a logged parameter.
func (r Run) ParamValue(key string) (string, bool) {
	for _, p := range r.Params {
		if p.Key == key {
			return p.Value, true
		}
	}
	return "", false
}

// PrimaryMetric picks the most useful headline number: validation accuracy,
// then test accuracy, then the last step of any accuracy or loss metric.
func (r Run) PrimaryMetric() (key string, value float64, ok bool) {
	for _, preferred := range []string{"val_acc", "validation_accuracy", "test_acc", "test_accuracy", "train_acc", "accuracy", "loss", "train_loss"} {
		if v, found := r.MetricValue(preferred); found {
			return preferred, v, true
		}
	}
	best := ""
	for _, m := range r.Metrics {
		if strings.Contains(strings.ToLower(m.Key), "acc") || strings.Contains(strings.ToLower(m.Key), "loss") {
			if best == "" || m.Key < best {
				best = m.Key
			}
		}
	}
	if best != "" {
		v, _ := r.MetricValue(best)
		return best, v, true
	}
	return "", 0, false
}

// Artifact is one file or directory in a run's artifact tree.
type Artifact struct {
	Path     string `json:"path"`
	IsDir    bool   `json:"is_dir"`
	FileSize int64  `json:"file_size"`
}

// runBody is the run object used both at the top level of a search result and
// inside the {"run": ...} wrapper of runs/get.
type runBody struct {
	Info struct {
		RunID        string `json:"run_id"`
		RunName      string `json:"run_name"`
		Status       string `json:"status"`
		ExperimentID string `json:"experiment_id"`
		ArtifactURI  string `json:"artifact_uri"`
		StartTime    int64  `json:"start_time"`
		EndTime      int64  `json:"end_time"`
	} `json:"info"`
	Data struct {
		Metrics []Metric `json:"metrics"`
		Params  []Param  `json:"params"`
		Tags    []Param  `json:"tags"`
	} `json:"data"`
}

type runResponse struct {
	Run runBody `json:"run"`
}

func (c *Client) decode(ctx context.Context, method, path string, body []byte, out any) error {
	if c == nil || c.BaseURL == "" {
		return fmt.Errorf("MLflow is not configured; set BOARD_LINK_MLFLOW or the integration URL")
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("MLflow %s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode MLflow response: %w", err)
		}
	}
	return nil
}

// SearchExperiments returns experiments from the tracking server
func (c *Client) SearchExperiments(
	ctx context.Context,
	max int,
) ([]Experiment, error) {
	if max <= 0 || max > 1000 {
		max = 100
	}

	body, err := json.Marshal(map[string]any{
		"max_results": max,
	})
	if err != nil {
		return nil, err
	}

	var out struct {
		Experiments []Experiment `json:"experiments"`
	}

	if err := c.decode(
		ctx,
		http.MethodPost,
		"/api/2.0/mlflow/experiments/search",
		body,
		&out,
	); err != nil {
		return nil, err
	}

	return out.Experiments, nil
}

// SearchRuns returns the most recent runs, optionally filtered by experiment.
func (c *Client) SearchRuns(ctx context.Context, experimentID string, max int) ([]Run, error) {
	if max <= 0 || max > 200 {
		max = 50
	}
	payload := map[string]any{
		"max_results": max,
		"order_by":    []string{"attributes.start_time DESC"},
	}
	if strings.TrimSpace(experimentID) != "" {
		payload["experiment_ids"] = []string{experimentID}
	}
	body, _ := json.Marshal(payload)
	var out struct {
		Runs []runBody `json:"runs"`
	}
	if err := c.decode(ctx, http.MethodPost, "/api/2.0/mlflow/runs/search", body, &out); err != nil {
		return nil, err
	}
	runs := make([]Run, 0, len(out.Runs))
	for _, r := range out.Runs {
		runs = append(runs, toRun(r))
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].StartTime > runs[j].StartTime })
	return runs, nil
}

// GetRun loads one run by id.
func (c *Client) GetRun(ctx context.Context, runID string) (Run, error) {
	var out runResponse
	path := "/api/2.0/mlflow/runs/get?run_id=" + url.QueryEscape(runID)
	if err := c.decode(ctx, http.MethodGet, path, nil, &out); err != nil {
		return Run{}, err
	}
	return toRun(out.Run), nil
}

// GetMetricHistory returns every recorded value for a metric in a run.
func (c *Client) GetMetricHistory(
	ctx context.Context,
	runID string,
	metricKey string,
) ([]Metric, error) {
	path := "/api/2.0/mlflow/metrics/get-history?run_id=" +
		url.QueryEscape(runID) +
		"&metric_key=" + url.QueryEscape(metricKey)

	var out struct {
		Metrics []Metric `json:"metrics"`
	}

	if err := c.decode(
		ctx,
		http.MethodGet,
		path,
		nil,
		&out,
	); err != nil {
		return nil, err
	}

	sort.SliceStable(out.Metrics, func(i, j int) bool {
		return out.Metrics[i].Step < out.Metrics[j].Step
	})

	return out.Metrics, nil
}

// ListArtifacts lists a run's artifact directory. An empty path lists the root.
func (c *Client) ListArtifacts(ctx context.Context, runID, path string) ([]Artifact, error) {
	q := "/api/2.0/mlflow/artifacts/list?run_id=" + url.QueryEscape(runID)
	if strings.TrimSpace(path) != "" {
		q += "&path=" + url.QueryEscape(path)
	}
	var out struct {
		Files []Artifact `json:"files"`
	}
	if err := c.decode(ctx, http.MethodGet, q, nil, &out); err != nil {
		return nil, err
	}
	return out.Files, nil
}

// ArtifactURL builds the download URL for a run artifact.
func (c *Client) ArtifactURL(runID, path string) string {
	return c.BaseURL + "/get-artifact?run_uuid=" + url.QueryEscape(runID) + "&path=" + url.QueryEscape(path)
}

// RunURL builds the MLflow UI link for a run.
func (c *Client) RunURL(runID string) string {
	return c.BaseURL + "/#/runs/" + url.PathEscape(runID)
}

func toRun(r runBody) Run {
	run := Run{
		ID: r.Info.RunID, Name: r.Info.RunName, Status: r.Info.Status,
		ExperimentID: r.Info.ExperimentID, ArtifactURI: r.Info.ArtifactURI,
		Metrics: r.Data.Metrics, Params: r.Data.Params, Tags: r.Data.Tags,
	}
	run.StartTime = formatMillis(r.Info.StartTime)
	run.EndTime = formatMillis(r.Info.EndTime)
	return run
}

func formatMillis(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}
