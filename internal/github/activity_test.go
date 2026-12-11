package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"scribbles/internal/db"
	"scribbles/internal/store"
)

func activityServer(t *testing.T) (*httptest.Server, map[string]int) {
	t.Helper()
	var mu sync.Mutex
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls[r.URL.Path]++
		mu.Unlock()
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/rocket":
			_ = json.NewEncoder(w).Encode(Repo{
				ID: 7, FullName: "acme/rocket", HTMLURL: "https://github.com/acme/rocket",
				Description: "Launch things", DefaultBranch: "main", Language: "Go",
				Stars: 12, Forks: 3, OpenIssues: 4, PushedAt: "2026-12-10T10:00:00Z",
			})
		case "/repos/acme/rocket/commits":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"sha":      "abc123",
					"html_url": "https://github.com/acme/rocket/commit/abc123",
					"commit": map[string]any{
						"message": "Add telemetry\n\nLong body that is not shown.",
						"author":  map[string]any{"name": "Mallard", "date": "2026-12-10T09:00:00Z"},
					},
					"author": map[string]any{"login": "mallard"},
				},
			})
		case "/repos/acme/rocket/issues":
			if got := r.URL.Query().Get("state"); got != "open" {
				t.Errorf("state = %q", got)
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number": 4, "title": "Bug: hatch opens early",
					"html_url": "https://github.com/acme/rocket/issues/4",
					"comments": 2, "updated_at": "2026-12-10T08:00:00Z",
					"user": map[string]any{"login": "nina"},
				},
				{
					"number": 9, "title": "Add telemetry",
					"html_url": "https://github.com/acme/rocket/pull/9",
					"user":     map[string]any{"login": "mallard"},
					"pull_request": map[string]any{
						"html_url": "https://github.com/acme/rocket/pull/9",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, calls
}

func newTestClient(t *testing.T, srv *httptest.Server, token string) *Client {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "gh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	c := New(token, store.New(d))
	c.baseURL = srv.URL
	return c
}

func TestActivityFetchesAndCaches(t *testing.T) {
	srv, calls := activityServer(t)
	defer srv.Close()
	c := newTestClient(t, srv, "test-token")
	ctx := context.Background()

	act, err := c.Activity(ctx, "acme/rocket")
	if err != nil {
		t.Fatal(err)
	}
	if act.Repo.FullName != "acme/rocket" || act.Repo.Stars != 12 || act.Repo.DefaultBranch != "main" {
		t.Fatalf("unexpected repo: %+v", act.Repo)
	}
	if len(act.Commits) != 1 || act.Commits[0].Message != "Add telemetry" || act.Commits[0].Author != "mallard" {
		t.Fatalf("unexpected commits: %+v", act.Commits)
	}
	if len(act.Issues) != 1 || len(act.Pulls) != 1 {
		t.Fatalf("issues = %d, pulls = %d", len(act.Issues), len(act.Pulls))
	}
	if act.Issues[0].Author != "nina" || !act.Pulls[0].IsPull {
		t.Fatalf("unexpected work split: %+v / %+v", act.Issues, act.Pulls)
	}
	if _, ok := calls["/repos/acme/rocket"]; !ok {
		t.Fatal("repo details were not requested")
	}

	// Memory cache: no new calls.
	if _, err := c.Activity(ctx, "acme/rocket"); err != nil {
		t.Fatal(err)
	}
	if calls["/repos/acme/rocket"] != 1 {
		t.Fatalf("memory cache made extra calls: %d", calls["/repos/acme/rocket"])
	}

	// A fresh client reads the SQLite cache.
	c2 := New("test-token", c.store)
	c2.baseURL = srv.URL
	if _, err := c2.Activity(ctx, "ACME/ROCKET"); err != nil {
		t.Fatal(err)
	}
	if calls["/repos/acme/rocket"] != 1 {
		t.Fatalf("db cache made extra calls: %d", calls["/repos/acme/rocket"])
	}

	// Manual refresh bypasses both caches.
	if _, err := c2.RefreshActivity(ctx, "acme/rocket"); err != nil {
		t.Fatal(err)
	}
	if calls["/repos/acme/rocket"] != 2 {
		t.Fatalf("refresh calls = %d, want 2", calls["/repos/acme/rocket"])
	}
}

func TestActivityRejectsInvalidRepo(t *testing.T) {
	c := New("test-token", nil)
	if _, err := c.Activity(context.Background(), "acme/rocket/../../admin"); err == nil {
		t.Fatal("expected an invalid repository error")
	}
	if _, err := c.Activity(context.Background(), "no-slash"); err == nil {
		t.Fatal("expected an invalid repository error")
	}
	for _, bad := range []string{"acme/..", "../repo", "./repo"} {
		if _, err := c.Activity(context.Background(), bad); err == nil {
			t.Errorf("expected %q to be rejected", bad)
		}
	}
}

func TestActivityWithoutToken(t *testing.T) {
	srv, _ := activityServer(t)
	defer srv.Close()
	c := newTestClient(t, srv, "")
	if _, err := c.Activity(context.Background(), "acme/rocket"); err == nil {
		t.Fatal("expected an error without a token")
	}
}
