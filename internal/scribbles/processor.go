package scribbles

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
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

// Notifier delivers a board notification. internal/notify implements it with
// the ntfy and Telegram channels configured in the UI.
type Notifier interface {
	Send(ctx context.Context, kind, title, body, tags string)
}

// ReportSender is implemented by the notifier for the Telegram training
// report. It is optional so tests and legacy notifiers keep working.
type ReportSender interface {
	SendReport(ctx context.Context, kind, report string)
}

// Options wires the processor to the board project, link templates and
// notifications.
type Options struct {
	ProjectID     int64
	LinkTemplates Links
	NtfyURL       string
	NtfyTopic     string
	BoardURL      string
	Logger        *log.Logger
	// Notifier takes precedence over the legacy ntfy URL/topic fields. The
	// kind argument is one of job.succeeded, job.failed, job.group,
	// worker.offline, job.queued or reminder.
	Notifier Notifier

	// Minutes before a silent worker or a stuck queued job is alerted on.
	AlertWorkerOfflineMin int
	AlertQueuedMin        int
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

// SyncOnce polls the job list and the worker list and applies them to the
// board. The Scribbles API exposes no event stream, so polling the source of
// truth every minute is the catch-up path; a webhook event from a future
// outbox still applies through Apply.
func (p *Processor) SyncOnce(ctx context.Context) error {
	if p.client == nil {
		return nil
	}
	jobs, err := p.client.Jobs(ctx, "")
	if err != nil {
		p.errors.Add(1)
		p.mu.Lock()
		p.lastError = err.Error()
		p.mu.Unlock()
		if p.st != nil {
			_ = p.st.SetSyncCursor(ctx, p.cursor.Load(), err.Error())
		}
		return err
	}
	var maxJobID int64
	for i := range jobs {
		job := &jobs[i]
		if job.ID > maxJobID {
			maxJobID = job.ID
		}
		p.attachMetrics(ctx, job)
		// A job first seen already finished is history, not news: replay it so
		// a fresh database does not re-send every old completion.
		evType := "job.poll"
		if terminal(job.Status) {
			if _, err := p.st.GetJobByScribblesID(ctx, job.ID); err != nil {
				evType = "job.backfill"
			}
		}
		ev := Event{
			ID:   pollEventID(*job),
			Type: evType,
			At:   job.UpdatedAt,
			Job:  job,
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
	if workers, err := p.client.Workers(ctx); err == nil {
		for _, w := range workers {
			_ = p.st.UpsertWorker(ctx, store.Worker{
				ID: w.ID, Online: w.Online, JobSlots: w.JobSlots,
				FreeRAMMB: w.FreeRAMMB, FreeVRAMMB: w.FreeVRAMMB,
				LastHeartbeat: stringPtr(w.LastHeartbeat),
			})
		}
	} else {
		// A worker-list failure does not invalidate the job sync.
		p.opts.Logger.Printf("sync workers: %v", err)
	}
	p.lastSync.Store(time.Now().Unix())
	p.mu.Lock()
	p.lastError = ""
	p.mu.Unlock()
	if maxJobID > p.cursor.Load() {
		p.advance(maxJobID)
	}
	if p.st != nil {
		_ = p.st.SetSyncCursor(ctx, p.cursor.Load(), "")
	}
	return nil
}

// pollEventID dedupes a polled job. It changes when the scheduler state, the
// attempt or the reported metrics change, so an unchanged job is a no-op.
func pollEventID(j Job) string {
	stamp := metricStamp(j.Metrics)
	return fmt.Sprintf("poll:%d:%s:%d:%s:%s", j.ID, strings.ToUpper(j.Status), j.Attempt, j.UpdatedAt, stamp)
}

func metricStamp(metrics map[string]float64) string {
	if len(metrics) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(metrics))
	for k := range metrics {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := fnv.New32a()
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%g;", k, metrics[k])
	}
	return strconv.FormatUint(uint64(h.Sum32()), 36)
}

// attachMetrics keeps the latest value per metric key. Terminal and running
// jobs get their history from GET /jobs/{id}/metrics; the rest of the board
// only needs the final numbers.
func (p *Processor) attachMetrics(ctx context.Context, job *Job) {
	if p.client == nil {
		return
	}
	status := strings.ToUpper(job.Status)
	if status != "RUNNING" && status != "SUCCEEDED" && status != "FAILED" {
		return
	}
	// A finished job whose card already matches and has a snapshot does not
	// need its metric history fetched on every poll.
	if status != "RUNNING" && p.st != nil {
		if existing, err := p.st.GetJobByScribblesID(ctx, job.ID); err == nil &&
			strings.EqualFold(existing.LastStatus, status) && existing.Attempts == job.Attempt {
			if _, err := p.st.GetRunSnapshot(ctx, job.ID); err == nil {
				return
			}
		}
	}
	points, err := p.client.Metrics(ctx, job.ID)
	if err != nil {
		return
	}
	job.History = points
	if job.Metrics == nil {
		job.Metrics = map[string]float64{}
	}
	for _, pt := range points {
		job.Metrics[pt.Key] = pt.Value
	}
	if job.DurationSeconds == 0 && job.StartedAt != "" && job.FinishedAt != "" {
		if start, err := time.Parse(time.RFC3339, job.StartedAt); err == nil {
			if end, err := time.Parse(time.RFC3339, job.FinishedAt); err == nil {
				job.DurationSeconds = end.Sub(start).Seconds()
			}
		}
	}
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
	p.checkAlerts(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = p.SyncOnce(ctx)
			p.checkAlerts(ctx)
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
	replay := strings.HasPrefix(ev.Type, "job.backfill")
	if job.GroupID != "" {
		_ = p.st.EnsureGroup(ctx, job.GroupID, job.GroupName, job.ConfigSummary)
	}
	var parentID *int64
	if job.GroupID != "" {
		if id, err := p.st.EnsureGroupCard(ctx, p.opts.ProjectID, job.GroupID, job.GroupName, job.ConfigSummary); err == nil && id > 0 {
			parentID = &id
		}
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
		Config:         jobConfigJSON(job),
		Error:          job.Error,
		ParentID:       parentID,
		StartedAt:      stringPtr(job.StartedAt),
		FinishedAt:     stringPtr(job.FinishedAt),
		LastSeq:        ev.Seq,
		LabelNames:     labels,
	})
	if err != nil {
		return err
	}
	_ = item
	if job.GroupID != "" {
		_ = p.st.RefreshGroupCard(ctx, job.GroupID)
	}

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
	if !replay && terminalFailure(job) {
		p.notify(ctx, "job.failed", "Job failed",
			fmt.Sprintf("#%d %s on %s: %s", job.ID, jobTitle(job),
				emptyDash(job.WorkerID), failureSummary(job)), "rotating_light")
		p.sendTrainingReport(ctx, "job.failed", job)
	}
	if !replay && strings.EqualFold(job.Status, "SUCCEEDED") {
		p.notify(ctx, "job.succeeded", "Training finished", successSummary(job), "white_check_mark")
		p.sendTrainingReport(ctx, "job.succeeded", job)
		p.notifyGroupFinished(ctx, job)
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

// Track applies a job that the board just submitted, so it appears on the
// board immediately instead of waiting for the next event sync. The synthetic
// event id leaves later job.created events free to apply normally.
func (p *Processor) Track(ctx context.Context, job Job) error {
	if job.ID <= 0 {
		return nil
	}
	if job.Status == "" {
		job.Status = "QUEUED"
	}
	return p.Apply(ctx, Event{
		ID:   fmt.Sprintf("submit:%d:%d", job.ID, time.Now().UnixNano()),
		Type: "job.created",
		At:   job.CreatedAt,
		Job:  &job,
	})
}

// sendTrainingReport hands the terminal job to the report channel. The short
// ntfy alert is sent separately, so the bot never mirrors the topic.
func (p *Processor) sendTrainingReport(ctx context.Context, kind string, job Job) {
	sender, ok := p.opts.Notifier.(ReportSender)
	if !ok {
		return
	}
	sender.SendReport(ctx, kind, BuildTrainingReport(job))
}

func (p *Processor) record(ctx context.Context, ev Event) {
	var jobID int64
	if ev.Job != nil {
		jobID = ev.Job.ID
	}
	_, _ = p.st.RecordEvent(ctx, ev.ID, ev.Seq, jobID, ev.Type)
}

// Backfill rebuilds job cards from the API, used when the SQLite file is lost
// or a fresh volume starts empty. Replays skip notifications.
func (p *Processor) Backfill(ctx context.Context) error {
	return p.SyncOnce(ctx)
}

func jobConfigJSON(j Job) string {
	if len(j.Config) == 0 {
		return "{}"
	}
	b, err := json.Marshal(j.Config)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// checkAlerts sends threshold-based notifications: a worker is only reported
// after AlertWorkerOfflineMin minutes without a heartbeat, and a queued job
// only after AlertQueuedMin minutes with no compatible online worker. Each
// alert is sent once per heartbeat/update marker.
func (p *Processor) checkAlerts(ctx context.Context) {
	if p.st == nil {
		return
	}
	offlineMin := p.opts.AlertWorkerOfflineMin
	if offlineMin <= 0 {
		offlineMin = 10
	}
	queuedMin := p.opts.AlertQueuedMin
	if queuedMin <= 0 {
		queuedMin = 15
	}
	workers, _ := p.st.ListWorkers(ctx)
	online, vramOnline := 0, false
	for _, w := range workers {
		if !w.Online {
			continue
		}
		online++
		if w.FreeVRAMMB > 0 {
			vramOnline = true
		}
	}
	for _, w := range workers {
		if w.Online {
			continue
		}
		marker := w.UpdatedAt
		if w.LastHeartbeat != nil {
			marker = *w.LastHeartbeat
		}
		seen, _ := p.st.GetSetting(ctx, "alert_offline_"+w.ID, "")
		if seen == marker {
			continue
		}
		hb := w.UpdatedAt
		if w.LastHeartbeat != nil {
			hb = *w.LastHeartbeat
		}
		at, err := time.Parse(time.RFC3339, hb)
		if err != nil || time.Since(at).Minutes() < float64(offlineMin) {
			continue
		}
		p.notify(ctx, "worker.offline", "Worker offline",
			fmt.Sprintf("%s has been offline for more than %d minutes", w.ID, offlineMin), "warning")
		cardKey := "card_offline_" + w.ID
		if cardSeen, _ := p.st.GetSetting(ctx, cardKey, ""); cardSeen != marker {
			if it, err := p.st.CreateItem(ctx, store.ItemInput{
				ProjectID: &p.opts.ProjectID,
				Title:     "Worker " + w.ID + " is offline",
				Body:      fmt.Sprintf("Last heartbeat: %s.\n\nCreated automatically by the fleet monitor.", hb),
			}); err == nil {
				if l, err := p.st.CreateLabel(ctx, "fleet", "#E5A23B"); err == nil {
					_ = p.st.SetItemLabels(ctx, it.ID, []int64{l.ID})
				}
				_ = p.st.SetSetting(ctx, cardKey, marker)
			}
		}
		_ = p.st.SetSetting(ctx, "alert_offline_"+w.ID, marker)
	}
	queued, _ := p.st.ListJobs(ctx, store.JobFilter{Status: "QUEUED", Limit: 500})
	for _, row := range queued {
		marker := row.Job.UpdatedAt
		seen, _ := p.st.GetSetting(ctx, fmt.Sprintf("alert_queued_%d", row.Job.ScribblesJobID), "")
		if seen == marker {
			continue
		}
		at, err := time.Parse(time.RFC3339, marker)
		if err != nil || time.Since(at).Minutes() < float64(queuedMin) {
			continue
		}
		reason := ""
		switch {
		case online == 0:
			reason = "no worker is online"
		case row.Job.Accelerator != "" && !vramOnline:
			reason = fmt.Sprintf("it needs %s, but no online worker reports free VRAM", row.Job.Accelerator)
		}
		if reason == "" {
			continue
		}
		p.notify(ctx, "job.queued", "Job stuck in QUEUED",
			fmt.Sprintf("#%d %s has been queued for more than %d minutes: %s",
				row.Job.ScribblesJobID, row.Title, queuedMin, reason), "hourglass")
		_ = p.st.SetSetting(ctx, fmt.Sprintf("alert_queued_%d", row.Job.ScribblesJobID), marker)
	}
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

// notifyGroupFinished sends one notification when the last job of a group
// succeeds. The marker prevents a later metric refresh of the same group from
// announcing "finished" a second time.
func (p *Processor) notifyGroupFinished(ctx context.Context, j Job) {
	if j.GroupID == "" || !groupFinished(ctx, p.st, j) {
		return
	}
	key := "notify_group_" + j.GroupID
	if marker, _ := p.st.GetSetting(ctx, key, ""); marker == "done" {
		return
	}
	p.notify(ctx, "job.group", "Group finished",
		fmt.Sprintf("Group %s has finished", j.GroupID), "white_check_mark")
	_ = p.st.SetSetting(ctx, key, "done")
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

// successSummary describes a finished run for the notification body.
func successSummary(j Job) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#%d %s finished", j.ID, jobTitle(j))
	if j.WorkerID != "" {
		fmt.Fprintf(&b, " on %s", j.WorkerID)
	}
	if j.DurationSeconds > 0 {
		fmt.Fprintf(&b, " in %.1fs", j.DurationSeconds)
	}
	keys := make([]string, 0, len(j.Metrics))
	for k := range j.Metrics {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 0 {
		b.WriteString("\n")
		for _, k := range keys {
			if strings.Contains(strings.ToLower(k), "acc") || strings.Contains(strings.ToLower(k), "loss") {
				fmt.Fprintf(&b, "\n%s: %s", k, strconv.FormatFloat(j.Metrics[k], 'g', 5, 64))
			}
		}
	}
	return b.String()
}

// notify pushes a message through the configured notifier, or the legacy ntfy
// environment settings when no notifier is wired in.
func (p *Processor) notify(ctx context.Context, kind, title, body, tags string) {
	if p.opts.Notifier != nil {
		p.opts.Notifier.Send(ctx, kind, title, body, tags)
		return
	}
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
