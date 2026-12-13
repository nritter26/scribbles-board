package power

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStatusAndCommand(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/status":
			w.Write([]byte(`{"nodes":[{"name":"mallardhub","power":"on","reachable":true}]}`))
		case "/nodes/mallard-server2/restart":
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, "secret")
	nodes, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodGet || gotPath != "/status" || gotAuth != "Bearer secret" {
		t.Fatalf("status request = %s %s auth=%q", gotMethod, gotPath, gotAuth)
	}
	if len(nodes) != 1 || nodes[0].Power != "on" {
		t.Fatalf("nodes = %+v", nodes)
	}
	if err := c.Command(context.Background(), "mallard-server2", "restart"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/nodes/mallard-server2/restart" || gotMethod != http.MethodPost {
		t.Fatalf("command request = %s %s", gotMethod, gotPath)
	}
	if err := c.Command(context.Background(), "node", "explode"); err == nil {
		t.Fatal("expected an invalid action to fail")
	}
	if err := New("", "").Command(context.Background(), "node", "on"); err == nil {
		t.Fatal("expected an unconfigured bridge to fail")
	}
}
