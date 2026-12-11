package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestScribblesJobsWorkersAndMetrics(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/jobs", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("missing bearer token: %q", r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{"jobs":[{"job_id":42,"job_status":"SUCCEEDED","config":{"type":"mnist_mlp","epochs":2},"mlflow_run_id":"run-1","created_at":"2026-12-11T10:00:00.123456Z"}]}`))
	})
	mux.HandleFunc("/jobs/42/metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"key":"loss","step":0,"value":2.3,"ts":"2026-12-11T10:00:01Z"},{"key":"loss","step":1,"value":0.2}]`))
	})
	mux.HandleFunc("/workers", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"workers":[{"worker_id":"mallard","status":"ONLINE","max_concurrent_jobs":2,"available_memory_mb":4096,"last_seen_at":"2026-12-11T10:00:00Z","capabilities":{"gpu":{"name":"GTX 1060","total_vram_mb":3072,"available_vram_mb":1200}}}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := &ScribblesClient{BaseURL: srv.URL, Token: "secret", HTTP: srv.Client()}
	jobs, err := c.Jobs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].ID != 42 || jobs[0].Status != "SUCCEEDED" || jobs[0].Type != "mnist_mlp" {
		t.Fatalf("jobs = %+v", jobs)
	}
	if jobs[0].CreatedAt.IsZero() {
		t.Error("created_at was not parsed")
	}
	points, err := c.Metrics(context.Background(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 || points[0].Key != "loss" || points[1].Value != 0.2 {
		t.Fatalf("points = %+v", points)
	}
	workers, err := c.Workers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 1 {
		t.Fatalf("workers = %+v", workers)
	}
	w := workers[0]
	if w.ID != "mallard" || !w.Online || w.Slots != 2 || w.FreeRAMMB != 4096 || w.FreeVRAMMB != 1200 || w.GPU != "GTX 1060" {
		t.Errorf("worker = %+v", w)
	}
}

func TestScribblesJobDetailFallsBackToList(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/jobs/7", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	})
	mux.HandleFunc("/jobs", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":7,"status":"FAILED","error":"OOM"}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := &ScribblesClient{BaseURL: srv.URL, HTTP: srv.Client()}
	job, err := c.Job(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != "FAILED" || job.Error != "OOM" {
		t.Errorf("job = %+v", job)
	}
}

func TestScribblesErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := &ScribblesClient{BaseURL: srv.URL, HTTP: srv.Client()}
	if _, err := c.Jobs(context.Background()); err == nil {
		t.Error("expected API error")
	}
	if err := (&ScribblesClient{}).get(context.Background(), "/x", nil); err == nil {
		t.Error("expected unconfigured error")
	}
}

func TestParseTimeMicroseconds(t *testing.T) {
	got := parseTime("2026-12-11T10:00:00.123456Z")
	if got.IsZero() || got.UTC().Format(time.RFC3339) != "2026-12-11T10:00:00Z" {
		t.Errorf("parseTime = %v", got)
	}
}
