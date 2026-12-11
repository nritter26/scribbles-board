package scribbles

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRoutesCatalogCoversTheAPI(t *testing.T) {
	routes := Routes()
	if len(routes) < 18 {
		t.Fatalf("routes = %d, want the full documented API", len(routes))
	}
	seen := map[string]bool{}
	for _, r := range routes {
		if r.Method == "" || r.Path == "" || r.Summary == "" {
			t.Errorf("incomplete route: %+v", r)
		}
		if !strings.HasPrefix(r.Path, "/") {
			t.Errorf("route %s %s must be relative", r.Method, r.Path)
		}
		seen[r.Group] = true
	}
	for _, group := range []string{"Jobs", "Workers", "Kubernetes"} {
		if !seen[group] {
			t.Errorf("missing group %q", group)
		}
	}
	byGroup := RoutesByGroup(routes)
	if len(byGroup["Workers"]) < 10 {
		t.Errorf("worker protocol routes = %d, want at least 10", len(byGroup["Workers"]))
	}
}

func TestRouteParamNamesAndFill(t *testing.T) {
	names := RouteParamNames("/workers/{worker_id}/jobs/{job_id}/status")
	if len(names) != 2 || names[0] != "worker_id" || names[1] != "job_id" {
		t.Fatalf("names = %v", names)
	}
	path, missing := FillRoutePath("/workers/{worker_id}/jobs/{job_id}/status",
		map[string]string{"worker_id": "mallard-android-01", "job_id": "21"})
	if len(missing) != 0 {
		t.Fatalf("missing = %v", missing)
	}
	if path != "/workers/mallard-android-01/jobs/21/status" {
		t.Fatalf("path = %q", path)
	}
	path, missing = FillRoutePath("/workers/{worker_id}/capacity", nil)
	if len(missing) != 1 || missing[0] != "worker_id" || path != "/workers/{worker_id}/capacity" {
		t.Fatalf("missing path handling = %q %v", path, missing)
	}
	slashed, _ := FillRoutePath("/workers/{worker_id}", map[string]string{"worker_id": "a/b"})
	if slashed != "/workers/a%2Fb" {
		t.Fatalf("escaped = %q", slashed)
	}
}

func TestDoReturnsNon2xxAsData(t *testing.T) {
	var gotPath, gotAuth, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"detail":"job already finished"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL+"/", "token-123")
	resp, err := c.Do(t.Context(), http.MethodPost, "/jobs/21/cancel", []byte(`{}`))
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.Status != http.StatusConflict {
		t.Fatalf("status = %d", resp.Status)
	}
	if !strings.Contains(string(resp.Body), "already finished") {
		t.Fatalf("body = %s", resp.Body)
	}
	if gotPath != "/jobs/21/cancel" || gotAuth != "Bearer token-123" || gotBody != "{}" {
		t.Fatalf("request path=%q auth=%q body=%q", gotPath, gotAuth, gotBody)
	}
}

func TestPing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The API has no health route; a minimal job listing is the probe.
		if r.URL.Path != "/jobs" || r.URL.Query().Get("limit") != "1" {
			t.Errorf("path = %q limit = %q", r.URL.Path, r.URL.Query().Get("limit"))
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	status, err := NewClient(srv.URL, "").Ping(t.Context())
	if err != nil || status != http.StatusOK {
		t.Fatalf("Ping = %d, %v", status, err)
	}
}

func TestExpandLinksSupportsTemplatesAndBases(t *testing.T) {
	job := Job{ID: 21, MLFlowRunID: "run-abc", WorkerID: "gtx-1650", GroupID: "sweep-1"}

	got := ExpandLinks(Links{
		MLflow:  "http://mlflow:5000/#/runs/{run_id}",
		Grafana: "http://grafana:3000/d/jobs?var-job={job_id}",
		Loki:    "http://grafana:3000/explore?query={job_id}",
		Workers: "http://api:8181/workers/{worker_id}",
	}, job)
	if got.MLflow != "http://mlflow:5000/#/runs/run-abc" {
		t.Errorf("MLflow = %q", got.MLflow)
	}
	if got.Grafana != "http://grafana:3000/d/jobs?var-job=21" {
		t.Errorf("Grafana = %q", got.Grafana)
	}
	if got.Loki != "http://grafana:3000/explore?query=21" {
		t.Errorf("Loki = %q", got.Loki)
	}
	if got.Workers != "http://api:8181/workers/gtx-1650" {
		t.Errorf("Workers = %q", got.Workers)
	}

	base := ExpandLinks(Links{
		MLflow: "http://mlflow:5000/",
		Loki:   "http://loki:3100/",
	}, job)
	if base.MLflow != "http://mlflow:5000/#/runs/run-abc" {
		t.Errorf("base MLflow = %q", base.MLflow)
	}
	if base.Loki != "/logs?job=21" {
		t.Errorf("base Loki = %q", base.Loki)
	}
	if base.Grafana != "" || base.Workers != "" {
		t.Errorf("empty templates must stay empty: %+v", base)
	}

	noRun := ExpandLinks(Links{MLflow: "http://mlflow:5000"}, Job{ID: 7})
	if noRun.MLflow != "/mlflow?job=7" {
		t.Errorf("MLflow without a run id = %q", noRun.MLflow)
	}
}

func TestDecodeHookBody(t *testing.T) {
	// Keeps the event payload used by the webhook documented in one place; a
	// single event and a batch must both decode into the same type.
	one := []byte(`{"id":"evt_1","seq":1,"type":"job.running","job":{"id":3,"status":"RUNNING"}}`)
	var ev Event
	if err := json.Unmarshal(one, &ev); err != nil || ev.Job == nil || ev.Job.ID != 3 {
		t.Fatalf("single event = %+v, %v", ev, err)
	}
	batch := []byte(`{"events":[` + string(one) + `]}`)
	var wrapped struct {
		Events []Event `json:"events"`
	}
	if err := json.Unmarshal(batch, &wrapped); err != nil || len(wrapped.Events) != 1 {
		t.Fatalf("batch = %+v, %v", wrapped, err)
	}
}
