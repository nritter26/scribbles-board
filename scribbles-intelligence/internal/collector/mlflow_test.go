package collector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMLflowSearchAndArtifacts(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/2.0/mlflow/runs/search", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["max_results"].(float64) != 10 {
			t.Errorf("max_results = %v", body["max_results"])
		}
		w.Write([]byte(`{"runs":[
			{"info":{"run_id":"r1","run_name":"mnist-sweep","status":"FINISHED","experiment_id":"0","start_time":1765450000000,"end_time":1765450600000},
			 "data":{"metrics":[{"key":"val_acc","value":0.94,"step":4,"timestamp":1765450500000}],"params":[{"key":"learning_rate","value":"0.001"}],"tags":[{"key":"worker","value":"mallard"}]}},
			{"info":{"run_id":"r2","run_name":"later","status":"FAILED","start_time":1765460000000},"data":{}}
		]}`))
	})
	mux.HandleFunc("/api/2.0/mlflow/runs/get", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("run_id") != "r1" {
			t.Errorf("run_id = %q", r.URL.Query().Get("run_id"))
		}
		w.Write([]byte(`{"run":{"info":{"run_id":"r1","run_name":"one"},"data":{"params":[{"key":"epochs","value":"5"}]}}}`))
	})
	mux.HandleFunc("/api/2.0/mlflow/artifacts/list", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"files":[{"path":"model","is_dir":true},{"path":"model.pkl","file_size":123}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := &MLflowClient{BaseURL: srv.URL, HTTP: srv.Client()}

	runs, err := c.SearchRuns(context.Background(), "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || runs[0].ID != "r2" || runs[1].ID != "r1" {
		t.Fatalf("order = %+v", runs)
	}
	run := runs[1]
	if run.Name != "mnist-sweep" || run.Params["learning_rate"] != "0.001" || run.Tags["worker"] != "mallard" {
		t.Errorf("run = %+v", run)
	}
	if v, ok := run.Metrics[0].Value, true; !ok || v != 0.94 {
		t.Errorf("metric = %+v", run.Metrics)
	}
	one, err := c.GetRun(context.Background(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if one.Params["epochs"] != "5" {
		t.Errorf("params = %v", one.Params)
	}
	artifacts, err := c.Artifacts(context.Background(), "r1")
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 2 || artifacts[0].Path != "model" || artifacts[1].FileSize != 123 {
		t.Errorf("artifacts = %+v", artifacts)
	}
}

func TestMLflowErrorAndUnconfigured(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad gateway", http.StatusBadGateway)
	}))
	defer srv.Close()
	c := &MLflowClient{BaseURL: srv.URL, HTTP: srv.Client()}
	if _, err := c.SearchRuns(context.Background(), "", 5); err == nil || !strings.Contains(err.Error(), "502") {
		t.Errorf("err = %v", err)
	}
	if _, err := (&MLflowClient{}).SearchRuns(context.Background(), "", 5); err == nil {
		t.Error("expected unconfigured error")
	}
}
