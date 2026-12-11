package collector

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

// MLflowClient reads runs from a tracking server.
type MLflowClient struct {
	BaseURL string
	HTTP    *http.Client
}

type mlflowRunBody struct {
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
		Metrics []struct {
			Key       string  `json:"key"`
			Value     float64 `json:"value"`
			Timestamp int64   `json:"timestamp"`
			Step      int     `json:"step"`
		} `json:"metrics"`
		Params []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"params"`
		Tags []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		} `json:"tags"`
	} `json:"data"`
}

func (c *MLflowClient) decode(ctx context.Context, method, path string, body []byte, out any) error {
	if c == nil || c.BaseURL == "" {
		return fmt.Errorf("MLflow is not configured")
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
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("MLflow %s %s: %d %s", method, path, resp.StatusCode, truncate(string(raw), 200))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode MLflow response: %w", err)
		}
	}
	return nil
}

// SearchRuns returns recent runs, newest first.
func (c *MLflowClient) SearchRuns(ctx context.Context, experimentID string, max int) ([]MLflowRun, error) {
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
		Runs []mlflowRunBody `json:"runs"`
	}
	if err := c.decode(ctx, http.MethodPost, "/api/2.0/mlflow/runs/search", body, &out); err != nil {
		return nil, err
	}
	runs := make([]MLflowRun, 0, len(out.Runs))
	for _, r := range out.Runs {
		runs = append(runs, normalizeMLflowRun(r))
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].StartTime.After(runs[j].StartTime) })
	return runs, nil
}

// GetRun loads one run by id.
func (c *MLflowClient) GetRun(ctx context.Context, runID string) (MLflowRun, error) {
	var out struct {
		Run mlflowRunBody `json:"run"`
	}
	path := "/api/2.0/mlflow/runs/get?run_id=" + url.QueryEscape(runID)
	if err := c.decode(ctx, http.MethodGet, path, nil, &out); err != nil {
		return MLflowRun{}, err
	}
	return normalizeMLflowRun(out.Run), nil
}

// Artifacts lists the root artifact directory of a run.
func (c *MLflowClient) Artifacts(ctx context.Context, runID string) ([]Artifact, error) {
	var out struct {
		Files []struct {
			Path     string `json:"path"`
			IsDir    bool   `json:"is_dir"`
			FileSize int64  `json:"file_size"`
		} `json:"files"`
	}
	path := "/api/2.0/mlflow/artifacts/list?run_id=" + url.QueryEscape(runID)
	if err := c.decode(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	artifacts := make([]Artifact, 0, len(out.Files))
	for _, f := range out.Files {
		artifacts = append(artifacts, Artifact{Path: f.Path, IsDir: f.IsDir, FileSize: f.FileSize})
	}
	return artifacts, nil
}

func normalizeMLflowRun(r mlflowRunBody) MLflowRun {
	run := MLflowRun{
		ID: r.Info.RunID, Name: r.Info.RunName, Status: r.Info.Status,
		ExperimentID: r.Info.ExperimentID, ArtifactURI: r.Info.ArtifactURI,
		Params: map[string]string{}, Tags: map[string]string{},
	}
	if r.Info.StartTime > 0 {
		run.StartTime = timeFromMillis(r.Info.StartTime)
	}
	if r.Info.EndTime > 0 {
		run.EndTime = timeFromMillis(r.Info.EndTime)
	}
	for _, m := range r.Data.Metrics {
		ts := timeFromMillis(m.Timestamp)
		run.Metrics = append(run.Metrics, MetricPoint{Key: m.Key, Step: m.Step, Value: m.Value, TS: ts})
	}
	for _, p := range r.Data.Params {
		run.Params[p.Key] = p.Value
	}
	for _, t := range r.Data.Tags {
		run.Tags[t.Key] = t.Value
	}
	return run
}

func timeFromMillis(ms int64) time.Time {
	return time.UnixMilli(ms).UTC()
}
