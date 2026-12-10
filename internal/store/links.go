package store

import (
	"context"
)

// LinkRef is a resolved outbound link target.
type LinkRef struct {
	TargetType string
	TargetID   int64
}

// Backlink is a source that links to the current item/doc.
type Backlink struct {
	SourceType  string
	SourceID    int64
	Title       string
	ProjectKey  string
	Number      int64
	IsCompleted bool
	IsDeleted   bool
}

// RebuildLinks replaces all outbound links for one source.
func (s *Store) RebuildLinks(ctx context.Context, sourceType string, sourceID int64, refs []LinkRef) error {
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM links WHERE source_type = ? AND source_id = ?`, sourceType, sourceID); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, r := range refs {
		if (r.TargetType != "item" && r.TargetType != "doc") || r.TargetID == 0 {
			continue
		}
		key := r.TargetType + ":" + itoa(r.TargetID)
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO links(source_type,source_id,target_type,target_id) VALUES(?,?,?,?)`,
			sourceType, sourceID, r.TargetType, r.TargetID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Backlinks returns the items and docs that link to a target.
func (s *Store) Backlinks(ctx context.Context, targetType string, targetID int64) ([]Backlink, error) {
	var out []Backlink
	rows, err := s.R.QueryContext(ctx,
		`SELECT l.source_type, l.source_id,
		        CASE WHEN l.source_type = 'item' THEN COALESCE(i.title,'') ELSE COALESCE(d.title,'') END,
		        CASE WHEN l.source_type = 'item' THEN COALESCE(p.key,'') ELSE '' END,
		        CASE WHEN l.source_type = 'item' THEN COALESCE(i.number,0) ELSE 0 END,
		        CASE WHEN l.source_type = 'item' THEN i.completed_at IS NOT NULL ELSE 0 END,
		        CASE WHEN l.source_type = 'item' THEN i.deleted_at IS NOT NULL ELSE d.deleted_at IS NOT NULL END
		 FROM links l
		 LEFT JOIN items i ON l.source_type = 'item' AND i.id = l.source_id
		 LEFT JOIN projects p ON p.id = i.project_id
		 LEFT JOIN docs d ON l.source_type = 'doc' AND d.id = l.source_id
		 WHERE l.target_type = ? AND l.target_id = ?
		 ORDER BY l.source_type, l.source_id`, targetType, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b Backlink
		if err := rows.Scan(&b.SourceType, &b.SourceID, &b.Title, &b.ProjectKey, &b.Number,
			&b.IsCompleted, &b.IsDeleted); err != nil {
			return nil, err
		}
		if b.IsDeleted {
			continue
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeleteLinksFrom removes outgoing links for a source (used on hard delete).
func (s *Store) DeleteLinksFrom(ctx context.Context, sourceType string, sourceID int64) error {
	_, err := s.W.ExecContext(ctx,
		`DELETE FROM links WHERE source_type = ? AND source_id = ?`, sourceType, sourceID)
	return err
}
