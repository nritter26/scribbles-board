package prometheus

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQueryParsesVector(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotQuery = r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[
			{"metric":{"node":"mallardhub"},"value":[1700000000,"12.5"]},
			{"metric":{"node":"mallard-server2"},"value":[1700000000,"NaN"]}
		]}}`))
	}))
	defer srv.Close()

	c := New(srv.URL + "/")
	samples, err := c.Query(t.Context(), `sum(up{job="node"})`)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if gotQuery != `sum(up{job="node"})` {
		t.Fatalf("query = %q", gotQuery)
	}
	if len(samples) != 1 || samples[0].Value != 12.5 || samples[0].Labels["node"] != "mallardhub" {
		t.Fatalf("samples = %+v", samples)
	}
}

func TestScalarHandlesEmptyAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("query") {
		case "empty":
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		case "bad":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":"error","error":"parse error"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1,"42"]}]}}`))
		}
	}))
	defer srv.Close()

	c := New(srv.URL)
	if v, ok, err := c.Scalar(t.Context(), "empty"); err != nil || ok || v != 0 {
		t.Fatalf("empty = %v %v %v", v, ok, err)
	}
	if _, _, err := c.Scalar(t.Context(), "bad"); err == nil || !strings.Contains(err.Error(), "parse error") {
		t.Fatalf("err = %v", err)
	}
	if v, ok, err := c.Scalar(t.Context(), "one"); err != nil || !ok || v != 42 {
		t.Fatalf("one = %v %v %v", v, ok, err)
	}
}

func TestUnconfiguredClient(t *testing.T) {
	c := New("")
	if _, err := c.Query(t.Context(), "up"); err == nil {
		t.Fatal("expected an error for an empty base URL")
	}
}
