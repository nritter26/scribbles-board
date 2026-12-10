package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

// SearchHit is one FTS result.
type SearchHit struct {
	Kind    string
	RefID   int64
	Title   string
	Snippet string
}

// Search runs an FTS5 trigram query over titles and bodies. Queries shorter
// than three characters fall back to LIKE, since trigram cannot match them.
func (s *Store) Search(ctx context.Context, q string, limit int) ([]SearchHit, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var rows *sql.Rows
	var err error
	if len([]rune(q)) < 3 {
		like := "%" + q + "%"
		rows, err = s.R.QueryContext(ctx,
			`SELECT kind, ref_id, title, substr(body,1,240) FROM search
			 WHERE title LIKE ? OR body LIKE ? LIMIT ?`, like, like, limit)
	} else {
		phrase := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
		rows, err = s.R.QueryContext(ctx,
			`SELECT kind, ref_id, title, snippet(search, 3, '<mark>', '</mark>', '…', 12)
			 FROM search WHERE search MATCH ? ORDER BY rank LIMIT ?`, phrase, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		var kind, refID, title, snippet string
		if err := rows.Scan(&kind, &refID, &title, &snippet); err != nil {
			return nil, err
		}
		id, _ := strconv.ParseInt(refID, 10, 64)
		out = append(out, SearchHit{Kind: kind, RefID: id, Title: title, Snippet: snippet})
	}
	return out, rows.Err()
}

// TitleEntry is a lightweight title used by the command palette fuzzy index.
type TitleEntry struct {
	Kind     string
	ID       int64
	Title    string
	Subtitle string
	URL      string
}

// ListTitles returns the titles of all live projects, items and docs.
func (s *Store) ListTitles(ctx context.Context) ([]TitleEntry, error) {
	var out []TitleEntry
	rows, err := s.R.QueryContext(ctx, `SELECT id,key,name FROM projects WHERE archived = 0 ORDER BY key`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var key, name string
		if err := rows.Scan(&id, &key, &name); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, TitleEntry{Kind: "project", ID: id, Title: name, Subtitle: key, URL: "/projects/" + key})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = s.R.QueryContext(ctx,
		`SELECT i.id, i.title, COALESCE(p.key,'INBOX'), i.number FROM items i
		 LEFT JOIN projects p ON p.id = i.project_id
		 WHERE i.deleted_at IS NULL ORDER BY i.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, number int64
		var title, key string
		if err := rows.Scan(&id, &title, &key, &number); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, TitleEntry{
			Kind: "item", ID: id, Title: title,
			Subtitle: key + "-" + strconv.FormatInt(number, 10),
			URL:      "/items/" + strconv.FormatInt(id, 10),
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rows, err = s.R.QueryContext(ctx,
		`SELECT id, title FROM docs WHERE deleted_at IS NULL ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, TitleEntry{
			Kind: "doc", ID: id, Title: title, Subtitle: "Doc",
			URL: "/docs/" + strconv.FormatInt(id, 10),
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return out, nil
}
