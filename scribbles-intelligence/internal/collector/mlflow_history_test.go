package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMetricHistoryAndKeySelection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/2.0/mlflow/metrics/get-history" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("run_id") != "r1" || r.URL.Query().Get("metric_key") != "val_loss" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		w.Write([]byte(`{"metrics":[
			{"key":"val_loss","step":2,"value":0.2,"timestamp":1765450000000},
			{"key":"val_loss","step":1,"value":0.5,"timestamp":1765449000000}
		]}`))
	}))
	defer srv.Close()
	c := &MLflowClient{BaseURL: srv.URL, HTTP: srv.Client()}
	points, err := c.MetricHistory(context.Background(), "r1", "val_loss")
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 || points[0].Step != 1 || points[1].Value != 0.2 {
		t.Fatalf("points = %+v", points)
	}

	run := MLflowRun{Metrics: []MetricPoint{{Key: "train_loss"}, {Key: "val_accuracy"}}}
	loss, acc := PickMetricKeys(run)
	if loss != "train_loss" || acc != "val_accuracy" {
		t.Errorf("keys = %q %q", loss, acc)
	}
}
