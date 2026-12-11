package scribbles

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"scribbles/internal/store"
)

// Options wires the processor to the board project, link templates and ntfy.
type Options struct {
	ProjectID     int64
	LinkTemplates Links
	NtfyURL       string
	NtfyTopic     string
	BoardURL      string
	Logger        *log.Logger
}

// Processor turns Scribbles events into board rows. It is safe for concurrent
// use by the webhook listener and the catch-up loop.
type Processor struct {
	st     *store.Store
	client *Client
	opts   Options

	cursor   atomic.Int64
	applied  atomic.Uint64
	errors   atomic.Uint64
	lastSync atomic.Int64

	mu        sync.Mutex
	lastError string
}

// NewProcessor builds a processor.
func NewProcessor(st *store.Store, client *Client, opts Options) *Processor {
	if opts.Logger == nil {
		opts.Logger = log.Default()
	}
	p := &Processor{st: st, client: client, opts: opts}
	if st != nil {
		if state, err := st.GetSyncState(context.Background()); err == nil {
			p.cursor.Store(state.Cursor)
		}
	}
	return p
}

// Stats is the metrics snapshot exposed on /metrics.
type Stats struct {
	Cursor      int64
	Applied     uint64
	Errors      uint64
	LastSync    time.Time
	LastError   string
	LagSeconds  int64
	HookEnabled bool
}

// Stats returns current counters.
func (p *Processor) Stats() Stats {
	st := Stats{
		Cursor:    p.cursor.Load(),
		Applied:   p.applied.Load(),
		Errors:    p.errors.Load(),
		LastError: p.lastError,
	}
	if ts := p.lastSync.Load(); ts > 0 {
		st.LastSync = time.Unix(ts, 0)
		st.LagSeconds = int64(time.Since(st.LastSync).Seconds())
	}
	if st.LagSeconds < 0 {
		st.LagSeconds = 0
	}
	return st
}

// SyncOnce fetches events after the cursor and applies them in order.
func (p *Processor) SyncOnce(ctx context.Context) error {
	if p.client == nil {
		return nil
	}
	after := p.cursor.Load()
	events, err := p.client.Events(ctx, after)
	if err != nil {
		p.errors.Add(1)
		p.mu.Lock()
		p.lastError = err.Error()
		p.mu.Unlock()
		if p.st != nil {
			_ = p.st.SetSyncCursor(ctx, after, err.Error())
		}
		return err
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].Seq < events[j].Seq })
	for _, ev := range events {
		if ev.Seq > 0 {
			p.advance(ev.Seq)
		}
		if err := p.Apply(ctx, ev); err != nil {
			p.errors.Add(1)
			p.mu.Lock()
			p.lastError = err.Error()
			p.mu.Unlock()
			if p.st != nil {
				_ = p.st.SetSyncCursor(ctx, p.cursor.Load(), err.Error())
			}
			return err
		}
	}
	p.lastSync.Store(time.Now().Unix())
	p.mu.Lock()
	p.lastError = ""
	p.mu.Unlock()
	if p.st != nil {
		_ = p.st.SetSyncCursor(ctx, p.cursor.Load(), "")
	}
	return nil
}

// Run polls the catch-up endpoint until the context ends.
func (p *Processor) Run(ctx context.Context, interval time.Duration) {
	if p.client == nil {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	_ = p.SyncOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = p.SyncOnce(ctx)
		}
	}
}

func (p *Processor) advance(seq int64) {
	for {
		cur := p.cursor.Load()
		if seq <= cur {
			return
		}
		if p.cursor.CompareAndSwap(cur, seq) {
			return
		}
	}
}

// Apply records one event and updates the matching card. Duplicate delivery is
// ignored by event id.
func (p *Processor) Apply(ctx context.Context, ev Event) error {
	if err := ValidateEvent(ev); err != nil {
		return err
	}
	if p.st == nil {
		return nil
	}
	if p.st.HasEvent(ctx, ev.ID) {
		return nil
	}
	// Ignore stale events for a job; still mark them as seen.
	if ev.Job != nil {
		if last := p.st.LastEventSeq(ctx, ev.Job.ID); ev.Seq > 0 && ev.Seq <= last {
			_, _ = p.st.RecordEvent(ctx, ev.ID, ev.Seq, ev.Job.ID, ev.Type)
			return nil
		}
	}

	if ev.Worker != nil {
		w := ev.Worker
		err := p.st.UpsertWorker(ctx, store.Worker{
			ID: w.ID, Online: w.Online, JobSlots: w.JobSlots,
			FreeRAMMB: w.FreeRAMMB, FreeVRAMMB: w.FreeVRAMMB,
			LastHeartbeat: stringPtr(w.LastHeartbeat),
		})
		if err != nil {
			return err
		}
		if !w.Online {
			p.notify(ctx, "Worker offline", fmt.Sprintf("%s is offline", w.ID), "warning")
		}
		if ev.Job == nil {
			p.record(ctx, ev)
			return nil
		}
	}

	job := *ev.Job
	column, grp, labels := Column(job.Status, job.RetryScheduled)
	if strings.HasPrefix(ev.Type, "job.failed") && !job.RetryScheduled {
		column, grp, labels = "Needs attention", "in_progress", []string{"failed"}
	}
	labels = append(labels, "job")
	if job.GroupID != "" {
		_ = p.st.EnsureGroup(ctx, job.GroupID, job.GroupName, job.ConfigSummary)
	}
	item, err := p.st.UpsertJobCard(ctx, store.JobCardInput{
		ProjectID:      p.opts.ProjectID,
		ScribblesJobID: job.ID,
		Title:          jobTitle(job),
		Body:           p.cardBody(job),
		StateName:      column,
		StateGroup:     grp,
		GroupID:        job.GroupID,
		JobType:        job.Type,
		WorkerID:       job.WorkerID,
		Accelerator:    job.Accelerator,
		Attempts:       job.Attempt,
		LastStatus:     strings.ToUpper(job.Status),
		RetryScheduled: job.RetryScheduled,
		MLFlowRunID:    job.MLFlowRunID,
		GitCommit:      job.GitCommit,
		Seed:           job.Seed,
		StartedAt:      stringPtr(job.StartedAt),
		FinishedAt:     stringPtr(job.FinishedAt),
		LastSeq:        ev.Seq,
		LabelNames:     labels,
	})
	if err != nil {
		return err
	}
	_ = item

	if terminal(job.Status) {
		_ = p.st.SaveRunSnapshot(ctx, store.RunSnapshot{
			JobID:           job.ID,
			Metrics:         job.Metrics,
			DurationSeconds: job.DurationSeconds,
			Hardware:        job.Hardware,
			GitCommit:       job.GitCommit,
			Seed:            job.Seed,
		})
	}
	if terminalFailure(job) {
		p.notify(ctx, "Job failed",
			fmt.Sprintf("#%d %s on %s: %s", job.ID, jobTitle(job),
				emptyDash(job.WorkerID), failureSummary(job)), "rotating_light")
	}
	if groupFinished(ctx, p.st, job) {
		p.notify(ctx, "Group finished",
			fmt.Sprintf("Group %s has finished", job.GroupID), "white_check_mark")
	}
	p.record(ctx, ev)
	if ev.Seq > 0 {
		p.advance(ev.Seq)
		_ = p.st.AdvanceSyncCursor(ctx, p.cursor.Load())
	}
	p.applied.Add(1)
	_ = p.st.AddEventsApplied(ctx, 1)
	return nil
}

func (p *Processor) record(ctx context.Context, ev Event) {
	var jobID int64
	if ev.Job != nil {
		jobID = ev.Job.ID
	}
	_, _ = p.st.RecordEvent(ctx, ev.ID, ev.Seq, jobID, ev.Type)
}

func jobTitle(j Job) string {
	if strings.TrimSpace(j.Title) != "" {
		return j.Title
	}
	name := strings.TrimSpace(j.Type)
	if name == "" {
		name = "job"
	}
	return fmt.Sprintf("#%d %s", j.ID, name)
}

func (p *Processor) cardBody(j Job) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Scribbles job #%d**", j.ID)
	if j.Type != "" {
		fmt.Fprintf(&b, " · `%s`", j.Type)
	}
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "- Status: **%s**", strings.ToUpper(j.Status))
	if j.Attempt > 0 {
		fmt.Fprintf(&b, "\n- Attempt: %d", j.Attempt)
	}
	if j.WorkerID != "" {
		fmt.Fprintf(&b, "\n- Worker: `%s`", j.WorkerID)
	}
	if j.Accelerator != "" {
		fmt.Fprintf(&b, "\n- Accelerator: %s", j.Accelerator)
	}
	if j.GroupID != "" {
		fmt.Fprintf(&b, "\n- Group: `%s`", j.GroupID)
	}
	if j.MLFlowRunID != "" {
		fmt.Fprintf(&b, "\n- MLflow run: `%s`", j.MLFlowRunID)
	}
	if j.GitCommit != "" {
		fmt.Fprintf(&b, "\n- Git commit: `%s`", j.GitCommit)
	}
	if j.Seed != "" {
		fmt.Fprintf(&b, "\n- Seed: `%s`", j.Seed)
	}
	if j.RetryScheduled {
		b.WriteString("\n- Retry scheduled")
	}
	if len(j.Metrics) > 0 {
		b.WriteString("\n\n| metric | value |\n| --- | --- |\n")
		keys := make([]string, 0, len(j.Metrics))
		for k := range j.Metrics {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "| %s | %s |\n", k, strconv.FormatFloat(j.Metrics[k], 'g', 6, 64))
		}
	}
	links := ExpandLinks(p.opts.LinkTemplates, j)
	var linkLines []string
	if links.MLflow != "" {
		linkLines = append(linkLines, "- [MLflow run]("+links.MLflow+")")
	}
	if links.Grafana != "" {
		linkLines = append(linkLines, "- [Grafana dashboard]("+links.Grafana+")")
	}
	if links.Loki != "" {
		linkLines = append(linkLines, "- [Loki logs]("+links.Loki+")")
	}
	if links.Workers != "" {
		linkLines = append(linkLines, "- [Worker page]("+links.Workers+")")
	}
	if len(linkLines) > 0 {
		b.WriteString("\n" + strings.Join(linkLines, "\n"))
	}
	return b.String()
}

func terminal(status string) bool {
	switch strings.ToUpper(status) {
	case "SUCCEEDED", "FAILED", "CANCELLED":
		return true
	}
	return false
}

func terminalFailure(j Job) bool {
	return strings.EqualFold(j.Status, "FAILED") && !j.RetryScheduled
}

func groupFinished(ctx context.Context, st *store.Store, j Job) bool {
	if j.GroupID == "" || !strings.EqualFold(j.Status, "SUCCEEDED") {
		return false
	}
	rows, err := st.ListJobs(ctx, store.JobFilter{GroupID: j.GroupID, Limit: 500})
	if err != nil || len(rows) == 0 {
		return false
	}
	for _, r := range rows {
		if !terminal(r.Job.LastStatus) {
			return false
		}
	}
	return true
}

func failureSummary(j Job) string {
	if j.ConfigSummary != "" {
		return j.ConfigSummary
	}
	if j.Type != "" {
		return j.Type
	}
	return "terminal failure"
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "no worker"
	}
	return s
}

func stringPtr(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// notify pushes a message to ntfy; it is a no-op when ntfy is not configured.
func (p *Processor) notify(ctx context.Context, title, body, tags string) {
	if p.opts.NtfyURL == "" || p.opts.NtfyTopic == "" {
		return
	}
	target := strings.TrimRight(p.opts.NtfyURL, "/") + "/" + url.PathEscape(p.opts.NtfyTopic)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewBufferString(body))
	if err != nil {
		return
	}
	req.Header.Set("Title", "Scribbles Board · "+title)
	req.Header.Set("Tags", tags)
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		p.opts.Logger.Printf("ntfy: %v", err)
		return
	}
	resp.Body.Close()
}
