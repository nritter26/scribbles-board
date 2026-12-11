package analyzer

import (
	"testing"
	"time"

	"scribbles-intelligence/internal/collector"
)

func series(key string, values ...float64) collector.Series {
	s := collector.Series{Key: key}
	for i, v := range values {
		s.Points = append(s.Points, collector.Point{Step: i, Value: v})
	}
	return s
}

func run(id int64, status string, started time.Time, loss, acc []float64) collector.Run {
	r := collector.Run{
		JobID: id, Experiment: "MNIST", Status: status, Worker: "w1",
		StartedAt: started, FinishedAt: started.Add(5 * time.Minute),
		Duration: 5 * time.Minute, Metrics: map[string]collector.Series{},
		Params: map[string]string{"learning_rate": "0.001", "dataset": "mnist"},
	}
	if loss != nil {
		r.Metrics["loss"] = series("loss", loss...)
	}
	if acc != nil {
		r.Metrics["val_acc"] = series("val_acc", acc...)
	}
	return r
}

func TestSessionFactsFractionAccuracy(t *testing.T) {
	r := run(1, "SUCCEEDED", time.Now(), []float64{2.3, 0.5, 0.2}, []float64{0.1, 0.8, 0.95})
	r.Artifacts = []collector.Artifact{{Path: "model.pkl"}, {Path: "dir", IsDir: true}}
	r.Logs = []string{"epoch 1"}
	s := SessionFacts(r)
	if !s.Accuracy.Available || s.Accuracy.Final != 95 {
		t.Errorf("accuracy = %+v", s.Accuracy)
	}
	if s.Loss.DeltaPct >= 0 {
		t.Errorf("loss delta = %v", s.Loss.DeltaPct)
	}
	if s.Epochs != 2 {
		t.Errorf("epochs = %d", s.Epochs)
	}
	if s.Stability != "stable" {
		t.Errorf("stability = %s", s.Stability)
	}
	if len(s.Artifacts) != 1 {
		t.Errorf("artifacts = %v", s.Artifacts)
	}
	if s.DurationSeconds != 300 {
		t.Errorf("duration = %v", s.DurationSeconds)
	}
}

func TestSessionMissingMetrics(t *testing.T) {
	s := SessionFacts(run(2, "FAILED", time.Now(), nil, nil))
	if s.Loss.Available || s.Accuracy.Available {
		t.Error("missing metrics should not be available")
	}
	if len(s.Warnings) == 0 {
		t.Error("expected a missing-metric warning")
	}
}

func TestCompareHyperparametersAndBest(t *testing.T) {
	a := run(1, "SUCCEEDED", time.Now().Add(-time.Hour), []float64{1.0, 0.4}, []float64{0.7, 0.85})
	b := run(2, "SUCCEEDED", time.Now(), []float64{1.0, 0.2}, []float64{0.7, 0.93})
	b.Params["learning_rate"] = "0.01"
	c := Compare([]collector.Run{a, b})
	if len(c.Runs) != 2 {
		t.Fatalf("runs = %+v", c.Runs)
	}
	if len(c.Differences) != 1 || c.Differences[0].Key != "learning_rate" {
		t.Fatalf("differences = %+v", c.Differences)
	}
	if c.BestJobID != 2 || c.BestReason != "highest final accuracy" {
		t.Errorf("best = %d %q", c.BestJobID, c.BestReason)
	}
}

func TestCompareRefusesDifferentDatasets(t *testing.T) {
	a := run(1, "SUCCEEDED", time.Now(), []float64{1}, []float64{0.8})
	b := run(2, "SUCCEEDED", time.Now(), []float64{1}, []float64{0.9})
	b.Params["dataset"] = "fashion-mnist"
	c := Compare([]collector.Run{a, b})
	if len(c.Incomparable) == 0 || c.BestJobID != 0 {
		t.Errorf("comparison = %+v", c)
	}
}

func TestImprovementVerdicts(t *testing.T) {
	base := run(1, "SUCCEEDED", time.Now().Add(-2*time.Hour), []float64{1.0, 0.4}, []float64{0.7, 0.85})
	good := run(2, "SUCCEEDED", time.Now().Add(-time.Hour), []float64{1.0, 0.3}, []float64{0.7, 0.92})
	imp := AnalyzeImprovement(good, []collector.Run{base})
	if imp.Verdict != "improved" || imp.Baseline.JobID != 1 {
		t.Errorf("improved = %+v", imp)
	}
	if imp.AccuracyDeltaPP < 6.9 {
		t.Errorf("accuracy delta = %v", imp.AccuracyDeltaPP)
	}

	bad := run(3, "SUCCEEDED", time.Now(), []float64{1.0, 0.6}, []float64{0.7, 0.80})
	imp = AnalyzeImprovement(bad, []collector.Run{base, good})
	if imp.Verdict != "regressed" {
		t.Errorf("regressed = %+v", imp)
	}

	mixed := run(4, "SUCCEEDED", time.Now(), []float64{1.0, 0.2}, []float64{0.7, 0.80})
	imp = AnalyzeImprovement(mixed, []collector.Run{base})
	if imp.Verdict != "mixed" {
		t.Errorf("mixed = %+v", imp)
	}
}

func TestImprovementFirstRun(t *testing.T) {
	r := run(1, "SUCCEEDED", time.Now(), []float64{1}, []float64{0.9})
	imp := AnalyzeImprovement(r, nil)
	if imp.Verdict != "first-run" {
		t.Errorf("verdict = %s", imp.Verdict)
	}
}

func TestBuildFleet(t *testing.T) {
	now := time.Now()
	workers := []collector.Worker{
		{ID: "mallard", Online: true, Slots: 2, GPU: "GTX 1060"},
		{ID: "idle", Online: true, Slots: 1},
	}
	jobs := []collector.Job{
		{ID: 1, WorkerID: "mallard", Status: "SUCCEEDED", DurationSeconds: 3600},
		{ID: 2, WorkerID: "mallard", Status: "FAILED", DurationSeconds: 1800},
		{ID: 3, WorkerID: "", Status: "SUCCEEDED", DurationSeconds: 60},
	}
	f := BuildFleet(workers, jobs, now.Add(-6*time.Hour), now, ClusterHealth{CPUPercent: 25, HasCPU: true})
	if f.TotalJobs != 3 || f.Succeeded != 2 || f.Failed != 1 || f.UnattributedJobs != 1 {
		t.Errorf("fleet counts = %+v", f)
	}
	if f.SuccessRate < 66 || f.SuccessRate > 67 {
		t.Errorf("success rate = %v", f.SuccessRate)
	}
	if f.ActiveWorkers != 2 || f.IdleWorkers != 1 {
		t.Errorf("workers = %+v", f.Workers)
	}
	if f.Workers[0].ID != "mallard" || f.Workers[0].UtilisationEstimate <= 0 {
		t.Errorf("worker stat = %+v", f.Workers[0])
	}
}

func TestBuildDailyIncludesCrossMidnightJobs(t *testing.T) {
	now := time.Now()
	from := now.Add(-12 * time.Hour)
	job := collector.Job{ID: 1, Type: "long_run", Status: "SUCCEEDED", CreatedAt: from.Add(-6 * time.Hour), FinishedAt: now.Add(-time.Hour)}
	r := run(1, "SUCCEEDED", from.Add(-6*time.Hour), []float64{1, 0.2}, nil)
	r.FinishedAt = now.Add(-time.Hour)
	d := BuildDaily(nil, []collector.Job{job}, []collector.Run{r}, from, now, ClusterHealth{})
	if d.Fleet.TotalJobs != 1 || d.ByType["long_run"] != 1 {
		t.Errorf("cross-midnight daily = %+v", d)
	}
}

func TestBuildDaily(t *testing.T) {
	now := time.Now()
	from, to := now.Add(-24*time.Hour), now
	r := run(1, "SUCCEEDED", now.Add(-time.Hour), []float64{1, 0.2}, []float64{0.7, 0.9})
	d := BuildDaily(nil, []collector.Job{{ID: 1, Type: "mnist_mlp", Status: "SUCCEEDED", CreatedAt: now.Add(-time.Hour)}}, []collector.Run{r}, from, to, ClusterHealth{})
	if d.ByType["mnist_mlp"] != 1 || len(d.TopRuns) != 1 {
		t.Errorf("daily counts = %+v", d)
	}
	if d.Fleet.IdleWorkers != 0 {
		// No workers were supplied; idle must not be invented.
		t.Errorf("idle workers = %d", d.Fleet.IdleWorkers)
	}
	if d.Day != from.Format("2006-01-02") {
		t.Errorf("day = %s", d.Day)
	}
}
