package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPrometheusScalar(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Query().Get("query"), "host_cpu") {
			t.Errorf("query = %q", r.URL.Query().Get("query"))
		}
		w.Write([]byte(`{"status":"success","data":{"result":[{"value":[1765450000,"42.5"]}]}}`))
	}))
	defer srv.Close()
	c := &PrometheusClient{BaseURL: srv.URL, HTTP: srv.Client()}
	v, ok, err := c.Scalar(context.Background(), "host_cpu")
	if err != nil || !ok || v != 42.5 {
		t.Fatalf("Scalar = %v %v %v", v, ok, err)
	}
}

func TestPrometheusQueryReturnsLabels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"success","data":{"result":[
			{"metric":{"worker":"mallard","type":"k3s node"},"value":[1765450000,"47.5"]},
			{"metric":{"worker":"mpc-i7-g10","type":"docker"},"value":[1765450000,"12"]},
			{"metric":{"worker":"broken"},"value":[1765450000,"NaN"]}
		]}}`))
	}))
	defer srv.Close()
	c := &PrometheusClient{BaseURL: srv.URL, HTTP: srv.Client()}
	samples, err := c.Query(context.Background(), "sum by (worker) (up)")
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 {
		t.Fatalf("samples = %#v, want the two finite series", samples)
	}
	if samples[0].Labels["worker"] != "mallard" || samples[0].Value != 47.5 {
		t.Errorf("first sample = %#v", samples[0])
	}
	if samples[1].Labels["type"] != "docker" {
		t.Errorf("labels lost: %#v", samples[1])
	}
}

func TestPrometheusEmptyAndDisabled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	defer srv.Close()
	c := &PrometheusClient{BaseURL: srv.URL, HTTP: srv.Client()}
	if _, ok, err := c.Scalar(context.Background(), "absent"); err != nil || ok {
		t.Errorf("Scalar empty = %v %v", ok, err)
	}
	if _, _, err := (&PrometheusClient{}).Scalar(context.Background(), "x"); err == nil {
		t.Error("expected disabled error")
	}
}

func TestLokiQueryOrderAndSanitize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/loki/api/v1/query_range" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if !strings.Contains(r.URL.Query().Get("query"), "42") {
			t.Errorf("query = %q", r.URL.Query().Get("query"))
		}
		w.Write([]byte(`{"status":"success","data":{"result":[{"values":[
			["100","\u001b[31mold\u001b[0m line"],
			["200","new\tline"]
		]}]}}`))
	}))
	defer srv.Close()
	c := &LokiClient{BaseURL: srv.URL, HTTP: srv.Client()}
	lines, err := c.QueryRange(context.Background(), QueryForJob("42"), 10, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || lines[0] != "new line" || lines[1] != "old line" {
		t.Fatalf("lines = %#v", lines)
	}
	if got := SanitizeLogLine("a\x00b\nc"); got != "ab c" {
		t.Errorf("SanitizeLogLine = %q", got)
	}
	long := SanitizeLogLine(strings.Repeat("x", 600))
	if len(long) > 503 || !strings.HasSuffix(long, "…") {
		t.Errorf("long line not capped: %d", len(long))
	}
}
