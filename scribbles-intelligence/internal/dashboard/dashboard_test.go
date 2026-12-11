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
	history []collector.MetricPoint
	err     error
	cluster analyzer.ClusterHealth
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
func (f *fakeSource) MetricHistory(context.Context, string, string) ([]collector.MetricPoint, error) {
	return f.history, nil
}
func (f *fakeSource) ClusterHealth(context.Context) analyzer.ClusterHealth { return f.cluster }

func TestDashboardRendersTrainingAndWorkerData(t *testing.T) {
	src := &fakeSource{
		jobs: []collector.Job{{ID: 42, Type: "mnist_mlp", Status: "SUCCEEDED", WorkerID: "mallard", CreatedAt: time.Now(), Hardware: "GTX 1060"}},
		workers: []collector.Worker{
			{ID: "mallard", Online: true, Status: "ONLINE", Slots: 2, GPU: "GTX 1060", GPUMemoryMB: 3072, FreeVRAMMB: 1200, FreeRAMMB: 4096, LastSeen: time.Now()},
		},
		runs: []collector.MLflowRun{{
			ID: "r1", Name: "mnist-sweep", Status: "FINISHED", StartTime: time.Now(),
			Metrics: []collector.MetricPoint{{Key: "val_loss", Step: 1, Value: 0.2}, {Key: "val_acc", Step: 1, Value: 0.94}},
			Params:  map[string]string{"learning_rate": "0.001", "batch_size": "64"},
		}},
		history: []collector.MetricPoint{{Step: 0, Value: 0.9}, {Step: 1, Value: 0.2}},
		cluster: analyzer.ClusterHealth{CPUPercent: 31, MemoryPercent: 55, DiskUsedPercent: 61, HasCPU: true, HasMemory: true, HasDisk: true},
	}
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
		"mnist-sweep", "94.0%", "0.2000", "learning_rate=0.001", "mallard", "GTX 1060",
		"1.2 GB", "#42", "mnist_mlp", "<svg", "polyline",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q", want)
		}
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
