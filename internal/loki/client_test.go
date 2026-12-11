package loki

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestQueryParsesAndSortsEntries(t *testing.T) {
	var gotQuery, gotLimit string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/loki/api/v1/query_range" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotQuery = r.URL.Query().Get("query")
		gotLimit = r.URL.Query().Get("limit")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"streams","result":[
			{"stream":{"job":"scribbles-worker","worker":"gtx-1650"},"values":[
				["1700000000000000000","epoch 1 loss=1.09"],
				["1700000002000000000","epoch 2 loss=0.88"]]},
			{"stream":{"job":"k8s"},"values":[["1700000001000000000","pod started"]]}
		]}}`))
	}))
	defer srv.Close()

	c := New(srv.URL + "/")
	entries, err := c.Query(t.Context(), `{job=~".+"} |= "21"`, 50, time.Hour)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if gotQuery != `{job=~".+"} |= "21"` || gotLimit != "50" {
		t.Fatalf("query=%q limit=%q", gotQuery, gotLimit)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d", len(entries))
	}
	if !strings.Contains(entries[0].Line, "epoch 2") {
		t.Fatalf("newest first, got %q", entries[0].Line)
	}
	if !strings.Contains(entries[0].LabelsText(), "job=scribbles-worker") {
		t.Fatalf("labels = %q", entries[0].LabelsText())
	}
}

func TestQueryErrors(t *testing.T) {
	if _, err := New("").Query(t.Context(), `{job="x"}`, 10, time.Hour); err == nil {
		t.Fatal("expected an error for an empty base URL")
	}
	c := New("http://loki.test")
	if _, err := c.Query(t.Context(), " ", 10, time.Hour); err == nil {
		t.Fatal("expected an error for an empty query")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":"error","error":"parse error at line 1"}`))
	}))
	defer srv.Close()
	if _, err := New(srv.URL).Query(t.Context(), "{", 10, time.Hour); err == nil || !strings.Contains(err.Error(), "parse error") {
		t.Fatalf("err = %v", err)
	}
}

func TestQueryForJob(t *testing.T) {
	if got := QueryForJob(""); got != `{job=~".+"}` {
		t.Errorf("empty = %q", got)
	}
	if got := QueryForJob(`21"`); !strings.Contains(got, `\"`) {
		t.Errorf("quote escaping = %q", got)
	}
}
