package scribbles

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"testing"

	"scribbles/internal/db"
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
