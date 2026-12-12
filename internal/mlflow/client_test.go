package mlflow

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchRunsAndHelpers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/2.0/mlflow/runs/search":
			if r.Method != http.MethodPost {
				t.Errorf("method = %s", r.Method)
			}
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["max_results"] != float64(10) {
				t.Errorf("max_results = %v", req["max_results"])
			}
			_, _ = w.Write([]byte(`{"runs":[
				{"info":{"run_id":"r1","run_name":"mnist","status":"FINISHED","experiment_id":"0",
				  "artifact_uri":"s3://mlflow/1","start_time":1700000000000,"end_time":1700000060000},
				 "data":{"metrics":[{"key":"train_loss","value":1.1,"step":1},{"key":"train_loss","value":0.5,"step":2},
				        {"key":"val_acc","value":0.91,"step":2}],
				 "params":[{"key":"epochs","value":"2"}],"tags":[]}},
				{"info":{"run_id":"r2","run_name":"older","status":"FAILED","start_time":1600000000000},
				 "data":{"metrics":[{"key":"loss","value":2.0,"step":1}],"params":[]}}
			]}`))
		case "/api/2.0/mlflow/runs/get":
			if r.URL.Query().Get("run_id") != "r1" {
				t.Errorf("run_id = %q", r.URL.Query().Get("run_id"))
			}
			_, _ = w.Write([]byte(`{"run":{"info":{"run_id":"r1","status":"FINISHED"},"data":{"metrics":[],"params":[]}}}`))
		case "/api/2.0/mlflow/artifacts/list":
			_, _ = w.Write([]byte(`{"files":[{"path":"model","is_dir":true},{"path":"model.txt","file_size":12}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL + "/")
	runs, err := c.SearchRuns(t.Context(), "", 10)
	if err != nil {
		t.Fatalf("SearchRuns: %v", err)
	}
	if len(runs) != 2 || runs[0].ID != "r1" {
		t.Fatalf("runs = %+v", runs)
	}
	if runs[0].StartTime != "2023-11-14T22:13:20Z" {
		t.Errorf("start time = %q", runs[0].StartTime)
	}
	if v, ok := runs[0].MetricValue("train_loss"); !ok || v != 0.5 {
		t.Errorf("latest train_loss = %v %v", v, ok)
	}
	if v, ok := runs[0].ParamValue("epochs"); !ok || v != "2" {
		t.Errorf("param = %v %v", v, ok)
	}
	if key, v, ok := runs[0].PrimaryMetric(); !ok || key != "val_acc" || v != 0.91 {
		t.Errorf("primary = %s %v %v", key, v, ok)
	}
	if key, _, ok := runs[1].PrimaryMetric(); !ok || key != "loss" {
		t.Errorf("fallback primary = %q %v", key, ok)
	}

	run, err := c.GetRun(t.Context(), "r1")
	if err != nil || run.ID != "r1" {
		t.Fatalf("GetRun = %+v, %v", run, err)
	}
	files, err := c.ListArtifacts(t.Context(), "r1", "")
	if err != nil || len(files) != 2 || !files[0].IsDir {
		t.Fatalf("artifacts = %+v, %v", files, err)
	}
	link := c.ArtifactURL("r1", "model/model.pkl")
	if !strings.Contains(link, "run_uuid=r1") || !strings.Contains(link, "path=model%2Fmodel.pkl") {
		t.Errorf("artifact url = %q", link)
	}
}

func TestUnconfiguredAndError(t *testing.T) {
	if _, err := New("").SearchRuns(t.Context(), "", 5); err == nil {
		t.Fatal("expected an error for an empty base URL")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error_code":"PERMISSION_DENIED"}`))
	}))
	defer srv.Close()
	if _, err := New(srv.URL).GetRun(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

//
func TestSearchExperiments(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		if r.URL.Path != "/api/2.0/mlflow/experiments/search" {
			t.Fatalf("path = %s", r.URL.Path)
		}

		if r.Method != http.MethodPost {
			t.Fatalf("method = %s", r.Method)
		}

		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}

		if req["max_results"] != float64(100) {
			t.Fatalf("max_results = %v", req["max_results"])
		}

		_, _ = w.Write([]byte(`{
		"experiments": [
		{
		"experiment_id": "1",
		"name": "Scribbles",
		"artifact_location": "mlflow-artifacts:/1",
		"lifecycle_stage": "active"
	},
	{
	"experiment_id": "0",
	"name": "Default",
	"artifact_location": "mlflow-artifacts:/0",
	"lifecycle_stage": "active"
	}
	]
	}`))
	}))
	defer srv.Close()

	experiments, err := New(srv.URL).SearchExperiments(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}

	if len(experiments) != 2 {
		t.Fatalf("experiments = %+v", experiments)
	}

	if experiments[0].ID != "1" || experiments[0].Name != "Scribbles" {
		t.Fatalf("first experiment = %+v", experiments[0])
	}

	if experiments[1].ID != "0" || experiments[1].Name != "Default" {
		t.Fatalf("second experiment = %+v", experiments[1])
	}
}

func TestGetMetricHistory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		if r.URL.Path != "/api/2.0/mlflow/metrics/get-history" {
			t.Fatalf("path = %s", r.URL.Path)
		}

		if r.URL.Query().Get("run_id") != "run-1" {
			t.Fatalf("run_id = %s", r.URL.Query().Get("run_id"))
		}

		if r.URL.Query().Get("metric_key") != "loss" {
			t.Fatalf("metric_key = %s", r.URL.Query().Get("metric_key"))
		}

		_, _ = w.Write([]byte(`{
		"metrics": [
		{"key":"loss","value":0.5,"step":2,"timestamp":2000},
		{"key":"loss","value":1.1,"step":1,"timestamp":1000}
		]
	}`))
	}))
	defer srv.Close()

	metrics, err := New(srv.URL).GetMetricHistory(
		t.Context(),
						      "run-1",
					       "loss",
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(metrics) != 2 {
		t.Fatalf("metrics = %+v", metrics)
	}

	if metrics[0].Step != 1 || metrics[1].Step != 2 {
		t.Fatalf("metrics not sorted: %+v", metrics)
	}
}
