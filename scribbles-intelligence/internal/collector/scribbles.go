package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ScribblesClient talks to the scheduler API.
type ScribblesClient struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func (c *ScribblesClient) get(ctx context.Context, path string, out any) error {
	if c == nil || c.BaseURL == "" {
		return fmt.Errorf("Scribbles API is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Scribbles %s: %d %s", path, resp.StatusCode, truncate(string(raw), 200))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
	}
	return nil
}

// Jobs lists up to 200 recent jobs, accepting both wrapped and bare arrays.
func (c *ScribblesClient) Jobs(ctx context.Context) ([]Job, error) {
	var raw json.RawMessage
	if err := c.get(ctx, "/jobs?limit=200", &raw); err != nil {
		return nil, err
	}
	var wrapped struct {
		Jobs []Job `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Jobs != nil {
		return wrapped.Jobs, nil
	}
	var list []Job
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("decode /jobs: %w", err)
	}
	return list, nil
}

// Job loads one job. The API has a job detail route; a listing fallback keeps
// older schedulers working.
func (c *ScribblesClient) Job(ctx context.Context, id int64) (Job, error) {
	var job Job
	err := c.get(ctx, "/jobs/"+strconv.FormatInt(id, 10), &job)
	if err == nil && job.ID != 0 {
		return job, nil
	}
	jobs, listErr := c.Jobs(ctx)
	if listErr != nil {
		if err != nil {
			return Job{}, err
		}
		return Job{}, listErr
	}
	for _, j := range jobs {
		if j.ID == id {
			return j, nil
		}
	}
	return Job{}, fmt.Errorf("job %d not found", id)
}

// Metrics loads the full metric history for a job.
func (c *ScribblesClient) Metrics(ctx context.Context, id int64) ([]MetricPoint, error) {
	var list []MetricPoint
	if err := c.get(ctx, "/jobs/"+strconv.FormatInt(id, 10)+"/metrics?limit=5000", &list); err != nil {
		return nil, err
	}
	return list, nil
}

// Workers lists the fleet.
func (c *ScribblesClient) Workers(ctx context.Context) ([]Worker, error) {
	var raw json.RawMessage
	if err := c.get(ctx, "/workers?limit=500", &raw); err != nil {
		return nil, err
	}
	var wrapped struct {
		Workers []Worker `json:"workers"`
	}
	if err := json.Unmarshal(raw, &wrapped); err == nil && wrapped.Workers != nil {
		return wrapped.Workers, nil
	}
	var list []Worker
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("decode /workers: %w", err)
	}
	return list, nil
}

// UnmarshalJSON accepts job_id/job_status and id/status shapes and normalizes
// timestamps that carry microseconds.
func (j *Job) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID              int64          `json:"id"`
		JobID           int64          `json:"job_id"`
		Type            string         `json:"type"`
		Status          string         `json:"status"`
		JobStatus       string         `json:"job_status"`
		WorkerID        string         `json:"worker_id"`
		Hardware        string         `json:"hardware"`
		Error           string         `json:"error"`
		MLflowRunID     string         `json:"mlflow_run_id"`
		CreatedAt       string         `json:"created_at"`
		StartedAt       string         `json:"started_at"`
		FinishedAt      string         `json:"finished_at"`
		DurationSeconds float64        `json:"duration_seconds"`
		Config          map[string]any `json:"config"`
		Requirements    map[string]any `json:"requirements"`
		GroupID         string         `json:"group_id"`
		GroupName       string         `json:"group_name"`
		Title           string         `json:"title"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*j = Job{
		ID: raw.ID, Type: raw.Type, Status: raw.Status, WorkerID: raw.WorkerID,
		Hardware: raw.Hardware, Error: raw.Error, MLflowRunID: raw.MLflowRunID,
		StartedAt: parseTime(raw.StartedAt), FinishedAt: parseTime(raw.FinishedAt),
		DurationSeconds: raw.DurationSeconds, Config: raw.Config,
		Requirements: raw.Requirements, GroupID: raw.GroupID,
		GroupName: raw.GroupName, Title: raw.Title,
	}
	j.CreatedAt = parseTime(raw.CreatedAt)
	if j.ID == 0 {
		j.ID = raw.JobID
	}
	if j.Status == "" {
		j.Status = raw.JobStatus
	}
	if j.Type == "" && j.Config != nil {
		if v, ok := j.Config["type"].(string); ok {
			j.Type = v
		}
	}
	if j.WorkerID == "" && j.Config != nil {
		if v, ok := j.Config["worker"].(string); ok {
			j.WorkerID = v
		}
	}
	return nil
}

// UnmarshalJSON maps worker capabilities onto flat fleet fields.
func (w *Worker) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID                string         `json:"id"`
		WorkerID          string         `json:"worker_id"`
		Status            string         `json:"status"`
		Online            *bool          `json:"online"`
		JobSlots          int            `json:"job_slots"`
		MaxConcurrentJobs int            `json:"max_concurrent_jobs"`
		FreeRAMMB         int            `json:"free_ram_mb"`
		AvailableMemoryMB int            `json:"available_memory_mb"`
		FreeVRAMMB        int            `json:"free_vram_mb"`
		LastHeartbeat     string         `json:"last_heartbeat"`
		LastSeenAt        string         `json:"last_seen_at"`
		Platform          string         `json:"platform"`
		Runtime           string         `json:"runtime"`
		Capabilities      map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*w = Worker{
		ID: raw.ID, Status: raw.Status, Slots: raw.JobSlots,
		FreeRAMMB: raw.FreeRAMMB, FreeVRAMMB: raw.FreeVRAMMB,
		Platform: raw.Platform, Runtime: raw.Runtime,
		LastSeen: parseTime(raw.LastHeartbeat),
	}
	if w.ID == "" {
		w.ID = raw.WorkerID
	}
	if raw.Online != nil {
		w.Online = *raw.Online
	} else {
		w.Online = strings.EqualFold(raw.Status, "ONLINE") || strings.EqualFold(raw.Status, "online")
	}
	if w.Slots == 0 {
		w.Slots = raw.MaxConcurrentJobs
	}
	if w.FreeRAMMB == 0 {
		w.FreeRAMMB = raw.AvailableMemoryMB
	}
	if w.LastSeen.IsZero() {
		w.LastSeen = parseTime(raw.LastSeenAt)
	}
	if w.Status == "" && w.Online {
		w.Status = "ONLINE"
	}
	if raw.Capabilities != nil {
		w.GPU = nestedString(raw.Capabilities, "gpu", "name")
		w.GPUMemoryMB = int(nestedFloat(raw.Capabilities, "gpu", "total_vram_mb"))
		if w.GPUMemoryMB == 0 {
			w.GPUMemoryMB = int(nestedFloat(raw.Capabilities, "gpu", "memory_mb"))
		}
		if w.FreeVRAMMB == 0 {
			w.FreeVRAMMB = int(nestedFloat(raw.Capabilities, "gpu", "available_vram_mb"))
		}
		if w.GPU == "" {
			w.GPU = nestedString(raw.Capabilities, "gpu", "model")
		}
		w.CPU = nestedString(raw.Capabilities, "cpu", "model")
	}
	return nil
}

// UnmarshalJSON accepts key/step/value and timestamp/ts.
func (p *MetricPoint) UnmarshalJSON(data []byte) error {
	var raw struct {
		Key       string  `json:"key"`
		Step      int     `json:"step"`
		Value     float64 `json:"value"`
		TS        string  `json:"ts"`
		Timestamp string  `json:"timestamp"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	ts := raw.TS
	if ts == "" {
		ts = raw.Timestamp
	}
	*p = MetricPoint{Key: raw.Key, Step: raw.Step, Value: raw.Value, TS: parseTime(ts)}
	return nil
}

func nestedMap(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}

func nestedString(m map[string]any, keys ...string) string {
	for i, key := range keys {
		if i == len(keys)-1 {
			v, _ := m[key].(string)
			return v
		}
		m = nestedMap(m, key)
		if m == nil {
			return ""
		}
	}
	return ""
}

func nestedFloat(m map[string]any, keys ...string) float64 {
	for i, key := range keys {
		if i == len(keys)-1 {
			switch v := m[key].(type) {
			case float64:
				return v
			case int:
				return float64(v)
			case json.Number:
				f, _ := v.Float64()
				return f
			}
			return 0
		}
		m = nestedMap(m, key)
		if m == nil {
			return 0
		}
	}
	return 0
}

func parseTime(v string) time.Time {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func truncate(v string, n int) string {
	if len(v) <= n {
		return v
	}
	return v[:n]
}
