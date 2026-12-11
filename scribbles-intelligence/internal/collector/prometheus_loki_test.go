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
