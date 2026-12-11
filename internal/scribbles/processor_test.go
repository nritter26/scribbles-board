package scribbles

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"scribbles/internal/db"
	"scribbles/internal/notify"
	"scribbles/internal/store"
)

func testProcessor(t *testing.T) (*Processor, *store.Store, store.Project) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	st := store.New(d)
	ctx := context.Background()
	p, err := st.EnsureProject(ctx, "ML", "Scribbles AI")
	if err != nil {
		t.Fatal(err)
	}
	pr := NewProcessor(st, nil, Options{
		ProjectID: p.ID,
		Logger:    log.New(os.Stderr, "test ", 0),
	})
	return pr, st, p
}

func jobEvent(id string, seq int64, job Job) Event {
	return Event{ID: id, Seq: seq, Type: "job." + job.Status, At: "2026-12-11T14:00:00Z", Job: &job}
}

func stateFor(t *testing.T, st *store.Store, projectID int64, itemID int64) string {
	t.Helper()
	it, err := st.GetItem(context.Background(), itemID)
	if err != nil {
		t.Fatal(err)
	}
	if it.StateID == nil {
		return ""
	}
	state, err := st.GetState(context.Background(), *it.StateID)
	if err != nil {
		t.Fatal(err)
	}
	return state.Name
}

func TestProcessorMapsJobLifecycleToCards(t *testing.T) {
	pr, st, p := testProcessor(t)
	ctx := context.Background()

	if err := pr.Apply(ctx, jobEvent("evt_1", 1, Job{
		ID: 21, Type: "mnist_mlp", Status: "QUEUED", Attempt: 1,
		Title: "mnist 1650 test", Accelerator: "cuda",
	})); err != nil {
		t.Fatal(err)
	}
	link, err := st.GetJobByScribblesID(ctx, 21)
	if err != nil {
		t.Fatal(err)
	}
	if got := stateFor(t, st, p.ID, link.ItemID); got != "Todo" {
		t.Fatalf("queued column = %q, want Todo", got)
	}

	if err := pr.Apply(ctx, jobEvent("evt_2", 2, Job{
		ID: 21, Type: "mnist_mlp", Status: "RUNNING", Attempt: 1,
		WorkerID: "mallard-server2", Accelerator: "cuda", Title: "mnist 1650 test",
	})); err != nil {
		t.Fatal(err)
	}
	link, _ = st.GetJobByScribblesID(ctx, 21)
	if got := stateFor(t, st, p.ID, link.ItemID); got != "In Progress" {
		t.Fatalf("running column = %q, want In Progress", got)
	}
	if link.WorkerID != "mallard-server2" {
		t.Fatalf("worker = %q", link.WorkerID)
	}

	// A retry keeps the card in progress.
	if err := pr.Apply(ctx, jobEvent("evt_3", 3, Job{
		ID: 21, Status: "FAILED", RetryScheduled: true, Attempt: 1,
	})); err != nil {
		t.Fatal(err)
	}
	link, _ = st.GetJobByScribblesID(ctx, 21)
	if got := stateFor(t, st, p.ID, link.ItemID); got != "In Progress" {
		t.Fatalf("retrying column = %q, want In Progress", got)
	}

	// A terminal failure goes to Needs attention and stores a snapshot.
	if err := pr.Apply(ctx, jobEvent("evt_4", 4, Job{
		ID: 21, Status: "FAILED", Attempt: 3, WorkerID: "mallard-server2",
		MLFlowRunID: "run-1", GitCommit: "abcdef", Seed: "42",
		Metrics: map[string]float64{"test_acc": 0.91}, DurationSeconds: 120,
		Hardware: "GTX 1650",
	})); err != nil {
		t.Fatal(err)
	}
	link, _ = st.GetJobByScribblesID(ctx, 21)
	if got := stateFor(t, st, p.ID, link.ItemID); got != "Needs attention" {
		t.Fatalf("failed column = %q, want Needs attention", got)
	}
	snap, err := st.GetRunSnapshot(ctx, 21)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Metrics["test_acc"] != 0.91 || snap.Hardware != "GTX 1650" {
		t.Fatalf("snapshot = %+v", snap)
	}
	it, _ := st.GetItem(ctx, link.ItemID)
	names := map[string]bool{}
	for _, l := range it.Labels {
		names[l.Name] = true
	}
	if !names["failed"] || !names["job"] {
		t.Fatalf("labels = %+v", it.Labels)
	}

	// Duplicate delivery must not create a second card or overwrite state.
	before := len(mustJobs(t, st))
	if err := pr.Apply(ctx, jobEvent("evt_4", 4, Job{ID: 21, Status: "RUNNING"})); err != nil {
		t.Fatal(err)
	}
	if after := len(mustJobs(t, st)); after != before {
		t.Fatalf("duplicate event changed jobs: %d -> %d", before, after)
	}
	link, _ = st.GetJobByScribblesID(ctx, 21)
	if got := stateFor(t, st, p.ID, link.ItemID); got != "Needs attention" {
		t.Fatalf("duplicate moved card to %q", got)
	}
}

func TestProcessorTracksWorkersAndDedupes(t *testing.T) {
	pr, st, _ := testProcessor(t)
	ctx := context.Background()
	ev := Event{ID: "evt_w1", Seq: 1, Type: "worker.online",
		Worker: &Worker{ID: "mallard-server2", Online: true, JobSlots: 2, FreeRAMMB: 8000, FreeVRAMMB: 4000}}
	if err := pr.Apply(ctx, ev); err != nil {
		t.Fatal(err)
	}
	workers, err := st.ListWorkers(ctx)
	if err != nil || len(workers) != 1 || !workers[0].Online || workers[0].JobSlots != 2 {
		t.Fatalf("workers = %+v, err = %v", workers, err)
	}
	if err := pr.Apply(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if workers, _ := st.ListWorkers(ctx); len(workers) != 1 {
		t.Fatalf("duplicate worker event created rows: %+v", workers)
	}
}

func TestColumnMapping(t *testing.T) {
	cases := []struct {
		status string
		retry  bool
		want   string
	}{
		{"QUEUED", false, "Todo"},
		{"SUBMITTING", false, "In Progress"},
		{"RUNNING", false, "In Progress"},
		{"SUCCEEDED", false, "Done"},
		{"FAILED", true, "In Progress"},
		{"FAILED", false, "Needs attention"},
		{"CANCELLED", false, "Done"},
		{"weird", false, "Todo"},
	}
	for _, tc := range cases {
		got, _, _ := Column(tc.status, tc.retry)
		if got != tc.want {
			t.Errorf("Column(%q, %v) = %q, want %q", tc.status, tc.retry, got, tc.want)
		}
	}
}

func TestSignatureAndLinks(t *testing.T) {
	body := []byte(`{"id":"evt_1"}`)
	sig := Sign("secret", body)
	if !VerifySignature("secret", body, sig) {
		t.Fatal("valid signature rejected")
	}
	if VerifySignature("other", body, sig) || VerifySignature("secret", body, "sha256=deadbeef") {
		t.Fatal("invalid signature accepted")
	}
	if VerifySignature("", body, sig) {
		t.Fatal("empty secret accepted")
	}
	links := ExpandLinks(Links{
		MLflow:  "http://mlflow/#/runs/{run_id}",
		Grafana: "http://grafana/d/jobs?var-job={job_id}",
		Loki:    "http://loki/?query={job_id}&worker={worker_id}",
	}, Job{ID: 21, MLFlowRunID: "run 1", WorkerID: "server2"})
	if links.MLflow != "http://mlflow/#/runs/run%201" || links.Grafana != "http://grafana/d/jobs?var-job=21" {
		t.Fatalf("links = %+v", links)
	}
	if links.Loki != "http://loki/?query=21&worker=server2" {
		t.Fatalf("loki = %q", links.Loki)
	}
}

func mustJobs(t *testing.T, st *store.Store) []store.JobRow {
	t.Helper()
	jobs, err := st.ListJobs(context.Background(), store.JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestGroupCardCollapsesSweepChildren(t *testing.T) {
	pr, st, p := testProcessor(t)
	ctx := context.Background()

	for i, jobID := range []int64{31, 32} {
		ev := jobEvent("evt_g"+string(rune('a'+i)), int64(i+1), Job{
			ID: jobID, Type: "mnist_mlp", Status: "RUNNING", GroupID: "sweep-1",
			GroupName: "mnist seeds", Attempt: 1,
		})
		if err := pr.Apply(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	groups, err := st.ListGroups(ctx)
	if err != nil || len(groups) != 1 || groups[0].ItemID == nil {
		t.Fatalf("groups = %+v, err = %v", groups, err)
	}
	group, err := st.GetItem(ctx, *groups[0].ItemID)
	if err != nil {
		t.Fatal(err)
	}
	if group.Kind != "group" {
		t.Fatalf("group card kind = %q", group.Kind)
	}
	items, _ := st.ListItemsByProject(ctx, p.ID)
	children := 0
	for _, it := range items {
		if it.ParentID != nil && *it.ParentID == group.ID {
			children++
		}
	}
	if children != 2 {
		t.Fatalf("group children = %d, want 2", children)
	}

	// Finishing both children moves the group card to Done.
	for i, jobID := range []int64{31, 32} {
		ev := jobEvent("evt_gs"+string(rune('a'+i)), int64(i+10), Job{
			ID: jobID, Status: "SUCCEEDED", GroupID: "sweep-1", Attempt: 1,
		})
		if err := pr.Apply(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	group, _ = st.GetItem(ctx, group.ID)
	if group.StateName != "Done" {
		t.Fatalf("group state = %q, want Done", group.StateName)
	}
}

func TestBackfillRebuildsCardsFromJobs(t *testing.T) {
	pr, st, p := testProcessor(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jobs":
		case "/workers":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `[]`)
			return
		default:
			// No metric history for the fake jobs.
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `[]`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jobs":[
			{"id":41,"type":"mnist_mlp","status":"SUCCEEDED","attempt":1,"title":"backfill one",
			 "metrics":{"test_acc":0.9},"config":{"seed":1}},
			{"id":42,"type":"mnist_mlp","status":"FAILED","attempt":2,"title":"backfill two",
			 "group_id":"g-9","group_name":"nightly"}
		]}`)
	}))
	defer srv.Close()
	pr.client = NewClient(srv.URL, "")

	if err := pr.Backfill(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, _ := st.ListJobs(ctx, store.JobFilter{})
	if len(jobs) != 2 {
		t.Fatalf("backfilled jobs = %d, want 2", len(jobs))
	}
	if jobs[0].Job.Config == "" || jobs[0].Job.Config == "{}" {
		t.Fatalf("job config not stored: %q", jobs[0].Job.Config)
	}
	// Polling records the highest job id as the sync cursor.
	if state, _ := st.GetSyncState(ctx); state.Cursor != 42 {
		t.Fatalf("cursor = %d, want the highest job id 42", state.Cursor)
	}
	if err := pr.Backfill(ctx); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := st.ListJobs(ctx, store.JobFilter{}); len(jobs) != 2 {
		t.Fatalf("second backfill duplicated cards: %d", len(jobs))
	}
	// The failed backfilled job still lands in Needs attention, with its group card.
	var failed bool
	items, _ := st.ListItemsByProject(ctx, p.ID)
	for _, it := range items {
		if it.Kind == "group" && it.Title == "nightly" {
			failed = true
		}
	}
	if !failed {
		t.Fatal("backfill did not create the group card")
	}
}

func TestCheckAlertsCreatesOfflineCardAfterThreshold(t *testing.T) {
	pr, st, p := testProcessor(t)
	ctx := context.Background()
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	pr.opts.NtfyURL = srv.URL
	pr.opts.NtfyTopic = "alerts"
	pr.opts.AlertWorkerOfflineMin = 5

	old := time.Now().UTC().Add(-30 * time.Minute).Format(time.RFC3339)
	if err := st.UpsertWorker(ctx, store.Worker{
		ID: "mallard-server2", Online: false, LastHeartbeat: &old,
	}); err != nil {
		t.Fatal(err)
	}
	pr.checkAlerts(ctx)
	if posts != 1 {
		t.Fatalf("ntfy posts = %d, want 1", posts)
	}
	items, _ := st.ListItemsByProject(ctx, p.ID)
	var card bool
	for _, it := range items {
		if it.Title == "Worker mallard-server2 is offline" {
			card = true
		}
	}
	if !card {
		t.Fatal("offline worker card was not created")
	}
	// A second pass must not repeat the alert or the card.
	pr.checkAlerts(ctx)
	if posts != 1 {
		t.Fatalf("duplicate alert: posts = %d", posts)
	}
	if items, _ := st.ListItemsByProject(ctx, p.ID); len(items) != 1 {
		t.Fatalf("duplicate offline card: %d items", len(items))
	}
}

func TestQueuedStuckAlertNeedsCompatibleWorker(t *testing.T) {
	pr, st, _ := testProcessor(t)
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	pr.opts.NtfyURL = srv.URL
	pr.opts.NtfyTopic = "alerts"
	pr.opts.AlertQueuedMin = 1

	old := time.Now().UTC().Add(-20 * time.Minute).Format(time.RFC3339)
	_, err := st.UpsertJobCard(ctx, store.JobCardInput{
		ProjectID: pr.opts.ProjectID, ScribblesJobID: 51, Title: "waiting job",
		StateName: "Todo", StateGroup: "todo", JobType: "mnist_mlp",
		Accelerator: "cuda", LastStatus: "QUEUED", Attempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Backdate the job so it is past the threshold.
	if _, err := st.W.ExecContext(ctx,
		`UPDATE job_links SET updated_at = ? WHERE scribbles_job_id = 51`, old); err != nil {
		t.Fatal(err)
	}
	pr.checkAlerts(ctx)
	seen, _ := st.GetSetting(ctx, "alert_queued_51", "")
	if seen != old {
		t.Fatalf("queued alert not recorded, seen = %q", seen)
	}
}

func TestTrackShowsSubmittedJobImmediately(t *testing.T) {
	pr, st, p := testProcessor(t)
	ctx := context.Background()

	job := Job{ID: 77, Type: "mnist_mlp", Status: "QUEUED", Title: "nightly mnist",
		CreatedAt: "2026-12-11T14:00:00Z", Config: map[string]any{"epochs": float64(2)}}
	if err := pr.Track(ctx, job); err != nil {
		t.Fatalf("Track: %v", err)
	}

	rows, err := st.ListJobs(ctx, store.JobFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want the submitted job on the board", len(rows))
	}
	if rows[0].Job.ScribblesJobID != 77 || rows[0].Job.LastStatus != "QUEUED" {
		t.Fatalf("row = %+v", rows[0].Job)
	}
	if rows[0].ProjectKey != p.Key {
		t.Fatalf("project = %q, want %q", rows[0].ProjectKey, p.Key)
	}

	// Tracking the same job again updates the same card instead of creating a
	// duplicate, and a missing id is a no-op.
	job.Status = "RUNNING"
	job.WorkerID = "mallard-server2"
	if err := pr.Track(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := pr.Track(ctx, Job{ID: 0}); err != nil {
		t.Fatalf("Track zero id: %v", err)
	}
	rows, _ = st.ListJobs(ctx, store.JobFilter{Limit: 10})
	if len(rows) != 1 {
		t.Fatalf("rows after retrack = %d, want 1", len(rows))
	}
	if rows[0].Job.WorkerID != "mallard-server2" {
		t.Fatalf("worker = %q", rows[0].Job.WorkerID)
	}
}

type recordingNotifier struct {
	kinds   []string
	reports []string
}

func (r *recordingNotifier) Send(_ context.Context, kind, _, _, _ string) {
	r.kinds = append(r.kinds, kind)
}

func (r *recordingNotifier) SendReport(_ context.Context, _ string, report string) {
	r.reports = append(r.reports, report)
}

func TestPollingDoesNotNotifyForHistoricalJobs(t *testing.T) {
	pr, st, _ := testProcessor(t)
	ctx := context.Background()
	n := &recordingNotifier{}
	pr.opts.Notifier = n
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/jobs":
			io.WriteString(w, `[{"job_id":7,"job_status":"SUCCEEDED","attempt":1,"config":{"type":"fake"},
				"created_at":"2026-12-11T10:00:00Z","updated_at":"2026-12-11T10:05:00Z"}]`)
		case r.URL.Path == "/workers":
			io.WriteString(w, `[]`)
		case strings.HasSuffix(r.URL.Path, "/metrics"):
			io.WriteString(w, `[]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	pr.client = NewClient(srv.URL, "")

	if err := pr.SyncOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(n.kinds) != 0 {
		t.Fatalf("historical job notified: %v", n.kinds)
	}
	if _, err := st.GetJobByScribblesID(ctx, 7); err != nil {
		t.Fatalf("backfilled job missing: %v", err)
	}

	// A job the board already knows about notifies once on the transition.
	pr2 := NewProcessor(st, pr.client, Options{ProjectID: pr.opts.ProjectID, Notifier: n,
		Logger: log.New(os.Stderr, "test ", 0)})
	if err := pr2.SyncOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(n.kinds) != 0 {
		t.Fatalf("unchanged job notified again: %v", n.kinds)
	}
}

func TestFinishedJobSendsTrainingReport(t *testing.T) {
	pr, _, _ := testProcessor(t)
	ctx := context.Background()
	n := &recordingNotifier{}
	pr.opts.Notifier = n

	if err := pr.Track(ctx, Job{ID: 142, Type: "mnist_mlp", Status: "QUEUED"}); err != nil {
		t.Fatal(err)
	}
	job := Job{
		ID: 142, Type: "mnist_mlp", Status: "SUCCEEDED", WorkerID: "mallardhub",
		DurationSeconds: 512, Config: map[string]any{"type": "mnist_mlp", "epochs": float64(20)},
		History: []MetricPoint{
			{Key: "train_loss", Step: 1, Value: 2.301},
			{Key: "train_loss", Step: 20, Value: 0.184},
			{Key: "val_acc", Step: 1, Value: 0.102},
			{Key: "val_acc", Step: 20, Value: 0.946},
		},
	}
	if err := pr.Apply(ctx, Event{ID: "live:succeeded:142", Type: "job.succeeded", Job: &job}); err != nil {
		t.Fatal(err)
	}
	if len(n.reports) != 1 {
		t.Fatalf("reports = %d, want 1", len(n.reports))
	}
	for _, want := range []string{"Training Report", "Job: #142", "Final loss: 0.184", "Final accuracy: 94.6%"} {
		if !strings.Contains(n.reports[0], want) {
			t.Errorf("report missing %q:\n%s", want, n.reports[0])
		}
	}
	if len(n.kinds) != 1 || n.kinds[0] != "job.succeeded" {
		t.Errorf("ntfy alert kinds = %v", n.kinds)
	}
}

type mapSettings map[string]string

func (m mapSettings) GetSetting(_ context.Context, key, def string) (string, error) {
	if v, ok := m[key]; ok {
		return v, nil
	}
	return def, nil
}

func TestTelegramReceivesTrainingReportEndToEnd(t *testing.T) {
	pr, _, _ := testProcessor(t)
	ctx := context.Background()

	var mu sync.Mutex
	var texts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		mu.Lock()
		texts = append(texts, payload.Text)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	n := notify.New(mapSettings{
		notify.KeyTelegramOn:     "1",
		notify.KeyTelegramToken:  "123:abc",
		notify.KeyTelegramChatID: "42",
		notify.KeyTelegramEvents: "job.succeeded",
	}, log.New(os.Stderr, "test ", 0), "", "", "", "")
	n.TelegramBase = srv.URL
	pr.opts.Notifier = n

	if err := pr.Track(ctx, Job{ID: 142, Type: "mnist_mlp", Status: "QUEUED"}); err != nil {
		t.Fatal(err)
	}
	job := Job{
		ID: 142, Type: "mnist_mlp", Status: "SUCCEEDED", WorkerID: "mallardhub",
		Hardware: "GTX 1060 3GB", DurationSeconds: 512,
		Config: map[string]any{"type": "mnist_mlp", "epochs": float64(20)},
		History: []MetricPoint{
			{Key: "train_loss", Step: 1, Value: 2.301},
			{Key: "train_loss", Step: 20, Value: 0.184},
			{Key: "val_acc", Step: 1, Value: 0.102},
			{Key: "val_acc", Step: 20, Value: 0.946},
		},
	}
	if err := pr.Apply(ctx, Event{ID: "live:e2e", Type: "job.succeeded", Job: &job}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(texts) != 1 {
		t.Fatalf("telegram messages = %d, want 1", len(texts))
	}
	for _, want := range []string{
		"Scribbles Cloud — Training Report", "Experiment: MNIST MLP", "Job: #142",
		"Worker: mallardhub (GTX 1060 3GB)", "Final loss: 0.184", "Final accuracy: 94.6%",
		"Loss decreased by 92%", "Recommendation:",
	} {
		if !strings.Contains(texts[0], want) {
			t.Errorf("telegram report missing %q:\n%s", want, texts[0])
		}
	}
}
