package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Doc is a markdown document, optionally nested and/or attached to a project.
type Doc struct {
	ID          int64   `json:"id"`
	ProjectID   *int64  `json:"project_id"`
	ProjectKey  string  `json:"project_key"`
	ParentID    *int64  `json:"parent_id"`
	ParentTitle string  `json:"parent_title"`
	Title       string  `json:"title"`
	Body        string  `json:"body"`
	Position    float64 `json:"position"`
	Pinned      bool    `json:"pinned"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	DeletedAt   *string `json:"deleted_at"`
}

// DocRevision is a saved snapshot of an earlier doc version.
type DocRevision struct {
	ID        int64  `json:"id"`
	DocID     int64  `json:"doc_id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

const docCols = `d.id, d.project_id, COALESCE(p.key,''), d.parent_id, COALESCE(pd.title,''),
	d.title, d.body, d.position, d.pinned, d.created_at, d.updated_at, d.deleted_at`

const docFrom = ` FROM docs d
	LEFT JOIN projects p ON p.id = d.project_id
	LEFT JOIN docs pd ON pd.id = d.parent_id `

func scanDoc(sc rowScanner) (Doc, error) {
	var d Doc
	var projectID, parentID sql.NullInt64
	var deleted sql.NullString
	err := sc.Scan(&d.ID, &projectID, &d.ProjectKey, &parentID, &d.ParentTitle,
		&d.Title, &d.Body, &d.Position, &d.Pinned, &d.CreatedAt, &d.UpdatedAt, &deleted)
	if projectID.Valid {
		d.ProjectID = &projectID.Int64
	}
	if parentID.Valid {
		d.ParentID = &parentID.Int64
	}
	if deleted.Valid && deleted.String != "" {
		d.DeletedAt = &deleted.String
	}
	return d, err
}

// DocInput is the payload for creating a doc.
type DocInput struct {
	ProjectID *int64
	ParentID  *int64
	Title     string
	Body      string
	Pinned    bool
}

// CreateDoc inserts a doc and records its first revision.
func (s *Store) CreateDoc(ctx context.Context, in DocInput) (Doc, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		in.Title = "Untitled"
	}
	now := Now()
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return Doc{}, err
	}
	defer tx.Rollback()
	var maxPos sql.NullFloat64
	if in.ParentID != nil {
		err = tx.QueryRowContext(ctx, `SELECT MAX(position) FROM docs WHERE parent_id = ?`, *in.ParentID).Scan(&maxPos)
	} else if in.ProjectID != nil {
		err = tx.QueryRowContext(ctx,
			`SELECT MAX(position) FROM docs WHERE parent_id IS NULL AND project_id = ?`, *in.ProjectID).Scan(&maxPos)
	} else {
		err = tx.QueryRowContext(ctx,
			`SELECT MAX(position) FROM docs WHERE parent_id IS NULL AND project_id IS NULL`).Scan(&maxPos)
	}
	if err != nil {
		return Doc{}, err
	}
	pos := maxPos.Float64 + 1000
	res, err := tx.ExecContext(ctx,
		`INSERT INTO docs(project_id,parent_id,title,body,position,pinned,created_at,updated_at)
		 VALUES(?,?,?,?,?,?,?,?)`,
		int64Arg(in.ProjectID), int64Arg(in.ParentID), in.Title, in.Body, pos, in.Pinned, now, now)
	if err != nil {
		return Doc{}, err
	}
	id, _ := res.LastInsertId()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO doc_revisions(doc_id,title,body,created_at) VALUES(?,?,?,?)`,
		id, in.Title, in.Body, now); err != nil {
		return Doc{}, err
	}
	if err := tx.Commit(); err != nil {
		return Doc{}, err
	}
	return s.GetDoc(ctx, id)
}

// GetDoc loads a doc by id (including soft-deleted rows).
func (s *Store) GetDoc(ctx context.Context, id int64) (Doc, error) {
	d, err := scanDoc(s.R.QueryRowContext(ctx, `SELECT `+docCols+docFrom+` WHERE d.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// FindDocByTitle resolves a wiki link target by title (case-insensitive).
func (s *Store) FindDocByTitle(ctx context.Context, title string) (Doc, error) {
	d, err := scanDoc(s.R.QueryRowContext(ctx,
		`SELECT `+docCols+docFrom+` WHERE lower(d.title) = lower(?) AND d.deleted_at IS NULL ORDER BY d.id LIMIT 1`,
		strings.TrimSpace(title)))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

// UpdateDoc saves a doc, recording a throttled revision of the previous state.
func (s *Store) UpdateDoc(ctx context.Context, id int64, title, body string, parentID *int64, pinned bool) error {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Untitled"
	}
	old, err := s.GetDoc(ctx, id)
	if err != nil {
		return err
	}
	if parentID != nil {
		if *parentID == id {
			return errors.New("a doc cannot be its own parent")
		}
		if err := s.checkDocParentCycle(ctx, id, *parentID); err != nil {
			return err
		}
	}
	now := Now()
	changed := old.Title != title || old.Body != body
	if changed {
		var lastRev string
		err := s.R.QueryRowContext(ctx,
			`SELECT created_at FROM doc_revisions WHERE doc_id = ? ORDER BY id DESC LIMIT 1`, id).Scan(&lastRev)
		last := old.CreatedAt
		if err == nil {
			last = lastRev
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if since(last) >= time.Minute {
			if _, err := s.W.ExecContext(ctx,
				`INSERT INTO doc_revisions(doc_id,title,body,created_at) VALUES(?,?,?,?)`,
				id, old.Title, old.Body, now); err != nil {
				return err
			}
		}
	}
	_, err = s.W.ExecContext(ctx,
		`UPDATE docs SET title=?, body=?, parent_id=?, pinned=?, updated_at=? WHERE id=?`,
		title, body, int64Arg(parentID), pinned, now, id)
	return err
}

func (s *Store) checkDocParentCycle(ctx context.Context, docID, parentID int64) error {
	cur := parentID
	for i := 0; i < 100 && cur != 0; i++ {
		if cur == docID {
			return errors.New("parent would create a cycle")
		}
		var next sql.NullInt64
		if err := s.R.QueryRowContext(ctx, `SELECT parent_id FROM docs WHERE id = ?`, cur).Scan(&next); err != nil {
			return err
		}
		if !next.Valid {
			return nil
		}
		cur = next.Int64
	}
	return nil
}

// SetDocPinned toggles the pinned flag.
func (s *Store) SetDocPinned(ctx context.Context, id int64, pinned bool) error {
	_, err := s.W.ExecContext(ctx, `UPDATE docs SET pinned = ?, updated_at = ? WHERE id = ?`, pinned, Now(), id)
	return err
}

// ListDocs returns live docs. When projectID is nil and includeGlobal is true,
// all docs are returned; when projectID is set, that project's docs plus global
// docs (if includeGlobal) are returned.
func (s *Store) ListDocs(ctx context.Context, projectID *int64, includeGlobal bool) ([]Doc, error) {
	var where []string
	var args []any
	where = append(where, "d.deleted_at IS NULL")
	if projectID != nil {
		if includeGlobal {
			where = append(where, "(d.project_id = ? OR d.project_id IS NULL)")
			args = append(args, *projectID)
		} else {
			where = append(where, "d.project_id = ?")
			args = append(args, *projectID)
		}
	}
	q := `SELECT ` + docCols + docFrom + ` WHERE ` + strings.Join(where, " AND ") + ` ORDER BY d.position, d.id`
	rows, err := s.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Doc
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListPinnedDocs returns pinned docs for the sidebar.
func (s *Store) ListPinnedDocs(ctx context.Context) ([]Doc, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT `+docCols+docFrom+` WHERE d.pinned = 1 AND d.deleted_at IS NULL ORDER BY d.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Doc
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListRevisions returns a doc's revision history, newest first.
func (s *Store) ListRevisions(ctx context.Context, docID int64) ([]DocRevision, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT id,doc_id,title,body,created_at FROM doc_revisions WHERE doc_id = ? ORDER BY id DESC`, docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocRevision
	for rows.Next() {
		var r DocRevision
		if err := rows.Scan(&r.ID, &r.DocID, &r.Title, &r.Body, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SoftDeleteDoc moves a doc to the trash and removes it from search.
func (s *Store) SoftDeleteDoc(ctx context.Context, id int64) error {
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE docs SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, Now(), Now(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM search WHERE kind = 'doc' AND ref_id = ?`, strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	return tx.Commit()
}

// RestoreDoc restores a doc from the trash.
func (s *Store) RestoreDoc(ctx context.Context, id int64) error {
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var title, body string
	if err := tx.QueryRowContext(ctx, `SELECT title, body FROM docs WHERE id = ?`, id).Scan(&title, &body); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE docs SET deleted_at = NULL, updated_at = ? WHERE id = ?`, Now(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM search WHERE kind = 'doc' AND ref_id = ?`, strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO search(kind,ref_id,title,body) VALUES('doc',?,?,?)`,
		strconv.FormatInt(id, 10), title, body); err != nil {
		return err
	}
	return tx.Commit()
}

// PurgeDoc permanently deletes a doc and any links to or from it.
func (s *Store) PurgeDoc(ctx context.Context, id int64) error {
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM links WHERE (source_type = 'doc' AND source_id = ?) OR (target_type = 'doc' AND target_id = ?)`,
		id, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM docs WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
