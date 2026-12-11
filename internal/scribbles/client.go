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

// Job is the subset of a Scribbles job the board renders.
type Job struct {
	ID              int64              `json:"id"`
	Type            string             `json:"type"`
	Status          string             `json:"status"`
	Attempt         int                `json:"attempt"`
	WorkerID        string             `json:"worker_id"`
	Accelerator     string             `json:"accelerator"`
	GroupID         string             `json:"group_id"`
	GroupName       string             `json:"group_name"`
	Title           string             `json:"title"`
	RetryScheduled  bool               `json:"retry_scheduled"`
	MLFlowRunID     string             `json:"mlflow_run_id"`
	GitCommit       string             `json:"git_commit"`
	Seed            string             `json:"seed"`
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

// Worker is a fleet heartbeat.
type Worker struct {
	ID            string `json:"id"`
	Online        bool   `json:"online"`
	JobSlots      int    `json:"job_slots"`
	FreeRAMMB     int    `json:"free_ram_mb"`
	FreeVRAMMB    int    `json:"free_vram_mb"`
	LastHeartbeat string `json:"last_heartbeat"`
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
func (c *Client) Jobs(ctx context.Context, updatedAfter string) ([]Job, error) {
	path := "/jobs"
	if updatedAfter != "" {
		path += "?updated_after=" + url.QueryEscape(updatedAfter)
	}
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
func ExpandLinks(templates Links, job Job) Links {
	repl := func(s string) string {
		s = strings.ReplaceAll(s, "{job_id}", strconv.FormatInt(job.ID, 10))
		s = strings.ReplaceAll(s, "{run_id}", url.PathEscape(job.MLFlowRunID))
		s = strings.ReplaceAll(s, "{worker_id}", url.PathEscape(job.WorkerID))
		s = strings.ReplaceAll(s, "{group_id}", url.PathEscape(job.GroupID))
		return s
	}
	return Links{
		MLflow:  repl(templates.MLflow),
		Grafana: repl(templates.Grafana),
		Loki:    repl(templates.Loki),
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
