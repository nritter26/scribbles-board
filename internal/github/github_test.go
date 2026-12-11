package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"scribbles/internal/db"
	"scribbles/internal/store"
)

func TestReposPaginateAndCache(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if got := r.URL.Path; got != "/user/repos" {
			t.Errorf("path = %q", got)
		}
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Errorf("per_page = %q", got)
		}
		if got := r.URL.Query().Get("sort"); got != "pushed" {
			t.Errorf("sort = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("authorization = %q", got)
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		n := 100
		if page == 2 {
			n = 1
		}
		repos := make([]Repo, 0, n)
		for i := 0; i < n; i++ {
			repos = append(repos, Repo{
				ID:       int64(page*1000 + i),
				FullName: "acme/repo-" + strconv.Itoa(page) + "-" + strconv.Itoa(i),
				HTMLURL:  "https://github.com/acme/repo",
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(repos)
	}))
	defer srv.Close()

	d, err := db.Open(filepath.Join(t.TempDir(), "gh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	st := store.New(d)
	ctx := context.Background()

	c := New("test-token", st)
	c.baseURL = srv.URL
	repos, err := c.Repos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(repos) != 101 {
		t.Fatalf("repos = %d, want 101", len(repos))
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}

	// Memory cache: no new calls.
	if _, err := c.Repos(ctx); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("memory cache made extra calls: %d", got)
	}

	// A fresh process reads the SQLite cache.
	c2 := New("test-token", st)
	c2.baseURL = srv.URL
	if _, err := c2.Repos(ctx); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("db cache made extra calls: %d", got)
	}

	// Manual refresh bypasses both caches.
	if _, err := c2.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("refresh calls = %d, want 4", got)
	}
}

func TestReposWithoutToken(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "gh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	c := New("", store.New(d))
	if _, err := c.Repos(context.Background()); err == nil {
		t.Fatal("expected an error without a token")
	}
	if c.Configured() {
		t.Fatal("Configured should be false")
	}
}
