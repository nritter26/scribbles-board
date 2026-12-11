package collector

import (
	"testing"
	"time"
)

func TestNormalizeJoinsSources(t *testing.T) {
	job := Job{
		ID: 5, Status: "succeeded", Type: "mnist_mlp", Hardware: "",
		StartedAt:  time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC),
		FinishedAt: time.Date(2026, 12, 11, 10, 10, 0, 0, time.UTC),
		Config: map[string]any{
			"type": "mnist_mlp", "epochs": float64(20), "learning_rate": 0.001,
			"optimizer": map[string]any{"name": "adam", "weight_decay": 0.0001},
		},
		Requirements: map[string]any{"accelerator": "cuda"},
	}
	points := []MetricPoint{
		{Key: "loss", Step: 1, Value: 0.2},
		{Key: "loss", Step: 0, Value: 2.3},
	}
	ml := MLflowRun{
		ID: "run-1", Name: "mnist_mlp", StartTime: job.StartedAt.Add(-time.Minute),
		Params: map[string]string{"hidden_size": "128", "learning_rate": "0.1"},
		Tags:   map[string]string{"worker": "mallard"},
	}
	run := Normalize(job, points, ml, []Artifact{{Path: "model.pkl", FileSize: 10}}, []string{"log"})
	if run.Experiment != "Mnist Mlp" {
		t.Errorf("experiment = %q", run.Experiment)
	}
	if run.Worker != "mallard" || run.Hardware != "cuda" {
		t.Errorf("worker/hardware = %q %q", run.Worker, run.Hardware)
	}
	if run.MLflowRunID != "run-1" || len(run.Artifacts) != 1 || len(run.Logs) != 1 {
		t.Errorf("joined metadata = %+v", run)
	}
	if run.Duration != 10*time.Minute {
		t.Errorf("duration = %v", run.Duration)
	}
	if run.Params["learning_rate"] != "0.001" {
		t.Errorf("config should win over MLflow: %v", run.Params)
	}
	if run.Params["hidden_size"] != "128" || run.Params["optimizer.name"] != "adam" {
		t.Errorf("flattened params = %v", run.Params)
	}
	if run.Metrics["loss"].Points[0].Step != 0 || run.Metrics["loss"].Points[1].Step != 1 {
		t.Errorf("metrics not sorted: %+v", run.Metrics["loss"])
	}
	if _, ok := run.Param("type"); ok {
		t.Error("type should not be treated as a hyperparameter")
	}
}

func TestNormalizeMissingSources(t *testing.T) {
	job := Job{ID: 9, Status: "FAILED", Error: "CUDA OOM", DurationSeconds: 30}
	run := Normalize(job, nil, MLflowRun{}, nil, nil)
	if run.Experiment != "Scribbles job" {
		t.Errorf("experiment = %q", run.Experiment)
	}
	if len(run.Metrics) != 0 {
		t.Errorf("metrics = %+v", run.Metrics)
	}
	if run.Duration != 30*time.Second || run.Error != "CUDA OOM" {
		t.Errorf("run = %+v", run)
	}
	if run.StartedAt.IsZero() {
		// A zero start is allowed; reports must say the duration source is
		// unknown instead of inventing a time.
		t.Log("no start timestamp, as expected")
	}
}

func TestNormalizeFallsBackToMLflowMetrics(t *testing.T) {
	job := Job{ID: 3, Status: "SUCCEEDED", Type: "x"}
	ml := MLflowRun{ID: "r", Metrics: []MetricPoint{{Key: "val_loss", Step: 4, Value: 0.1}}}
	run := Normalize(job, nil, ml, nil, nil)
	s, ok := run.Series("val_loss")
	if !ok || s.Points[0].Value != 0.1 {
		t.Fatalf("series = %+v", s)
	}
}
