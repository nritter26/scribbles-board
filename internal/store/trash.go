package store

import (
	"context"
)

// ListDeletedItems returns all soft-deleted items, newest deletion first.
func (s *Store) ListDeletedItems(ctx context.Context) ([]Item, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT `+itemCols+itemFrom+` WHERE i.deleted_at IS NOT NULL ORDER BY i.deleted_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ListDeletedDocs returns all soft-deleted docs, newest deletion first.
func (s *Store) ListDeletedDocs(ctx context.Context) ([]Doc, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT `+docCols+docFrom+` WHERE d.deleted_at IS NOT NULL ORDER BY d.deleted_at DESC`)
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
