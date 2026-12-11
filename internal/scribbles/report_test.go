package scribbles

import (
	"strings"
	"testing"
)

func sampleReportJob() Job {
	return Job{
		ID: 142, Type: "mnist_mlp", Status: "SUCCEEDED",
		WorkerID: "mallardhub", Hardware: "GTX 1060 3GB", DurationSeconds: 512,
		Config: map[string]any{"type": "mnist_mlp", "epochs": float64(20)},
		History: []MetricPoint{
			{Key: "train_loss", Step: 1, Value: 2.301},
			{Key: "train_loss", Step: 10, Value: 0.502},
			{Key: "train_loss", Step: 20, Value: 0.184},
			{Key: "val_acc", Step: 1, Value: 0.102},
			{Key: "val_acc", Step: 10, Value: 0.870},
			{Key: "val_acc", Step: 20, Value: 0.946},
			{Key: "peak_gpu_memory_mb", Step: 20, Value: 1843},
			{Key: "cpu_percent", Step: 10, Value: 60},
			{Key: "cpu_percent", Step: 20, Value: 68},
			{Key: "peak_ram_mb", Step: 20, Value: 3277},
		},
	}
}

func TestBuildTrainingReport(t *testing.T) {
	report := BuildTrainingReport(sampleReportJob())
	for _, want := range []string{
		"Scribbles Cloud — Training Report",
		"Experiment: MNIST MLP",
		"Job: #142",
		"Worker: mallardhub (GTX 1060 3GB)",
		"Duration: 8m 32s",
		"Initial loss: 2.301",
		"Final loss: 0.184",
		"Initial accuracy: 10.2%",
		"Final accuracy: 94.6%",
		"Epochs: 20",
		"Loss decreased by 92%",
		"Accuracy improved by 84.4 percentage points.",
		"Peak GPU memory: 1.8 GB",
		"Average CPU utilization: 64%",
		"Peak RAM: 3.2 GB",
		"The model showed consistent convergence",
		"longer training schedule",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report missing %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "ntfy") {
		t.Errorf("report should not mention ntfy:\n%s", report)
	}
}

func TestBuildTrainingReportFailedAndSparse(t *testing.T) {
	failed := Job{ID: 9, Type: "fake", Status: "FAILED", Error: "worker stopped", DurationSeconds: 30}
	report := BuildTrainingReport(failed)
	for _, want := range []string{"(failed)", "Job: #9", "Worker: not reported by the API", "worker stopped", "Recommendation:"} {
		if !strings.Contains(report, want) {
			t.Errorf("failed report missing %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "Initial loss") {
		t.Errorf("failed report invented metrics:\n%s", report)
	}

	sparse := BuildTrainingReport(Job{ID: 10, Status: "SUCCEEDED", Config: map[string]any{}})
	if !strings.Contains(sparse, "did not report enough metric history") {
		t.Errorf("sparse report = %s", sparse)
	}
}

func TestReportMarksInstability(t *testing.T) {
	job := sampleReportJob()
	job.History = []MetricPoint{
		{Key: "loss", Step: 1, Value: 1.0},
		{Key: "loss", Step: 2, Value: 2.0},
		{Key: "loss", Step: 3, Value: 1.2},
		{Key: "loss", Step: 4, Value: 2.4},
		{Key: "loss", Step: 5, Value: 1.1},
	}
	report := BuildTrainingReport(job)
	if !strings.Contains(report, "training instability") {
		t.Errorf("expected instability analysis:\n%s", report)
	}
}
