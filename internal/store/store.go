// Package store contains all SQLite queries for Moscovy.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"scribbles/internal/db"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// Store wraps the writer and reader pools.
type Store struct {
	W *sql.DB
	R *sql.DB
}

// New builds a Store from an opened database.
func New(d *db.DB) *Store { return &Store{W: d.Write, R: d.Read} }

// Now returns the current UTC timestamp in ISO-8601 form.
func Now() string { return time.Now().UTC().Format(time.RFC3339) }

// Today returns the current UTC date as YYYY-MM-DD.
func Today() string { return time.Now().UTC().Format("2006-01-02") }

// Label is a colored item label.
type Label struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Comment is a markdown comment on an item.
type Comment struct {
	ID        int64  `json:"id"`
	ItemID    int64  `json:"item_id"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

// Attachment metadata; bytes live in object storage.
type Attachment struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	Mime      string `json:"mime"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	S3Key     string `json:"s3_key"`
	CreatedAt string `json:"created_at"`
}

// --- settings -------------------------------------------------------------

// GetSetting returns a setting value or def.
func (s *Store) GetSetting(ctx context.Context, key, def string) (string, error) {
	var v string
	err := s.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	return v, err
}

// SetSetting upserts a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.W.ExecContext(ctx,
		`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value)
	return err
}

// --- labels ---------------------------------------------------------------

// ListLabels returns all labels ordered by name.
func (s *Store) ListLabels(ctx context.Context) ([]Label, error) {
	rows, err := s.R.QueryContext(ctx, `SELECT id, name, color FROM labels ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Label
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.ID, &l.Name, &l.Color); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// CreateLabel creates a label, returning the existing one if the name exists.
func (s *Store) CreateLabel(ctx context.Context, name, color string) (Label, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Label{}, errors.New("label name is required")
	}
	if color == "" {
		color = "#888888"
	}
	if _, err := s.W.ExecContext(ctx,
		`INSERT INTO labels(name,color) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET color = excluded.color`,
		name, color); err != nil {
		return Label{}, err
	}
	var l Label
	err := s.R.QueryRowContext(ctx, `SELECT id,name,color FROM labels WHERE name = ?`, name).
		Scan(&l.ID, &l.Name, &l.Color)
	return l, err
}

// UpdateLabel renames and recolors an existing label. The name must stay
// unique across the board.
func (s *Store) UpdateLabel(ctx context.Context, id int64, name, color string) (Label, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Label{}, errors.New("label name is required")
	}
	if color == "" {
		color = "#888888"
	}
	res, err := s.W.ExecContext(ctx,
		`UPDATE labels SET name = ?, color = ? WHERE id = ?`, name, color, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Label{}, errors.New("a label with that name already exists")
		}
		return Label{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Label{}, ErrNotFound
	}
	var l Label
	err = s.R.QueryRowContext(ctx, `SELECT id,name,color FROM labels WHERE id = ?`, id).
		Scan(&l.ID, &l.Name, &l.Color)
	return l, err
}

// DeleteLabel removes a label and its item attachments.
func (s *Store) DeleteLabel(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM labels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetItemLabels replaces the labels attached to an item.
func (s *Store) SetItemLabels(ctx context.Context, itemID int64, labelIDs []int64) error {
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_labels WHERE item_id = ?`, itemID); err != nil {
		return err
	}
	for _, id := range labelIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO item_labels(item_id,label_id) VALUES(?,?)`, itemID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- comments -------------------------------------------------------------

// ListComments returns comments for an item, oldest first.
func (s *Store) ListComments(ctx context.Context, itemID int64) ([]Comment, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT id, item_id, body, created_at FROM comments WHERE item_id = ? ORDER BY id`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Comment
	for rows.Next() {
		var c Comment
		if err := rows.Scan(&c.ID, &c.ItemID, &c.Body, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddComment inserts a comment.
func (s *Store) AddComment(ctx context.Context, itemID int64, body string) (Comment, error) {
	now := Now()
	res, err := s.W.ExecContext(ctx,
		`INSERT INTO comments(item_id,body,created_at) VALUES(?,?,?)`, itemID, body, now)
	if err != nil {
		return Comment{}, err
	}
	id, _ := res.LastInsertId()
	return Comment{ID: id, ItemID: itemID, Body: body, CreatedAt: now}, nil
}

// DeleteComment removes a comment.
func (s *Store) DeleteComment(ctx context.Context, itemID, commentID int64) error {
	_, err := s.W.ExecContext(ctx, `DELETE FROM comments WHERE id = ? AND item_id = ?`, commentID, itemID)
	return err
}

// --- attachments ----------------------------------------------------------

// GetAttachment looks an attachment up by id.
func (s *Store) GetAttachment(ctx context.Context, id string) (Attachment, error) {
	var a Attachment
	err := s.R.QueryRowContext(ctx,
		`SELECT id,filename,mime,size,sha256,s3_key,created_at FROM attachments WHERE id = ?`, id).
		Scan(&a.ID, &a.Filename, &a.Mime, &a.Size, &a.SHA256, &a.S3Key, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// GetAttachmentBySHA finds a deduplicated attachment.
func (s *Store) GetAttachmentBySHA(ctx context.Context, sha string) (Attachment, error) {
	var a Attachment
	err := s.R.QueryRowContext(ctx,
		`SELECT id,filename,mime,size,sha256,s3_key,created_at FROM attachments WHERE sha256 = ?`, sha).
		Scan(&a.ID, &a.Filename, &a.Mime, &a.Size, &a.SHA256, &a.S3Key, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// CreateAttachment stores attachment metadata.
func (s *Store) CreateAttachment(ctx context.Context, a Attachment) error {
	_, err := s.W.ExecContext(ctx,
		`INSERT INTO attachments(id,filename,mime,size,sha256,s3_key,created_at) VALUES(?,?,?,?,?,?,?)`,
		a.ID, a.Filename, a.Mime, a.Size, a.SHA256, a.S3Key, a.CreatedAt)
	return err
}

// ListAttachments returns all attachments (used by export).
func (s *Store) ListAttachments(ctx context.Context) ([]Attachment, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT id,filename,mime,size,sha256,s3_key,created_at FROM attachments ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.Filename, &a.Mime, &a.Size, &a.SHA256, &a.S3Key, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// --- misc -----------------------------------------------------------------

// CountOpenItems returns the number of open, non-deleted items.
func (s *Store) CountOpenItems(ctx context.Context) (int, error) {
	var n int
	err := s.R.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM items WHERE deleted_at IS NULL AND completed_at IS NULL`).Scan(&n)
	return n, err
}

// Ping verifies the database is reachable.
func (s *Store) Ping(ctx context.Context) error { return s.R.PingContext(ctx) }

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func int64Arg(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func stringArg(v *string) any {
	if v == nil {
		return nil
	}
	return *v
}

func joinIDs(ids []int64) string {
	var b strings.Builder
	for i, id := range ids {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%d", id)
	}
	return b.String()
}
