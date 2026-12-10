package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Project is a board with a short key used for item numbers.
type Project struct {
	ID             int64  `json:"id"`
	Key            string `json:"key"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	GitHubRepoID   *int64 `json:"github_repo_id"`
	GitHubFullName string `json:"github_full_name"`
	GitHubHTMLURL  string `json:"github_html_url"`
	NextItemNumber int64  `json:"next_item_number"`
	Archived       bool   `json:"archived"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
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

const projectCols = `id,key,name,description,github_repo_id,github_full_name,github_html_url,next_item_number,archived,created_at,updated_at`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanProject(sc rowScanner) (Project, error) {
	var p Project
	var repoID sql.NullInt64
	var fullName, htmlURL sql.NullString
	err := sc.Scan(&p.ID, &p.Key, &p.Name, &p.Description, &repoID, &fullName, &htmlURL,
		&p.NextItemNumber, &p.Archived, &p.CreatedAt, &p.UpdatedAt)
	if repoID.Valid {
		p.GitHubRepoID = &repoID.Int64
	}
	p.GitHubFullName = fullName.String
	p.GitHubHTMLURL = htmlURL.String
	return p, err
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
	res, err := tx.ExecContext(ctx,
		`INSERT INTO projects(key,name,description,created_at,updated_at) VALUES(?,?,?,?,?)`,
		k, name, description, now, now)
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
	q += ` ORDER BY lower(name)`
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
