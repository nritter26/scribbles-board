package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ProjectLink is an external shortcut shown with a project.
type ProjectLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// Project is a board with a short key used for item numbers.
type Project struct {
	ID             int64         `json:"id"`
	Key            string        `json:"key"`
	Name           string        `json:"name"`
	Description    string        `json:"description"`
	Icon           string        `json:"icon"`
	Color          string        `json:"color"`
	BannerURL      string        `json:"banner_url"`
	Links          []ProjectLink `json:"links"`
	Position       float64       `json:"position"`
	GitHubRepoID   *int64        `json:"github_repo_id"`
	GitHubFullName string        `json:"github_full_name"`
	GitHubHTMLURL  string        `json:"github_html_url"`
	NextItemNumber int64         `json:"next_item_number"`
	Archived       bool          `json:"archived"`
	CreatedAt      string        `json:"created_at"`
	UpdatedAt      string        `json:"updated_at"`
}

// State is a kanban column.
type State struct {
	ID        int64   `json:"id"`
	ProjectID int64   `json:"project_id"`
	Name      string  `json:"name"`
	Group     string  `json:"grp"`
	Position  float64 `json:"position"`
}

var keyRE = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

func normalizeKey(key string) (string, error) {
	k := strings.ToUpper(strings.TrimSpace(key))
	if !keyRE.MatchString(k) {
		return "", errors.New("key must be 2-10 chars, start with a letter, A-Z and 0-9 only")
	}
	return k, nil
}

const projectCols = `id,key,name,description,icon,color,banner_url,links,position,github_repo_id,github_full_name,github_html_url,next_item_number,archived,created_at,updated_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanProject(sc rowScanner) (Project, error) {
	var p Project
	var repoID sql.NullInt64
	var fullName, htmlURL sql.NullString
	var links string
	err := sc.Scan(&p.ID, &p.Key, &p.Name, &p.Description, &p.Icon, &p.Color,
		&p.BannerURL, &links, &p.Position, &repoID, &fullName, &htmlURL,
		&p.NextItemNumber, &p.Archived, &p.CreatedAt, &p.UpdatedAt)
	if repoID.Valid {
		p.GitHubRepoID = &repoID.Int64
	}
	p.GitHubFullName = fullName.String
	p.GitHubHTMLURL = htmlURL.String
	p.Links = ParseProjectLinks(links)
	return p, err
}

// ParseProjectLinks decodes the stored links JSON, dropping anything that is
// not an absolute http(s) URL so a bad value can never reach a template.
func ParseProjectLinks(raw string) []ProjectLink {
	var links []ProjectLink
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), &links); err != nil {
		return nil
	}
	out := make([]ProjectLink, 0, len(links))
	for _, l := range links {
		l.Label = strings.TrimSpace(l.Label)
		l.URL = strings.TrimSpace(l.URL)
		if l.URL == "" || !validExternalURL(l.URL) {
			continue
		}
		if l.Label == "" {
			l.Label = l.URL
		}
		out = append(out, l)
	}
	return out
}

func validExternalURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// CreateProject creates a project and its four default states atomically.
func (s *Store) CreateProject(ctx context.Context, key, name, description string) (Project, error) {
	k, err := normalizeKey(key)
	if err != nil {
		return Project{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return Project{}, errors.New("name is required")
	}
	now := Now()
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return Project{}, err
	}
	defer tx.Rollback()
	var maxPos sql.NullFloat64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(position) FROM projects`).Scan(&maxPos); err != nil {
		return Project{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO projects(key,name,description,position,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
		k, name, description, maxPos.Float64+1000, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Project{}, fmt.Errorf("project key %s already exists", k)
		}
		return Project{}, err
	}
	id, _ := res.LastInsertId()
	defaults := []struct {
		name, grp string
		pos       float64
	}{
		{"Backlog", "todo", 1000},
		{"Todo", "todo", 2000},
		{"In Progress", "in_progress", 3000},
		{"Done", "done", 4000},
	}
	for _, st := range defaults {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO states(project_id,name,grp,position) VALUES(?,?,?,?)`,
			id, st.name, st.grp, st.pos); err != nil {
			return Project{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Project{}, err
	}
	return s.GetProject(ctx, id)
}

// GetProject loads a project by id.
func (s *Store) GetProject(ctx context.Context, id int64) (Project, error) {
	p, err := scanProject(s.R.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// GetProjectByKey loads a project by its short key (case-insensitive).
func (s *Store) GetProjectByKey(ctx context.Context, key string) (Project, error) {
	p, err := scanProject(s.R.QueryRowContext(ctx,
		`SELECT `+projectCols+` FROM projects WHERE key = ?`, strings.ToUpper(strings.TrimSpace(key))))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// ListProjects returns projects ordered by name.
func (s *Store) ListProjects(ctx context.Context, includeArchived bool) ([]Project, error) {
	q := `SELECT ` + projectCols + ` FROM projects`
	if !includeArchived {
		q += ` WHERE archived = 0`
	}
	q += ` ORDER BY position, lower(name)`
	rows, err := s.R.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateProject renames a project and updates its description.
func (s *Store) UpdateProject(ctx context.Context, id int64, name, description string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("name is required")
	}
	res, err := s.W.ExecContext(ctx,
		`UPDATE projects SET name = ?, description = ?, updated_at = ? WHERE id = ?`,
		name, description, Now(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ProjectBranding is the editable presentation of a project.
type ProjectBranding struct {
	Name        string
	Description string
	Icon        string
	Color       string
	BannerURL   string
	Links       []ProjectLink
}

// SetProjectBranding saves the presentation fields. Links are stored as JSON
// after filtering to absolute http(s) URLs.
func (s *Store) SetProjectBranding(ctx context.Context, id int64, b ProjectBranding) error {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" {
		return errors.New("name is required")
	}
	b.Icon = strings.TrimSpace(b.Icon)
	if len([]rune(b.Icon)) > 8 {
		b.Icon = string([]rune(b.Icon)[:8])
	}
	if b.Color != "" && !validHexColor(b.Color) {
		b.Color = ""
	}
	links := b.Links
	if links == nil {
		links = []ProjectLink{}
	}
	filtered := make([]ProjectLink, 0, len(links))
	for _, l := range links {
		l.Label = strings.TrimSpace(l.Label)
		l.URL = strings.TrimSpace(l.URL)
		if l.URL == "" || !validExternalURL(l.URL) {
			continue
		}
		if l.Label == "" {
			l.Label = l.URL
		}
		filtered = append(filtered, l)
	}
	raw, err := json.Marshal(filtered)
	if err != nil {
		return err
	}
	res, err := s.W.ExecContext(ctx,
		`UPDATE projects SET name = ?, description = ?, icon = ?, color = ?, banner_url = ?, links = ?, updated_at = ?
		 WHERE id = ?`,
		b.Name, b.Description, b.Icon, b.Color, strings.TrimSpace(b.BannerURL), string(raw), Now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetProjectPositions stores a manual dashboard order. Unknown ids are
// ignored by the UPDATE.
func (s *Store) SetProjectPositions(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return errors.New("no projects given")
	}
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := Now()
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`UPDATE projects SET position = ?, updated_at = ? WHERE id = ?`,
			float64(i+1)*1000, now, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func validHexColor(v string) bool {
	if len(v) != 7 || v[0] != '#' {
		return false
	}
	for _, c := range v[1:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// SetArchived archives or unarchives a project.
func (s *Store) SetArchived(ctx context.Context, id int64, archived bool) error {
	_, err := s.W.ExecContext(ctx,
		`UPDATE projects SET archived = ?, updated_at = ? WHERE id = ?`, archived, Now(), id)
	return err
}

// SetProjectRepo links (or clears, when repoID is nil) a GitHub repository.
func (s *Store) SetProjectRepo(ctx context.Context, id int64, repoID *int64, fullName, htmlURL string) error {
	var rid any
	if repoID != nil {
		rid = *repoID
	}
	_, err := s.W.ExecContext(ctx,
		`UPDATE projects SET github_repo_id = ?, github_full_name = ?, github_html_url = ?, updated_at = ? WHERE id = ?`,
		rid, fullName, htmlURL, Now(), id)
	return err
}

// ListStates returns the kanban states of a project in display order.
func (s *Store) ListStates(ctx context.Context, projectID int64) ([]State, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT id,project_id,name,grp,position FROM states WHERE project_id = ? ORDER BY position, id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []State
	for rows.Next() {
		var st State
		if err := rows.Scan(&st.ID, &st.ProjectID, &st.Name, &st.Group, &st.Position); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// GetState loads a state by id.
func (s *Store) GetState(ctx context.Context, id int64) (State, error) {
	var st State
	err := s.R.QueryRowContext(ctx,
		`SELECT id,project_id,name,grp,position FROM states WHERE id = ?`, id).
		Scan(&st.ID, &st.ProjectID, &st.Name, &st.Group, &st.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	return st, err
}

// DoneState returns the first state in the done group for a project.
func (s *Store) DoneState(ctx context.Context, projectID int64) (State, error) {
	var st State
	err := s.R.QueryRowContext(ctx,
		`SELECT id,project_id,name,grp,position FROM states WHERE project_id = ? AND grp = 'done' ORDER BY position LIMIT 1`,
		projectID).Scan(&st.ID, &st.ProjectID, &st.Name, &st.Group, &st.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	return st, err
}

// FirstState returns the lowest-position state for a project.
func (s *Store) FirstState(ctx context.Context, projectID int64) (State, error) {
	var st State
	err := s.R.QueryRowContext(ctx,
		`SELECT id,project_id,name,grp,position FROM states WHERE project_id = ? ORDER BY position, id LIMIT 1`,
		projectID).Scan(&st.ID, &st.ProjectID, &st.Name, &st.Group, &st.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	return st, err
}
