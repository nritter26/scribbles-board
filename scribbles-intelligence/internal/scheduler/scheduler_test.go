package scheduler

import (
	"context"
	"errors"
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"scribbles-intelligence/config"
	"scribbles-intelligence/internal/analyzer"
	"scribbles-intelligence/internal/collector"
	"scribbles-intelligence/internal/reporter"
	"scribbles-intelligence/internal/state"
)

type fakeSource struct {
	jobs    []collector.Job
	workers []collector.Worker
	runs    map[int64]collector.Run
	cluster analyzer.ClusterHealth
}

func (f *fakeSource) Jobs(context.Context) ([]collector.Job, error) { return f.jobs, nil }
func (f *fakeSource) Workers(context.Context) ([]collector.Worker, error) {
	return f.workers, nil
}
func (f *fakeSource) FetchRun(_ context.Context, id int64) (collector.Run, []string, error) {
	run, ok := f.runs[id]
	if !ok {
		return collector.Run{}, nil, errors.New("run missing")
	}
	return run, nil, nil
}
func (f *fakeSource) ClusterHealth(context.Context) analyzer.ClusterHealth { return f.cluster }

type fakeSender struct {
	enabled bool
	sent    []string
	fail    bool
}

func (f *fakeSender) Enabled() bool { return f.enabled }
func (f *fakeSender) Send(_ context.Context, text string) (int64, error) {
	if f.fail {
		return 0, errors.New("telegram down")
	}
	f.sent = append(f.sent, text)
	return int64(len(f.sent)), nil
}

type fakeNarrator struct{ text string }

func (f fakeNarrator) Analyze(context.Context, reporter.Report) (string, error) {
	return f.text, nil
}

func testConfig() config.Config {
	return config.Config{
		ScribblesURL: "http://scribbles", PollInterval: time.Minute,
		FleetInterval: 6 * time.Hour, DailyAt: "23:59", WeeklyAt: "Sun 23:59",
		Timezone: "UTC", TelegramToken: "t", TelegramChatID: "1",
	}
}

func newTestScheduler(t *testing.T, source *fakeSource, sender *fakeSender, now time.Time) (*Scheduler, *state.Store) {
	t.Helper()
	store, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	s := New(testConfig(), store, source, fakeNarrator{text: "model analysis"}, sender, log.New(io.Discard, "", 0))
	s.now = func() time.Time { return now }
	return s, store
}

func sampleRun(id int64, status string, started time.Time) collector.Run {
	return collector.Run{
		JobID: id, Experiment: "MNIST", Status: status, Worker: "mallard",
		Hardware: "GTX 1060", StartedAt: started, FinishedAt: started.Add(5 * time.Minute),
		Duration: 5 * time.Minute,
		Metrics: map[string]collector.Series{
			"loss":    {Key: "loss", Points: []collector.Point{{Step: 0, Value: 2.3}, {Step: 1, Value: 0.2}}},
			"val_acc": {Key: "val_acc", Points: []collector.Point{{Step: 0, Value: 0.1}, {Step: 1, Value: 0.94}}},
		},
		Params: map[string]string{"learning_rate": "0.001"},
	}
}

func TestBootstrapSuppressesHistory(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	job := collector.Job{ID: 1, Status: "SUCCEEDED", CreatedAt: now.Add(-time.Hour)}
	source := &fakeSource{jobs: []collector.Job{job}}
	sender := &fakeSender{enabled: true}
	s, store := newTestScheduler(t, source, sender, now)
	if err := s.bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 0 {
		t.Fatalf("bootstrap sent %d messages", len(sender.sent))
	}
	if ok, _ := store.Bootstrapped(); !ok {
		t.Error("bootstrap flag missing")
	}
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 0 {
		t.Errorf("historical job was reported: %v", sender.sent)
	}
}

func TestSessionReportAndDedupe(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	run := sampleRun(2, "SUCCEEDED", now.Add(-10*time.Minute))
	source := &fakeSource{
		jobs: []collector.Job{{ID: 2, Status: "SUCCEEDED", GroupID: "", CreatedAt: now.Add(-time.Hour)}},
		runs: map[int64]collector.Run{2: run},
	}
	sender := &fakeSender{enabled: true}
	s, store := newTestScheduler(t, source, sender, now)
	store.MarkBootstrapped()
	store.MarkSeen(2, "RUNNING", false)

	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 {
		t.Fatalf("sent = %d: %v", len(sender.sent), sender.sent)
	}
	text := sender.sent[0]
	for _, want := range []string{"Training Report", "MNIST", "94.0%", "model analysis"} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q:\n%s", want, text)
		}
	}
	status, _, _ := store.Seen(2)
	if status != "SUCCEEDED" {
		t.Errorf("status = %q", status)
	}
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 {
		t.Errorf("duplicate session report: %d", len(sender.sent))
	}
}

func TestSessionFailureReleasesClaim(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	source := &fakeSource{
		jobs: []collector.Job{{ID: 3, Status: "SUCCEEDED", CreatedAt: now.Add(-time.Hour)}},
		runs: map[int64]collector.Run{3: sampleRun(3, "SUCCEEDED", now.Add(-time.Hour))},
	}
	sender := &fakeSender{enabled: true, fail: true}
	s, store := newTestScheduler(t, source, sender, now)
	store.MarkBootstrapped()

	if err := s.SyncOnce(context.Background()); err == nil {
		t.Fatal("expected delivery error")
	}
	sender.fail = false
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 {
		t.Errorf("retry after failure sent = %d", len(sender.sent))
	}
}

func TestGroupComparisonAndImprovement(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	oldRun := sampleRun(10, "SUCCEEDED", now.Add(-2*time.Hour))
	oldRun.Metrics["val_acc"] = collector.Series{Key: "val_acc", Points: []collector.Point{{Step: 1, Value: 0.88}}}
	newRun := sampleRun(11, "SUCCEEDED", now.Add(-30*time.Minute))
	source := &fakeSource{
		jobs: []collector.Job{
			{ID: 10, Status: "SUCCEEDED", GroupID: "g1", CreatedAt: now.Add(-2 * time.Hour)},
			{ID: 11, Status: "SUCCEEDED", GroupID: "g1", CreatedAt: now.Add(-time.Hour)},
		},
		runs: map[int64]collector.Run{10: oldRun, 11: newRun},
	}
	sender := &fakeSender{enabled: true}
	s, store := newTestScheduler(t, source, sender, now)
	store.MarkBootstrapped()

	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	var comparison, improvement bool
	for _, text := range sender.sent {
		if strings.Contains(text, "Run Comparison") {
			comparison = true
		}
		if strings.Contains(text, "Improvement Analysis") {
			improvement = true
		}
	}
	if !comparison || !improvement {
		t.Fatalf("group reports missing (comparison=%v improvement=%v): %d messages", comparison, improvement, len(sender.sent))
	}
	if len(sender.sent) != 4 {
		t.Errorf("sent = %d, want 2 sessions + comparison + improvement", len(sender.sent))
	}
}

func TestFleetTrigger(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	source := &fakeSource{
		workers: []collector.Worker{{ID: "mallard", Online: true, Slots: 1}},
	}
	sender := &fakeSender{enabled: true}
	s, store := newTestScheduler(t, source, sender, now)
	store.MarkBootstrapped()
	s.lastFleetBucket = "old"

	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 || !strings.Contains(sender.sent[0], "Fleet Report") {
		t.Fatalf("sent = %v", sender.sent)
	}
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 {
		t.Errorf("duplicate fleet report: %d", len(sender.sent))
	}
}

func TestDailyTrigger(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	source := &fakeSource{
		jobs:    []collector.Job{{ID: 4, Type: "mnist_mlp", Status: "SUCCEEDED", CreatedAt: now.Add(-time.Hour)}},
		runs:    map[int64]collector.Run{4: sampleRun(4, "SUCCEEDED", now.Add(-time.Hour))},
		workers: []collector.Worker{{ID: "mallard", Online: true, Slots: 1}},
	}
	sender := &fakeSender{enabled: true}
	s, store := newTestScheduler(t, source, sender, now)
	s.cfg.DailyAt = "08:00"
	store.MarkBootstrapped()
	store.MarkSeen(4, "SUCCEEDED", true)

	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 || !strings.Contains(sender.sent[0], "Daily Report") {
		t.Fatalf("sent = %v", sender.sent)
	}
	if !strings.Contains(sender.sent[0], "mnist_mlp") {
		t.Errorf("daily missing experiment:\n%s", sender.sent[0])
	}
}

func TestWeeklyTrigger(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC) // Monday
	source := &fakeSource{}
	sender := &fakeSender{enabled: true}
	cfg := testConfig()
	cfg.DailyAt = "23:59"
	cfg.WeeklyAt = "Mon 08:00"
	store, _ := state.Open(filepath.Join(t.TempDir(), "state.db"))
	defer store.Close()
	s := New(cfg, store, source, fakeNarrator{}, sender, log.New(io.Discard, "", 0))
	s.now = func() time.Time { return now }
	store.MarkBootstrapped()

	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 1 || !strings.Contains(sender.sent[0], "Weekly Report") {
		t.Fatalf("sent = %v", sender.sent)
	}
}

func TestDisabledTelegramMarksSeen(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	source := &fakeSource{
		jobs: []collector.Job{{ID: 5, Status: "FAILED", CreatedAt: now.Add(-time.Hour)}},
		runs: map[int64]collector.Run{5: sampleRun(5, "FAILED", now.Add(-time.Hour))},
	}
	sender := &fakeSender{enabled: false}
	s, store := newTestScheduler(t, source, sender, now)
	store.MarkBootstrapped()
	if err := s.SyncOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sender.sent) != 0 {
		t.Error("disabled sender received a report")
	}
	if status, _, _ := store.Seen(5); status != "FAILED" {
		t.Errorf("status = %q", status)
	}
}
