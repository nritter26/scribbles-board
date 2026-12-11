// Package github implements the read-only GitHub repository list used to link
// a project to a repo. Results are cached in memory and in SQLite for about
// ten minutes.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"scribbles/internal/store"
)

const (
	cacheKey = "github_repos_cache"
	cacheTTL = 10 * time.Minute
	perPage  = 100
	maxPages = 10
)

// Repo is the subset of the GitHub repository payload Moscovy uses.
type Repo struct {
	ID            int64  `json:"id"`
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	Description   string `json:"description"`
	Private       bool   `json:"private"`
	Language      string `json:"language"`
	PushedAt      string `json:"pushed_at"`
	UpdatedAt     string `json:"updated_at"`
	DefaultBranch string `json:"default_branch"`
	Stars         int    `json:"stargazers_count"`
	Forks         int    `json:"forks_count"`
	OpenIssues    int    `json:"open_issues_count"`
	Watchers      int    `json:"watchers_count"`
	Archived      bool   `json:"archived"`
}

type cachePayload struct {
	FetchedAt string `json:"fetched_at"`
	Repos     []Repo `json:"repos"`
}

// Client fetches and caches repositories for the configured token.
type Client struct {
	token   string
	http    *http.Client
	store   *store.Store
	baseURL string

	mu      sync.Mutex
	mem     []Repo
	memAt   time.Time
	lastErr error

	// Activity snapshots are cached per repository in memory and SQLite.
	actMu sync.Mutex
	act   map[string]activityCacheEntry
}

// New creates a GitHub client. An empty token disables live fetching but
// cached results remain readable.
func New(token string, st *store.Store) *Client {
	return &Client{
		token:   token,
		http:    &http.Client{Timeout: 20 * time.Second},
		store:   st,
		baseURL: "https://api.github.com",
	}
}

// Configured reports whether a token is present.
func (c *Client) Configured() bool { return c.token != "" }

// Repos returns the repository list, using fresh caches when possible.
func (c *Client) Repos(ctx context.Context) ([]Repo, error) {
	c.mu.Lock()
	if len(c.mem) > 0 && time.Since(c.memAt) < cacheTTL {
		out, err := c.mem, c.lastErr
		c.mu.Unlock()
		return out, err
	}
	c.mu.Unlock()

	if repos, fetched, err := c.fromDB(ctx); err == nil && len(repos) > 0 && time.Since(fetched) < cacheTTL {
		c.mu.Lock()
		c.mem, c.memAt = repos, fetched
		c.mu.Unlock()
		return repos, nil
	}
	if !c.Configured() {
		if repos, _, err := c.fromDB(ctx); err == nil && len(repos) > 0 {
			return repos, nil
		}
		return nil, errors.New("GITHUB_TOKEN is not configured")
	}
	repos, err := c.fetch(ctx)
	if err != nil {
		// Fall back to a stale cache rather than an empty picker.
		if cached, _, cerr := c.fromDB(ctx); cerr == nil && len(cached) > 0 {
			c.mu.Lock()
			c.lastErr = err
			c.mu.Unlock()
			return cached, err
		}
		return nil, err
	}
	c.save(ctx, repos)
	c.mu.Lock()
	c.mem, c.memAt, c.lastErr = repos, time.Now(), nil
	c.mu.Unlock()
	return repos, nil
}

// Refresh bypasses caches and fetches from GitHub.
func (c *Client) Refresh(ctx context.Context) ([]Repo, error) {
	if !c.Configured() {
		return nil, errors.New("GITHUB_TOKEN is not configured")
	}
	repos, err := c.fetch(ctx)
	if err != nil {
		return nil, err
	}
	c.save(ctx, repos)
	c.mu.Lock()
	c.mem, c.memAt, c.lastErr = repos, time.Now(), nil
	c.mu.Unlock()
	return repos, nil
}

func (c *Client) fetch(ctx context.Context) ([]Repo, error) {
	var all []Repo
	for page := 1; page <= maxPages; page++ {
		u := strings.TrimRight(c.baseURL, "/") + "/user/repos?per_page=" + strconv.Itoa(perPage) +
			"&sort=pushed&affiliation=owner,collaborator,organization_member&page=" + strconv.Itoa(page)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("User-Agent", "moscovy-board")
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("github request: %w", err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode != http.StatusOK {
			msg := string(body)
			if len(msg) > 300 {
				msg = msg[:300]
			}
			return nil, fmt.Errorf("github API returned %d: %s", resp.StatusCode, msg)
		}
		var repos []Repo
		if err := json.Unmarshal(body, &repos); err != nil {
			return nil, err
		}
		all = append(all, repos...)
		if len(repos) < perPage {
			break
		}
	}
	return all, nil
}

func (c *Client) fromDB(ctx context.Context) ([]Repo, time.Time, error) {
	raw, err := c.store.GetSetting(ctx, cacheKey, "")
	if err != nil || raw == "" {
		return nil, time.Time{}, err
	}
	var p cachePayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, time.Time{}, err
	}
	fetched, _ := time.Parse(time.RFC3339, p.FetchedAt)
	return p.Repos, fetched, nil
}

func (c *Client) save(ctx context.Context, repos []Repo) {
	payload := cachePayload{FetchedAt: time.Now().UTC().Format(time.RFC3339), Repos: repos}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_ = c.store.SetSetting(ctx, cacheKey, string(b))
}
