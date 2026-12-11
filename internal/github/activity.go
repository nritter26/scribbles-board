package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// repoNameRE guards the owner/repo path segment before it is interpolated into
// a GitHub API URL. Repository names on GitHub are limited to these characters.
var repoNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

const activityKeyPrefix = "github_activity:"

// validRepoName checks an owner/repo pair before it is used in a URL. It
// additionally rejects . and .. segments, which the character regex allows but
// which could escape the intended API path.
func validRepoName(fullName string) bool {
	if !repoNameRE.MatchString(fullName) {
		return false
	}
	parts := strings.SplitN(fullName, "/", 2)
	for _, p := range parts {
		if p == "." || p == ".." {
			return false
		}
	}
	return true
}

type activityCacheEntry struct {
	activity *Activity
	at       time.Time
}

// Commit is a recent commit shown in the project GitHub panel.
type Commit struct {
	SHA     string `json:"sha"`
	Message string `json:"message"`
	Author  string `json:"author"`
	Date    string `json:"date"`
	HTMLURL string `json:"html_url"`
}

// Issue is an open issue or pull request. IsPull distinguishes the two so the
// panel can show them separately.
type Issue struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	HTMLURL   string `json:"html_url"`
	Author    string `json:"author"`
	Comments  int    `json:"comments"`
	UpdatedAt string `json:"updated_at"`
	IsPull    bool   `json:"is_pull"`
}

// Activity is the read-only snapshot shown on the board and project settings.
type Activity struct {
	Repo      Repo     `json:"repo"`
	Commits   []Commit `json:"commits"`
	Issues    []Issue  `json:"issues"`
	Pulls     []Issue  `json:"pulls"`
	FetchedAt string   `json:"fetched_at"`
	// Error carries a non-fatal message when only part of the snapshot could be
	// loaded (for example commits failed while repository details succeeded).
	Error string `json:"error,omitempty"`
}

// getJSON performs an authenticated GitHub GET and decodes the JSON response.
func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	u := c.baseURL + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "moscovy-board")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("github request: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(body)
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return fmt.Errorf("github API returned %d: %s", resp.StatusCode, msg)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode github response: %w", err)
	}
	return nil
}

// repoDetails fetches the repository summary (stars, open issues, default
// branch, language and so on) used by the integration panel.
func (c *Client) repoDetails(ctx context.Context, fullName string) (Repo, error) {
	if !validRepoName(fullName) {
		return Repo{}, fmt.Errorf("invalid repository %q", fullName)
	}
	var repo Repo
	if err := c.getJSON(ctx, "/repos/"+fullName, &repo); err != nil {
		return Repo{}, err
	}
	return repo, nil
}

type commitPayload struct {
	SHA     string `json:"sha"`
	HTMLURL string `json:"html_url"`
	Commit  struct {
		Message string `json:"message"`
		Author  struct {
			Name string `json:"name"`
			Date string `json:"date"`
		} `json:"author"`
	} `json:"commit"`
	Author *struct {
		Login string `json:"login"`
	} `json:"author"`
}

// recentCommits returns the newest commits on the repository default branch.
func (c *Client) recentCommits(ctx context.Context, fullName string) ([]Commit, error) {
	if !validRepoName(fullName) {
		return nil, fmt.Errorf("invalid repository %q", fullName)
	}
	var payload []commitPayload
	if err := c.getJSON(ctx, "/repos/"+fullName+"/commits?per_page=10", &payload); err != nil {
		return nil, err
	}
	out := make([]Commit, 0, len(payload))
	for _, p := range payload {
		message := strings.TrimSpace(p.Commit.Message)
		if i := strings.IndexByte(message, '\n'); i >= 0 {
			message = strings.TrimSpace(message[:i])
		}
		author := p.Commit.Author.Name
		if p.Author != nil && p.Author.Login != "" {
			author = p.Author.Login
		}
		out = append(out, Commit{
			SHA: p.SHA, Message: message, Author: author,
			Date: p.Commit.Author.Date, HTMLURL: p.HTMLURL,
		})
	}
	return out, nil
}

type issuePayload struct {
	Number    int    `json:"number"`
	Title     string `json:"title"`
	HTMLURL   string `json:"html_url"`
	Comments  int    `json:"comments"`
	UpdatedAt string `json:"updated_at"`
	User      *struct {
		Login string `json:"login"`
	} `json:"user"`
	PullRequest *struct {
		HTMLURL string `json:"html_url"`
	} `json:"pull_request"`
}

// openWork returns open issues and pull requests separately. GitHub's issue
// list includes pull requests, so they are split by the pull_request marker.
func (c *Client) openWork(ctx context.Context, fullName string) ([]Issue, []Issue, error) {
	if !validRepoName(fullName) {
		return nil, nil, fmt.Errorf("invalid repository %q", fullName)
	}
	var payload []issuePayload
	u := "/repos/" + fullName + "/issues?state=open&per_page=20&sort=updated&direction=desc"
	if err := c.getJSON(ctx, u, &payload); err != nil {
		return nil, nil, err
	}
	var issues, pulls []Issue
	for _, p := range payload {
		it := Issue{
			Number: p.Number, Title: p.Title, HTMLURL: p.HTMLURL,
			Comments: p.Comments, UpdatedAt: p.UpdatedAt,
			IsPull: p.PullRequest != nil,
		}
		if p.User != nil {
			it.Author = p.User.Login
		}
		if it.IsPull {
			pulls = append(pulls, it)
		} else {
			issues = append(issues, it)
		}
	}
	return issues, pulls, nil
}

// Activity returns a cached or freshly fetched GitHub snapshot for a
// repository. A stale cache is still returned when GitHub is unreachable, with
// the failure recorded on Activity.Error.
func (c *Client) Activity(ctx context.Context, fullName string) (*Activity, error) {
	fullName = strings.TrimSpace(fullName)
	key := strings.ToLower(fullName)
	if !validRepoName(key) {
		return nil, fmt.Errorf("invalid repository %q", fullName)
	}

	c.actMu.Lock()
	if entry, ok := c.act[key]; ok && time.Since(entry.at) < cacheTTL {
		c.actMu.Unlock()
		return entry.activity, nil
	}
	c.actMu.Unlock()

	if cached, fetched, err := c.activityFromDB(ctx, key); err == nil && time.Since(fetched) < cacheTTL {
		c.rememberActivity(key, cached, fetched)
		return cached, nil
	}
	if !c.Configured() {
		if cached, _, err := c.activityFromDB(ctx, key); err == nil && cached != nil {
			return cached, nil
		}
		return nil, fmt.Errorf("GITHUB_TOKEN is not configured")
	}

	activity, err := c.fetchActivity(ctx, fullName)
	if err != nil {
		if cached, _, cerr := c.activityFromDB(ctx, key); cerr == nil && cached != nil {
			cached.Error = err.Error()
			return cached, nil
		}
		return nil, err
	}
	c.saveActivity(ctx, key, activity)
	c.rememberActivity(key, activity, time.Now())
	return activity, nil
}

// RefreshActivity bypasses both caches.
func (c *Client) RefreshActivity(ctx context.Context, fullName string) (*Activity, error) {
	fullName = strings.TrimSpace(fullName)
	key := strings.ToLower(fullName)
	if !validRepoName(key) {
		return nil, fmt.Errorf("invalid repository %q", fullName)
	}
	if !c.Configured() {
		return nil, fmt.Errorf("GITHUB_TOKEN is not configured")
	}
	activity, err := c.fetchActivity(ctx, fullName)
	if err != nil {
		return nil, err
	}
	c.saveActivity(ctx, key, activity)
	c.rememberActivity(key, activity, time.Now())
	return activity, nil
}

func (c *Client) fetchActivity(ctx context.Context, fullName string) (*Activity, error) {
	repo, err := c.repoDetails(ctx, fullName)
	if err != nil {
		return nil, err
	}
	act := &Activity{Repo: repo}
	var problems []string
	if commits, err := c.recentCommits(ctx, fullName); err != nil {
		problems = append(problems, "commits: "+err.Error())
	} else {
		act.Commits = commits
	}
	if issues, pulls, err := c.openWork(ctx, fullName); err != nil {
		problems = append(problems, "issues: "+err.Error())
	} else {
		act.Issues, act.Pulls = issues, pulls
	}
	if len(problems) > 0 {
		act.Error = strings.Join(problems, "; ")
	}
	act.FetchedAt = time.Now().UTC().Format(time.RFC3339)
	return act, nil
}

func (c *Client) activityKey(key string) string { return activityKeyPrefix + key }

func (c *Client) activityFromDB(ctx context.Context, key string) (*Activity, time.Time, error) {
	raw, err := c.store.GetSetting(ctx, c.activityKey(key), "")
	if err != nil || raw == "" {
		return nil, time.Time{}, err
	}
	var act Activity
	if err := json.Unmarshal([]byte(raw), &act); err != nil {
		return nil, time.Time{}, err
	}
	return &act, parseFetchedAt(act.FetchedAt), nil
}

func (c *Client) saveActivity(ctx context.Context, key string, act *Activity) {
	b, err := json.Marshal(act)
	if err != nil {
		return
	}
	_ = c.store.SetSetting(ctx, c.activityKey(key), string(b))
}

func (c *Client) rememberActivity(key string, act *Activity, at time.Time) {
	if at.IsZero() {
		at = time.Now()
	}
	c.actMu.Lock()
	if c.act == nil {
		c.act = map[string]activityCacheEntry{}
	}
	c.act[key] = activityCacheEntry{activity: act, at: at}
	c.actMu.Unlock()
}

// activityFetchedAt parses the stored timestamp for cache checks.
func parseFetchedAt(v string) time.Time {
	t, _ := time.Parse(time.RFC3339, v)
	return t
}
