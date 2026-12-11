package reporter

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"scribbles-intelligence/internal/analyzer"
	"scribbles-intelligence/internal/collector"
)

func metric(available bool, initial, final float64) analyzer.MetricSummary {
	return analyzer.MetricSummary{Available: available, Initial: initial, Final: final, DeltaPct: -90, DeltaPP: 80}
}

func TestSessionReport(t *testing.T) {
	s := analyzer.Session{
		Experiment: "MNIST MLP", JobID: 142, Status: "SUCCEEDED", Worker: "mallard",
		Hardware: "GTX 1060", DurationSeconds: 512,
		Loss: metric(true, 2.3, 0.18), Accuracy: metric(true, 10.2, 94.6),
		Epochs: 20, Stability: "stable",
		Resources: analyzer.ResourceSummary{HasGPU: true, GPUMemoryMB: 1843, HasCPU: true, CPUPercent: 64, HasRAM: true, RAMMB: 3277},
		Artifacts: []string{"model.pkl"},
	}
	text := NewSession(s, nil).Render("")
	for _, want := range []string{
		"Scribbles Cloud — Training Report", "MNIST MLP", "Job: #142",
		"mallard (GTX 1060)", "8m 32s", "Initial loss: 2.3000", "Final loss: 0.1800",
		"94.6%", "Loss decreased by 90%", "Peak GPU memory: 1.8 GB",
		"Average CPU utilization: 64%", "model.pkl", "🧠 Analysis", "Recommendation:",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("session report missing %q\n%s", want, text)
		}
	}
}

func TestFailedSessionAndMissingMetrics(t *testing.T) {
	s := analyzer.Session{Experiment: "Broken", JobID: 2, Status: "FAILED", Error: "CUDA OOM", Stability: "unknown"}
	text := NewSession(s, nil).Render("")
	if !strings.Contains(text, "(failed)") || !strings.Contains(text, "CUDA OOM") || !strings.Contains(text, "did not complete") {
		t.Errorf("failed report = %s", text)
	}
	if strings.Contains(text, "Final loss") || strings.Contains(text, "0.0%") {
		t.Errorf("missing metrics must be omitted:\n%s", text)
	}
}

func TestComparisonReport(t *testing.T) {
	c := analyzer.Comparison{
		Experiment: "MNIST",
		Runs: []analyzer.RunSummary{
			{JobID: 1, Status: "SUCCEEDED", Accuracy: metric(true, 70, 85), Loss: metric(true, 1, 0.4)},
			{JobID: 2, Status: "SUCCEEDED", Accuracy: metric(true, 70, 93), Loss: metric(true, 1, 0.2)},
		},
		Differences: []analyzer.ParamDifference{{Key: "learning_rate", Values: map[int64]string{1: "0.001", 2: "0.01"}}},
		BestJobID:   2, BestReason: "highest final accuracy",
	}
	text := NewComparison(c).Render("")
	for _, want := range []string{"Run Comparison", "Runs: 2 (2 succeeded", "learning rate", "#1=0.001", "#2=0.01", "Best run: #2", "Run #2 ranked first"} {
		if !strings.Contains(text, want) {
			t.Errorf("comparison missing %q\n%s", want, text)
		}
	}
}

func TestFirstRunImprovementReport(t *testing.T) {
	imp := analyzer.Improvement{Current: analyzer.RunSummary{JobID: 3}, Verdict: "first-run"}
	text := NewImprovement(imp).Render("")
	if !strings.Contains(text, "Baseline: none yet") || strings.Contains(text, "Baseline: #0") {
		t.Errorf("first-run baseline:\n%s", text)
	}
}

func TestImprovementReport(t *testing.T) {
	imp := analyzer.Improvement{
		Current:         analyzer.RunSummary{JobID: 3, Status: "SUCCEEDED", Accuracy: metric(true, 70, 94)},
		Baseline:        analyzer.RunSummary{JobID: 2, Status: "SUCCEEDED", Accuracy: metric(true, 70, 92)},
		BaselineKind:    "previous successful run",
		Verdict:         "improved",
		AccuracyDeltaPP: 2,
		LossDeltaPct:    -10,
		ChangedParams:   []string{"learning_rate"},
		Reasons:         []string{"final accuracy moved +2.0 pp"},
	}
	text := NewImprovement(imp).Render("")
	for _, want := range []string{"Improvement Analysis", "Verdict: IMPROVED", "+2.0 pp", "learning_rate", "beat #2"} {
		if !strings.Contains(text, want) {
			t.Errorf("improvement missing %q\n%s", want, text)
		}
	}
}

func TestFleetReport(t *testing.T) {
	f := analyzer.Fleet{
		Window: "6h0m", ActiveWorkers: 2, IdleWorkers: 1, TotalJobs: 4,
		Succeeded: 3, Failed: 1, SuccessRate: 75, TotalDurationSeconds: 3600,
		MeanDurationSeconds: 900,
		Workers: []analyzer.WorkerStat{
			{ID: "mallard", Online: true, Slots: 2, Jobs: 4, Succeeded: 3, Failed: 1, SuccessRate: 75, DurationSeconds: 3600, UtilisationEstimate: 30, GPU: "GTX 1060"},
		},
		Cluster: analyzer.ClusterHealth{CPUPercent: 32, MemoryPercent: 54, DiskUsedPercent: 61, HasCPU: true, HasMemory: true, HasDisk: true},
	}
	text := NewFleet(f).Render("")
	for _, want := range []string{"Fleet Report", "2 online · 1 idle", "75.0%", "mallard", "30% utilisation", "CPU 32%", "contributed the most"} {
		if !strings.Contains(text, want) {
			t.Errorf("fleet missing %q\n%s", want, text)
		}
	}
}

func TestDailyReport(t *testing.T) {
	d := analyzer.Daily{
		Day: "2026-12-12",
		Fleet: analyzer.Fleet{
			TotalJobs: 2, Succeeded: 1, Failed: 1, SuccessRate: 50, TotalDurationSeconds: 1800,
			ActiveWorkers: 1, IdleWorkers: 0,
		},
		ByType:    map[string]int{"mnist_mlp": 2},
		TopRuns:   []analyzer.RunSummary{{JobID: 4, Experiment: "MNIST", Accuracy: metric(true, 70, 90)}},
		Anomalies: []string{"50% of completed jobs failed"},
	}
	text := NewDaily(d, Daily).Render("")
	for _, want := range []string{"Daily Report", "Day: 2026-12-12", "Experiments: mnist_mlp 2", "Top runs", "Anomalies", "50%"} {
		if !strings.Contains(text, want) {
			t.Errorf("daily missing %q\n%s", want, text)
		}
	}
	weekly := NewDaily(d, Weekly).Render("")
	if !strings.Contains(weekly, "Weekly Report") {
		t.Errorf("weekly title missing:\n%s", weekly)
	}
}

func TestFactsJSON(t *testing.T) {
	s := analyzer.Session{JobID: 1, Experiment: "MNIST", Loss: metric(true, 1, 0.1)}
	raw, err := NewSession(s, []string{"partial"}).FactsJSON()
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["type"] != "session" {
		t.Errorf("type = %v", payload["type"])
	}
	facts, ok := payload["facts"].(map[string]any)
	if !ok || facts["session"] == nil {
		t.Errorf("facts = %#v", payload["facts"])
	}
}

func TestDeterministicFallbackWhenLLMEmpty(t *testing.T) {
	s := analyzer.Session{JobID: 1, Status: "SUCCEEDED", Stability: "stable"}
	text := NewSession(s, nil).Render("   ")
	if !strings.Contains(text, "The loss curve was stable") {
		t.Errorf("fallback analysis missing:\n%s", text)
	}
}

func TestSplitMessage(t *testing.T) {
	chunks := SplitMessage(strings.Repeat("line\n", 2000), 4000)
	if len(chunks) < 2 {
		t.Fatalf("chunks = %d", len(chunks))
	}
	for _, chunk := range chunks {
		if len([]rune(chunk)) > 4000 {
			t.Errorf("chunk too long: %d", len([]rune(chunk)))
		}
	}
	if got := SplitMessage("", 4000); got != nil {
		t.Errorf("empty = %v", got)
	}
}

func TestReportKey(t *testing.T) {
	if got := NewSession(analyzer.Session{JobID: 7}, nil).Key(); got != "session:7" {
		t.Errorf("key = %q", got)
	}
	day := analyzer.Daily{Day: "2026-12-12"}
	if got := NewDaily(day, Daily).Key(); got != "daily:2026-12-12" {
		t.Errorf("daily key = %q", got)
	}
}

// Keep the collector import meaningful for a realistic run summary in tests.
var _ = collector.Run{}
var _ = time.Now
