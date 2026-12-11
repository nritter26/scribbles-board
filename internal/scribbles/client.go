// Package scribbles talks to the Scribbles Cloud job API and turns its job
// events into board cards. The board never reads the scheduler database.
package scribbles

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Job is the subset of a Scribbles job the board renders. It decodes both the
// real API shape (job_id, job_status, config.type, requirements) and the older
// event shape (id, status, type, accelerator), so webhook payloads from a
// future events outbox still apply.
type Job struct {
	ID              int64              `json:"id"`
	Type            string             `json:"type"`
	Status          string             `json:"status"`
	Attempt         int                `json:"attempt"`
	MaxAttempts     int                `json:"max_attempts"`
	WorkerID        string             `json:"worker_id"`
	Accelerator     string             `json:"accelerator"`
	GroupID         string             `json:"group_id"`
	GroupName       string             `json:"group_name"`
	Title           string             `json:"title"`
	RetryScheduled  bool               `json:"retry_scheduled"`
	MLFlowRunID     string             `json:"mlflow_run_id"`
	GitCommit       string             `json:"git_commit"`
	Seed            string             `json:"seed"`
	Error           string             `json:"error"`
	ExecutionTarget string             `json:"execution_target"`
	Requirements    map[string]any     `json:"requirements"`
	StartedAt       string             `json:"started_at"`
	FinishedAt      string             `json:"finished_at"`
	DurationSeconds float64            `json:"duration_seconds"`
	Hardware        string             `json:"hardware"`
	Metrics         map[string]float64 `json:"metrics"`
	ConfigSummary   string             `json:"config_summary"`
	Config          map[string]any     `json:"config"`
	Tags            []string           `json:"tags"`
	CreatedAt       string             `json:"created_at"`
	UpdatedAt       string             `json:"updated_at"`
	// History is the full metric series fetched by the poller. It never comes
	// from the API job payload.
	History []MetricPoint `json:"-"`
}

// UnmarshalJSON accepts the API shape and the legacy event shape. Timestamps
// are normalized to RFC3339 because the API includes microseconds.
func (j *Job) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID              int64              `json:"id"`
		JobID           int64              `json:"job_id"`
		Type            string             `json:"type"`
		Status          string             `json:"status"`
		JobStatus       string             `json:"job_status"`
		Attempt         int                `json:"attempt"`
		MaxAttempts     int                `json:"max_attempts"`
		WorkerID        string             `json:"worker_id"`
		Accelerator     string             `json:"accelerator"`
		GroupID         string             `json:"group_id"`
		GroupName       string             `json:"group_name"`
		Title           string             `json:"title"`
		RetryScheduled  bool               `json:"retry_scheduled"`
		MLFlowRunID     string             `json:"mlflow_run_id"`
		GitCommit       string             `json:"git_commit"`
		Seed            string             `json:"seed"`
		Error           string             `json:"error"`
		ExecutionTarget string             `json:"execution_target"`
		Requirements    map[string]any     `json:"requirements"`
		StartedAt       string             `json:"started_at"`
		FinishedAt      string             `json:"finished_at"`
		DurationSeconds float64            `json:"duration_seconds"`
		Hardware        string             `json:"hardware"`
		Metrics         map[string]float64 `json:"metrics"`
		ConfigSummary   string             `json:"config_summary"`
		Config          map[string]any     `json:"config"`
		Tags            []string           `json:"tags"`
		CreatedAt       string             `json:"created_at"`
		UpdatedAt       string             `json:"updated_at"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*j = Job{
		ID: raw.ID, Type: raw.Type, Status: raw.Status, Attempt: raw.Attempt,
		MaxAttempts: raw.MaxAttempts, WorkerID: raw.WorkerID, Accelerator: raw.Accelerator,
		GroupID: raw.GroupID, GroupName: raw.GroupName, Title: raw.Title,
		RetryScheduled: raw.RetryScheduled, MLFlowRunID: raw.MLFlowRunID,
		GitCommit: raw.GitCommit, Seed: raw.Seed, Error: raw.Error,
		ExecutionTarget: raw.ExecutionTarget, Requirements: raw.Requirements,
		StartedAt: normalizeTime(raw.StartedAt), FinishedAt: normalizeTime(raw.FinishedAt),
		DurationSeconds: raw.DurationSeconds, Hardware: raw.Hardware,
		Metrics: raw.Metrics, ConfigSummary: raw.ConfigSummary, Config: raw.Config,
		Tags: raw.Tags, CreatedAt: normalizeTime(raw.CreatedAt), UpdatedAt: normalizeTime(raw.UpdatedAt),
	}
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
	if j.Accelerator == "" && j.Requirements != nil {
		if v, ok := j.Requirements["accelerator"].(string); ok {
			j.Accelerator = v
		}
	}
	if j.Metrics == nil {
		j.Metrics = map[string]float64{}
	}
	if j.Status == "QUEUED" && j.Attempt > 0 && j.Attempt >= j.MaxAttempts {
		j.RetryScheduled = false
	}
	return nil
}

func normalizeTime(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return v
}

// Worker is a fleet heartbeat. It decodes the real worker list shape
// (worker_id, status, available_memory_mb, last_seen_at) and the legacy event
// shape (id, online, job_slots, free_ram_mb, last_heartbeat).
type Worker struct {
	ID            string         `json:"id"`
	Online        bool           `json:"online"`
	JobSlots      int            `json:"job_slots"`
	FreeRAMMB     int            `json:"free_ram_mb"`
	FreeVRAMMB    int            `json:"free_vram_mb"`
	LastHeartbeat string         `json:"last_heartbeat"`
	Platform      string         `json:"platform"`
	Architecture  string         `json:"architecture"`
	Runtime       string         `json:"runtime"`
	Status        string         `json:"status"`
	Capabilities  map[string]any `json:"capabilities"`
}

// UnmarshalJSON maps the worker API response onto the board's fleet fields.
func (w *Worker) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID                string         `json:"id"`
		WorkerID          string         `json:"worker_id"`
		Online            *bool          `json:"online"`
		JobSlots          int            `json:"job_slots"`
		MaxConcurrentJobs int            `json:"max_concurrent_jobs"`
		FreeRAMMB         int            `json:"free_ram_mb"`
		AvailableMemoryMB int            `json:"available_memory_mb"`
		FreeVRAMMB        int            `json:"free_vram_mb"`
		AvailableVRAMMB   *int           `json:"available_vram_mb"`
		LastHeartbeat     string         `json:"last_heartbeat"`
		LastSeenAt        string         `json:"last_seen_at"`
		Platform          string         `json:"platform"`
		Architecture      string         `json:"architecture"`
		Runtime           string         `json:"runtime"`
		Status            string         `json:"status"`
		Capabilities      map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*w = Worker{
		ID: raw.ID, JobSlots: raw.JobSlots, FreeRAMMB: raw.FreeRAMMB,
		FreeVRAMMB: raw.FreeVRAMMB, LastHeartbeat: normalizeTime(raw.LastHeartbeat),
		Platform: raw.Platform, Architecture: raw.Architecture, Runtime: raw.Runtime,
		Status: raw.Status, Capabilities: raw.Capabilities,
	}
	if w.ID == "" {
		w.ID = raw.WorkerID
	}
	if raw.Online != nil {
		w.Online = *raw.Online
	} else {
		w.Online = strings.EqualFold(raw.Status, "online")
	}
	if w.JobSlots == 0 {
		w.JobSlots = raw.MaxConcurrentJobs
	}
	if w.FreeRAMMB == 0 {
		w.FreeRAMMB = raw.AvailableMemoryMB
	}
	if w.FreeVRAMMB == 0 && raw.AvailableVRAMMB != nil {
		w.FreeVRAMMB = *raw.AvailableVRAMMB
	}
	// The worker reports free VRAM inside capabilities.gpu; the list response
	// has no top-level VRAM field.
	if w.FreeVRAMMB == 0 {
		if gpu, ok := raw.Capabilities["gpu"].(map[string]any); ok {
			if v, ok := gpu["available_vram_mb"].(float64); ok && v > 0 {
				w.FreeVRAMMB = int(v)
			}
		}
	}
	if w.LastHeartbeat == "" {
		w.LastHeartbeat = normalizeTime(raw.LastSeenAt)
	}
	if w.Status == "" && w.Online {
		w.Status = "online"
	}
	return nil
}

// Event is one ordered item from the Scribbles events outbox.
type Event struct {
	ID     string  `json:"id"`
	Seq    int64   `json:"seq"`
	Type   string  `json:"type"`
	At     string  `json:"at"`
	Job    *Job    `json:"job"`
	Worker *Worker `json:"worker"`
}

// Client is a small HTTP client for the Scribbles API.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewClient builds a client with a sane timeout.
func NewClient(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.HTTP.Do(req)
}

func (c *Client) decode(ctx context.Context, method, path string, body []byte, out any) error {
	resp, err := c.do(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("scribbles API %s %s: %d %s", method, path, resp.StatusCode,
			strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
	}
	return nil
}

// Response is the raw result of an arbitrary API call made by the operations
// console. It keeps non-2xx responses as data instead of errors so the page can
// show exactly what the scheduler answered.
type Response struct {
	Status      int
	Body        []byte
	ContentType string
	Duration    time.Duration
}

// Do performs one request against the Scribbles API. The path must be a
// relative API path; the client base URL is never overridden.
func (c *Client) Do(ctx context.Context, method, path string, body []byte) (Response, error) {
	start := time.Now()
	resp, err := c.do(ctx, method, path, body)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return Response{}, err
	}
	return Response{
		Status: resp.StatusCode, Body: raw,
		ContentType: resp.Header.Get("Content-Type"),
		Duration:    time.Since(start),
	}, nil
}

// Ping checks that the API answers a cheap request. The API has no dedicated
// health route, so the smallest job listing is used.
func (c *Client) Ping(ctx context.Context) (int, error) {
	resp, err := c.do(ctx, http.MethodGet, "/jobs?limit=1", nil)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	return resp.StatusCode, nil
}

// Events fetches ordered events after the cursor.
func (c *Client) Events(ctx context.Context, after int64) ([]Event, error) {
	var out struct {
		Events []Event `json:"events"`
	}
	q := "/events?after=" + strconv.FormatInt(after, 10)
	if err := c.decode(ctx, http.MethodGet, q, nil, &out); err != nil {
		return nil, err
	}
	return out.Events, nil
}

// Jobs fetches job rows, optionally only those updated after a timestamp.
// It is the rebuild/backfill path when the event cursor is lost.
func (c *Client) Jobs(ctx context.Context, _ string) ([]Job, error) {
	path := "/jobs?limit=200"
	var raw json.RawMessage
	if err := c.decode(ctx, http.MethodGet, path, nil, &raw); err != nil {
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
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return list, nil
}

// Workers lists the registered workers.
func (c *Client) Workers(ctx context.Context) ([]Worker, error) {
	var raw json.RawMessage
	if err := c.decode(ctx, http.MethodGet, "/workers?limit=500", nil, &raw); err != nil {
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

// MetricPoint is one reported (key, step, value) sample.
type MetricPoint struct {
	Key   string  `json:"key"`
	Step  int     `json:"step"`
	Value float64 `json:"value"`
}

// Metrics reads the metric history for a job. The board keeps the latest value
// per key; the full curve stays in the API and MLflow.
func (c *Client) Metrics(ctx context.Context, jobID int64) ([]MetricPoint, error) {
	var list []MetricPoint
	path := fmt.Sprintf("/jobs/%d/metrics?limit=5000", jobID)
	if err := c.decode(ctx, http.MethodGet, path, nil, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// Cancel asks the scheduler to cancel a job.
func (c *Client) Cancel(ctx context.Context, jobID int64) error {
	return c.decode(ctx, http.MethodPost, fmt.Sprintf("/jobs/%d/cancel", jobID), []byte("{}"), nil)
}

// Retry asks the scheduler to retry a job.
func (c *Client) Retry(ctx context.Context, jobID int64) error {
	return c.decode(ctx, http.MethodPost, fmt.Sprintf("/jobs/%d/retry", jobID), []byte("{}"), nil)
}

// Submit creates a job from a config payload.
func (c *Client) Submit(ctx context.Context, payload map[string]any) (Job, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return Job{}, err
	}
	var job Job
	err = c.decode(ctx, http.MethodPost, "/jobs", body, &job)
	return job, err
}

// VerifySignature checks the raw-body HMAC sent by the Scribbles dispatcher.
// The header is "sha256=<hex>"; comparison is constant time.
func VerifySignature(secret string, body []byte, header string) bool {
	if secret == "" {
		return false
	}
	got := strings.TrimSpace(header)
	got = strings.TrimPrefix(got, "sha256=")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(strings.ToLower(got)), []byte(want))
}

// Sign returns the header value for a body, used by tests and the dispatcher.
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Column maps a scheduler status to a board column. A failed job with a retry
// pending stays in progress; a terminal failure gets the Needs attention
// column and the failed label.
func Column(status string, retryScheduled bool) (name, grp string, labels []string) {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "QUEUED", "PENDING":
		return "Todo", "todo", nil
	case "SUBMITTING", "STARTING", "RUNNING":
		return "In Progress", "in_progress", nil
	case "SUCCEEDED":
		return "Done", "done", nil
	case "FAILED":
		if retryScheduled {
			return "In Progress", "in_progress", nil
		}
		return "Needs attention", "in_progress", []string{"failed"}
	case "CANCELLED":
		return "Done", "done", []string{"cancelled"}
	default:
		return "Todo", "todo", nil
	}
}

// Links expands the configured URL templates for a job. Empty templates are
// omitted so no dead buttons appear.
type Links struct {
	MLflow  string
	Grafana string
	Loki    string
	Workers string
}

// ExpandLinks fills {job_id}, {run_id}, {worker_id} and {group_id} in each
// template.
//
// A template without placeholders is treated as a service base URL: an MLflow
// base links to the run when the job reported a run id, and a Loki base opens
// the board's own log viewer for the job. That keeps a bare
// BOARD_LINK_MLFLOW / BOARD_LINK_LOKI useful on every card.
func ExpandLinks(templates Links, job Job) Links {
	id := strconv.FormatInt(job.ID, 10)
	repl := func(s string) string {
		s = strings.ReplaceAll(s, "{job_id}", id)
		s = strings.ReplaceAll(s, "{run_id}", url.PathEscape(job.MLFlowRunID))
		s = strings.ReplaceAll(s, "{worker_id}", url.PathEscape(job.WorkerID))
		s = strings.ReplaceAll(s, "{group_id}", url.PathEscape(job.GroupID))
		return s
	}
	mlflow, loki := templates.MLflow, templates.Loki
	if mlflow != "" && !strings.Contains(mlflow, "{") {
		if job.MLFlowRunID != "" {
			mlflow = strings.TrimRight(mlflow, "/") + "/#/runs/" + url.PathEscape(job.MLFlowRunID)
		} else {
			mlflow = "/mlflow?job=" + id
		}
	}
	if loki != "" && !strings.Contains(loki, "{") {
		loki = "/logs?job=" + id
	}
	return Links{
		MLflow:  repl(mlflow),
		Grafana: repl(templates.Grafana),
		Loki:    repl(loki),
		Workers: repl(templates.Workers),
	}
}

// ValidateEvent rejects events that could not map to a card.
func ValidateEvent(ev Event) error {
	if strings.TrimSpace(ev.ID) == "" {
		return errors.New("event id is required")
	}
	if ev.Job == nil && ev.Worker == nil {
		return errors.New("event has no job or worker")
	}
	if ev.Job != nil && ev.Job.ID <= 0 {
		return errors.New("job id is required")
	}
	return nil
}
