package dashboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"scribbles-intelligence/internal/analyzer"
	"scribbles-intelligence/internal/collector"
)

type fakeSource struct {
	jobs    []collector.Job
	workers []collector.Worker
	runs    []collector.MLflowRun
	history map[string][]collector.MetricPoint
	prom    PrometheusWorkers
	err     error
	cluster analyzer.ClusterHealth
	asked   []string
}

func (f *fakeSource) Jobs(context.Context) ([]collector.Job, error) {
	return f.jobs, f.err
}
func (f *fakeSource) Workers(context.Context) ([]collector.Worker, error) {
	return f.workers, f.err
}
func (f *fakeSource) MLflowRuns(context.Context) ([]collector.MLflowRun, error) {
	return f.runs, f.err
}
func (f *fakeSource) MetricHistory(_ context.Context, runID, key string) ([]collector.MetricPoint, error) {
	f.asked = append(f.asked, runID+"/"+key)
	if f.history == nil {
		return nil, nil
	}
	return f.history[key], nil
}
func (f *fakeSource) ClusterHealth(context.Context) analyzer.ClusterHealth { return f.cluster }
func (f *fakeSource) PrometheusWorkers(context.Context) (PrometheusWorkers, error) {
	return f.prom, nil
}

func newFakeSource() *fakeSource {
	now := time.Now()
	return &fakeSource{
		jobs: []collector.Job{{ID: 42, Type: "mnist_mlp", Status: "SUCCEEDED", WorkerID: "mallard", CreatedAt: now, Hardware: "GTX 1060"}},
		workers: []collector.Worker{
			{ID: "mallard", Online: true, Status: "ONLINE", Slots: 2, GPU: "GTX 1060", GPUMemoryMB: 3072, FreeVRAMMB: 1200, FreeRAMMB: 4096, LastSeen: now},
		},
		runs: []collector.MLflowRun{
			{
				ID: "r1", Name: "mnist-sweep", Status: "FINISHED", StartTime: now,
				Metrics: []collector.MetricPoint{
					{Key: "train_loss", Step: 2, Value: 0.1},
					{Key: "val_loss", Step: 2, Value: 0.2},
					{Key: "val_acc", Step: 2, Value: 0.94},
					{Key: "learning_rate", Step: 2, Value: 0.001},
					{Key: "avg_cpu_percent", Step: 2, Value: 88},
				},
				Params: map[string]string{"learning_rate": "0.001", "batch_size": "64"},
			},
			{ID: "r0", Name: "older-run", Status: "FINISHED", StartTime: now.Add(-time.Hour), Metrics: []collector.MetricPoint{{Key: "val_loss", Step: 1, Value: 0.5}}},
		},
		history: map[string][]collector.MetricPoint{
			"train_loss":      {{Step: 0, Value: 0.9}, {Step: 1, Value: 0.4}, {Step: 2, Value: 0.1}},
			"val_loss":        {{Step: 0, Value: 1.1}, {Step: 1, Value: 0.6}, {Step: 2, Value: 0.2}},
			"val_acc":         {{Step: 0, Value: 0.5}, {Step: 1, Value: 0.8}, {Step: 2, Value: 0.94}},
			"learning_rate":   {{Step: 0, Value: 0.01}, {Step: 2, Value: 0.001}},
			"avg_cpu_percent": {{Step: 0, Value: 80}, {Step: 2, Value: 88}},
		},
		prom: PrometheusWorkers{
			Workers: []WorkerLoad{
				{Worker: "mallard", Type: "k3s node", CPUPercent: 47.5, MemoryPercent: 62.1, Pods: 9, GPUs: 1, HasCPU: true, HasMemory: true, HasPods: true, HasGPUs: true},
				{Worker: "mpc-i7-g10", Type: "docker · cpu-only", CPUPercent: 12, HasCPU: true},
			},
			GPUs: []GPUDevice{
				{Name: "nvidia-3090", UtilPercent: 88, VRAMPercent: 71, TempC: 64, HasUtil: true, HasVRAM: true, HasTemp: true},
			},
		},
		cluster: analyzer.ClusterHealth{CPUPercent: 31, MemoryPercent: 55, DiskUsedPercent: 61, HasCPU: true, HasMemory: true, HasDisk: true},
	}
}

func TestDashboardRendersTrainingAndWorkerData(t *testing.T) {
	src := newFakeSource()
	h := New(src)
	h.Now = func() time.Time { return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC) }
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Scribbles <span>Intelligence</span>", "Cluster CPU", "31.0%", "55.0%", "61.0%",
		"mnist-sweep", "94.0%", "learning_rate=0.001", "mallard", "GTX 1060",
		"1.2 GB", "#42", "mnist_mlp", "<svg", "polyline",
		// richer training charts: loss overlays plus an additional scalar metric
		"Training curves · MLflow", "charting mnist-sweep", "<strong>Loss</strong>", "train_loss", "val_loss",
		"<strong>Accuracy</strong>", "val_acc", "learning_rate · last", "steps 0–2", "class=\"grid\"",
		// resource curves are not duplicated as training charts
		// per-worker Prometheus tables
		"Worker load · Prometheus", "k3s node", "47.5%", "62.1%", "GPU exporters · Prometheus",
		"nvidia-3090", "88.0%", "71.0%", "64.0000 °C",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
	}
	if strings.Contains(body, "avg_cpu_percent · last") {
		t.Errorf("resource metric should not render as a training chart:\n%s", body)
	}
	if len(src.asked) != 4 {
		t.Errorf("history requests = %v, want 4 (2 loss, 1 acc, 1 other)", src.asked)
	}
}

func TestDashboardChartsSelectedRun(t *testing.T) {
	src := newFakeSource()
	h := New(src)
	h.Now = time.Now
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/dashboard?run=r0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "charting older-run") {
		t.Errorf("selected run not charted:\n%s", body)
	}
	for _, asked := range src.asked {
		if !strings.HasPrefix(asked, "r0/") {
			t.Errorf("fetched history for %q, want r0 only", asked)
		}
	}
	if strings.Contains(body, "charting mnist-sweep") {
		t.Errorf("latest run still labelled as charted")
	}
}

func TestDashboardDegradesWhenSourcesFail(t *testing.T) {
	h := New(&fakeSource{err: errors.New("connection refused")})
	h.Now = time.Now
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "connection refused") || !strings.Contains(body, "No MLflow run") {
		t.Errorf("warnings missing:\n%s", body)
	}
}

func TestDashboardMethodsAndEmptySource(t *testing.T) {
	h := New(nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "no data source configured") {
		t.Errorf("empty dashboard = %d %s", rec.Code, rec.Body.String())
	}
}
