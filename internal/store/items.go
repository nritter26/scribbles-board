package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Item is a task card.
type Item struct {
	ID             int64    `json:"id"`
	ProjectID      *int64   `json:"project_id"`
	ProjectKey     string   `json:"project_key"`
	ProjectName    string   `json:"project_name"`
	Number         int64    `json:"number"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	StateID        *int64   `json:"state_id"`
	StateName      string   `json:"state_name"`
	StateGroup     string   `json:"state_group"`
	Priority       int      `json:"priority"`
	DueDate        *string  `json:"due_date"`
	Position       float64  `json:"position"`
	ParentID       *int64   `json:"parent_id"`
	CreatedAt      string   `json:"created_at"`
	UpdatedAt      string   `json:"updated_at"`
	CompletedAt    *string  `json:"completed_at"`
	DeletedAt      *string  `json:"deleted_at"`
	Kind           string   `json:"kind"`
	GroupKey       string   `json:"group_key"`
	Labels         []Label  `json:"labels"`
	Job            *JobInfo `json:"job,omitempty"`
	CommentCount   int      `json:"comment_count"`
	ChecklistDone  int      `json:"checklist_done"`
	ChecklistTotal int      `json:"checklist_total"`
	ParentKey      string   `json:"parent_key"`
}

// Key returns the human identifier, e.g. BOARD-42.
func (i Item) Key() string {
	key := i.ProjectKey
	if key == "" {
		key = "INBOX"
	}
	return fmt.Sprintf("%s-%d", key, i.Number)
}

const itemCols = `i.id, i.project_id, COALESCE(p.key,''), COALESCE(p.name,''), i.number, i.title, i.body,
	i.state_id, COALESCE(s.name,''), COALESCE(s.grp,'todo'), i.priority, i.due_date, i.position, i.parent_id,
	i.created_at, i.updated_at, i.completed_at, i.deleted_at, i.kind, i.group_key,
	COALESCE(pp.key || '-' || pi.number, '')`

const itemFrom = ` FROM items i
	LEFT JOIN projects p ON p.id = i.project_id
	LEFT JOIN states s ON s.id = i.state_id
	LEFT JOIN items pi ON pi.id = i.parent_id
	LEFT JOIN projects pp ON pp.id = pi.project_id `

func scanItem(sc rowScanner) (Item, error) {
	var it Item
	var projectID, stateID, parentID sql.NullInt64
	var due, completed, deleted sql.NullString
	err := sc.Scan(&it.ID, &projectID, &it.ProjectKey, &it.ProjectName, &it.Number, &it.Title,
		&it.Body, &stateID, &it.StateName, &it.StateGroup, &it.Priority, &due, &it.Position, &parentID,
		&it.CreatedAt, &it.UpdatedAt, &completed, &deleted, &it.Kind, &it.GroupKey, &it.ParentKey)
	if projectID.Valid {
		it.ProjectID = &projectID.Int64
	}
	if stateID.Valid {
		it.StateID = &stateID.Int64
	}
	if parentID.Valid {
		it.ParentID = &parentID.Int64
	}
	if due.Valid && due.String != "" {
		it.DueDate = &due.String
	}
	if completed.Valid && completed.String != "" {
		it.CompletedAt = &completed.String
	}
	if deleted.Valid && deleted.String != "" {
		it.DeletedAt = &deleted.String
	}
	return it, err
}

// ItemInput is the payload for creating an item.
type ItemInput struct {
	ProjectID *int64
	Title     string
	Body      string
	StateID   *int64
	Priority  int
	DueDate   *string
	ParentID  *int64
	Position  float64
	LabelIDs  []int64
}

// ItemUpdate is the payload for editing an item.
type ItemUpdate struct {
	Title    string
	Body     string
	StateID  *int64
	Priority int
	DueDate  *string
	ParentID *int64
}

// CreateItem inserts an item, allocating its project-relative number.
func (s *Store) CreateItem(ctx context.Context, in ItemInput) (Item, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return Item{}, errors.New("title is required")
	}
	if in.Priority < 0 || in.Priority > 4 {
		in.Priority = 0
	}
	now := Now()
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback()

	var number int64
	stateID := in.StateID
	if in.ProjectID != nil {
		// Verify project exists.
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id = ?`, *in.ProjectID).Scan(&exists); err != nil {
			return Item{}, err
		}
		if exists == 0 {
			return Item{}, ErrNotFound
		}
		if err := tx.QueryRowContext(ctx,
			`UPDATE projects SET next_item_number = next_item_number + 1 WHERE id = ? RETURNING next_item_number - 1`,
			*in.ProjectID).Scan(&number); err != nil {
			return Item{}, err
		}
		if stateID == nil {
			var sid int64
			err := tx.QueryRowContext(ctx,
				`SELECT id FROM states WHERE project_id = ? ORDER BY position, id LIMIT 1`, *in.ProjectID).Scan(&sid)
			if err == nil {
				stateID = &sid
			}
		}
		if stateID != nil {
			var belongs int
			if err := tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM states WHERE id = ? AND project_id = ?`, *stateID, *in.ProjectID).Scan(&belongs); err != nil {
				return Item{}, err
			}
			if belongs == 0 {
				return Item{}, errors.New("state does not belong to project")
			}
		}
	} else {
		// Inbox items share a global counter.
		var cur int64
		err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM settings WHERE key = 'inbox_counter'`).Scan(&cur)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Item{}, err
		}
		cur++
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO settings(key,value) VALUES('inbox_counter',?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			strconv.FormatInt(cur, 10)); err != nil {
			return Item{}, err
		}
		number = cur
	}

	position := in.Position
	if position == 0 {
		var maxPos sql.NullFloat64
		if stateID != nil {
			err = tx.QueryRowContext(ctx,
				`SELECT MAX(position) FROM items WHERE state_id = ? AND deleted_at IS NULL`, *stateID).Scan(&maxPos)
		} else {
			err = tx.QueryRowContext(ctx,
				`SELECT MAX(position) FROM items WHERE project_id IS NULL AND state_id IS NULL AND deleted_at IS NULL`).Scan(&maxPos)
		}
		if err != nil {
			return Item{}, err
		}
		position = maxPos.Float64 + 1000
	}

	completedAt := any(nil)
	if stateID != nil {
		var grp string
		if err := tx.QueryRowContext(ctx, `SELECT grp FROM states WHERE id = ?`, *stateID).Scan(&grp); err != nil {
			return Item{}, err
		}
		if grp == "done" {
			completedAt = now
		}
	}

	res, err := tx.ExecContext(ctx,
		`INSERT INTO items(project_id,number,title,body,state_id,priority,due_date,position,parent_id,created_at,updated_at,completed_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		int64Arg(in.ProjectID), number, in.Title, in.Body, int64Arg(stateID), in.Priority,
		stringArg(in.DueDate), position, int64Arg(in.ParentID), now, now, completedAt)
	if err != nil {
		return Item{}, err
	}
	id, _ := res.LastInsertId()
	for _, labelID := range in.LabelIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO item_labels(item_id,label_id) VALUES(?,?)`, id, labelID); err != nil {
			return Item{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	return s.GetItem(ctx, id)
}

// GetItem loads one item by id.
func (s *Store) GetItem(ctx context.Context, id int64) (Item, error) {
	it, err := scanItem(s.R.QueryRowContext(ctx, `SELECT `+itemCols+itemFrom+` WHERE i.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return it, ErrNotFound
	}
	if err != nil {
		return it, err
	}
	items := []Item{it}
	if err := s.hydrate(ctx, items); err != nil {
		return it, err
	}
	return items[0], nil
}

// GetItemByNumber loads an item by project id and number.
func (s *Store) GetItemByNumber(ctx context.Context, projectID, number int64) (Item, error) {
	it, err := scanItem(s.R.QueryRowContext(ctx,
		`SELECT `+itemCols+itemFrom+` WHERE i.project_id = ? AND i.number = ? AND i.deleted_at IS NULL`, projectID, number))
	if errors.Is(err, sql.ErrNoRows) {
		return it, ErrNotFound
	}
	if err != nil {
		return it, err
	}
	items := []Item{it}
	if err := s.hydrate(ctx, items); err != nil {
		return it, err
	}
	return items[0], nil
}

// GetItemByKey resolves BOARD-42 style identifiers, including INBOX-3.
func (s *Store) GetItemByKey(ctx context.Context, key string) (Item, error) {
	idx := strings.LastIndex(key, "-")
	if idx <= 0 {
		return Item{}, ErrNotFound
	}
	num, err := strconv.ParseInt(key[idx+1:], 10, 64)
	if err != nil {
		return Item{}, ErrNotFound
	}
	prefix := key[:idx]
	if strings.EqualFold(prefix, "INBOX") {
		it, err := scanItem(s.R.QueryRowContext(ctx,
			`SELECT `+itemCols+itemFrom+` WHERE i.project_id IS NULL AND i.number = ? AND i.deleted_at IS NULL`, num))
		if errors.Is(err, sql.ErrNoRows) {
			return it, ErrNotFound
		}
		if err != nil {
			return it, err
		}
		items := []Item{it}
		if err := s.hydrate(ctx, items); err != nil {
			return it, err
		}
		return items[0], nil
	}
	p, err := s.GetProjectByKey(ctx, prefix)
	if err != nil {
		return Item{}, err
	}
	return s.GetItemByNumber(ctx, p.ID, num)
}

// UpdateItem updates editable fields and keeps completed_at in sync with the
// target state's group.
func (s *Store) UpdateItem(ctx context.Context, id int64, in ItemUpdate) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return errors.New("title is required")
	}
	if in.Priority < 0 || in.Priority > 4 {
		in.Priority = 0
	}
	cur, err := s.GetItem(ctx, id)
	if err != nil {
		return err
	}
	if in.ParentID != nil {
		if *in.ParentID == id {
			return errors.New("an item cannot be its own parent")
		}
		if err := s.checkParentCycle(ctx, id, *in.ParentID); err != nil {
			return err
		}
	}
	stateID := in.StateID
	if stateID == nil {
		stateID = cur.StateID
	}
	completedAt := any(nil)
	if stateID != nil {
		var grp string
		err := s.R.QueryRowContext(ctx, `SELECT grp FROM states WHERE id = ?`, *stateID).Scan(&grp)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("unknown state")
			}
			return err
		}
		if grp == "done" {
			if cur.CompletedAt != nil {
				completedAt = *cur.CompletedAt
			} else {
				completedAt = Now()
			}
		}
	} else if cur.CompletedAt != nil {
		// Inbox items (no state) keep their completion flag when edited.
		completedAt = *cur.CompletedAt
	}
	_, err = s.W.ExecContext(ctx,
		`UPDATE items SET title=?, body=?, state_id=?, priority=?, due_date=?, parent_id=?, updated_at=?, completed_at=? WHERE id=?`,
		in.Title, in.Body, int64Arg(stateID), in.Priority, stringArg(in.DueDate), int64Arg(in.ParentID), Now(), completedAt, id)
	return err
}

func (s *Store) checkParentCycle(ctx context.Context, itemID, parentID int64) error {
	seen := 0
	cur := parentID
	for cur != 0 && seen < 100 {
		if cur == itemID {
			return errors.New("parent would create a cycle")
		}
		var next sql.NullInt64
		err := s.R.QueryRowContext(ctx, `SELECT parent_id FROM items WHERE id = ?`, cur).Scan(&next)
		if err != nil {
			return err
		}
		if !next.Valid {
			return nil
		}
		cur = next.Int64
		seen++
	}
	return nil
}

// MoveItem changes state and position in one request (drag and drop). If the
// float gap between neighbouring cards gets too small, the column is
// renumbered in the same transaction.
func (s *Store) MoveItem(ctx context.Context, id, stateID int64, position float64) error {
	st, err := s.GetState(ctx, stateID)
	if err != nil {
		return err
	}
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var completedAt any
	if st.Group == "done" {
		completedAt = Now()
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE items SET state_id = ?, position = ?, completed_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		stateID, position, completedAt, Now(), id); err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT id, position FROM items WHERE state_id = ? AND deleted_at IS NULL ORDER BY position, id`, stateID)
	if err != nil {
		return err
	}
	type posRow struct {
		id  int64
		pos float64
	}
	var list []posRow
	for rows.Next() {
		var r posRow
		if err := rows.Scan(&r.id, &r.pos); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	needsRenumber := false
	for i := 1; i < len(list); i++ {
		if list[i].pos-list[i-1].pos < 0.001 {
			needsRenumber = true
			break
		}
	}
	if needsRenumber {
		for i, r := range list {
			if _, err := tx.ExecContext(ctx,
				`UPDATE items SET position = ? WHERE id = ?`, float64((i+1)*1000), r.id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// CompleteItem moves an item to its project's Done state (or marks inbox items
// complete when they have no project).
func (s *Store) CompleteItem(ctx context.Context, id int64) (bool, error) {
	it, err := s.GetItem(ctx, id)
	if err != nil {
		return false, err
	}
	if it.CompletedAt != nil {
		return false, nil
	}
	if it.ProjectID != nil {
		st, err := s.DoneState(ctx, *it.ProjectID)
		if err != nil {
			return false, err
		}
		var maxPos sql.NullFloat64
		if err := s.R.QueryRowContext(ctx,
			`SELECT MAX(position) FROM items WHERE state_id = ?`, st.ID).Scan(&maxPos); err != nil {
			return false, err
		}
		if err := s.MoveItem(ctx, id, st.ID, maxPos.Float64+1000); err != nil {
			return false, err
		}
		return true, nil
	}
	_, err = s.W.ExecContext(ctx,
		`UPDATE items SET completed_at = ?, updated_at = ? WHERE id = ?`, Now(), Now(), id)
	return err == nil, err
}

// SetItemBody updates only the markdown body (used by API/editor saves).
func (s *Store) SetItemBody(ctx context.Context, id int64, body string) error {
	_, err := s.W.ExecContext(ctx,
		`UPDATE items SET body = ?, updated_at = ? WHERE id = ?`, body, Now(), id)
	return err
}

// SoftDeleteItem moves an item to the trash and removes it from search.
func (s *Store) SoftDeleteItem(ctx context.Context, id int64) error {
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`UPDATE items SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, Now(), Now(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM search WHERE kind = 'item' AND ref_id = ?`, strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	return tx.Commit()
}

// RestoreItem restores an item from the trash.
func (s *Store) RestoreItem(ctx context.Context, id int64) error {
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var title, body string
	if err := tx.QueryRowContext(ctx, `SELECT title, body FROM items WHERE id = ?`, id).Scan(&title, &body); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE items SET deleted_at = NULL, updated_at = ? WHERE id = ?`, Now(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM search WHERE kind = 'item' AND ref_id = ?`, strconv.FormatInt(id, 10)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO search(kind,ref_id,title,body) VALUES('item',?,?,?)`,
		strconv.FormatInt(id, 10), title, body); err != nil {
		return err
	}
	return tx.Commit()
}

// PurgeItem permanently deletes an item and any links to or from it.
func (s *Store) PurgeItem(ctx context.Context, id int64) error {
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM links WHERE (source_type = 'item' AND source_id = ?) OR (target_type = 'item' AND target_id = ?)`,
		id, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM items WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ItemFilter narrows a list view query.
type ItemFilter struct {
	ProjectID *int64
	StateID   *int64
	LabelID   *int64
	Priority  *int
	Due       string
	Inbox     bool
	OpenOnly  bool
}

// ListItems returns non-deleted items matching the filter.
func (s *Store) ListItems(ctx context.Context, f ItemFilter) ([]Item, error) {
	var where []string
	var args []any
	where = append(where, "i.deleted_at IS NULL")
	if f.ProjectID != nil {
		where = append(where, "i.project_id = ?")
		args = append(args, *f.ProjectID)
	}
	if f.Inbox {
		where = append(where, "i.project_id IS NULL")
	}
	if f.StateID != nil {
		where = append(where, "i.state_id = ?")
		args = append(args, *f.StateID)
	}
	if f.LabelID != nil {
		where = append(where, "EXISTS (SELECT 1 FROM item_labels il WHERE il.item_id = i.id AND il.label_id = ?)")
		args = append(args, *f.LabelID)
	}
	if f.Priority != nil {
		where = append(where, "i.priority = ?")
		args = append(args, *f.Priority)
	}
	today := Today()
	switch f.Due {
	case "overdue":
		where = append(where, "i.due_date IS NOT NULL AND i.due_date < ?", "i.completed_at IS NULL")
		args = append(args, today)
	case "today":
		where = append(where, "i.due_date IS NOT NULL AND i.due_date <= ? AND i.completed_at IS NULL")
		args = append(args, today)
	case "week":
		where = append(where, "i.due_date IS NOT NULL AND i.due_date <= ? AND i.completed_at IS NULL")
		args = append(args, addDays(today, 7))
	case "none":
		where = append(where, "i.due_date IS NULL")
	}
	if f.OpenOnly {
		where = append(where, "i.completed_at IS NULL")
	}
	q := `SELECT ` + itemCols + itemFrom + ` WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY CASE WHEN s.position IS NULL THEN -1 ELSE s.position END, i.position, i.id`
	rows, err := s.R.QueryContext(ctx, q, args...)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.hydrate(ctx, out)
}

// ListItemsByProject returns all live items of a project in board order.
func (s *Store) ListItemsByProject(ctx context.Context, projectID int64) ([]Item, error) {
	return s.ListItems(ctx, ItemFilter{ProjectID: &projectID})
}

// ListInbox returns live items without a project.
func (s *Store) ListInbox(ctx context.Context) ([]Item, error) {
	return s.ListItems(ctx, ItemFilter{Inbox: true})
}

// ListDue returns open items due on or before the given date.
func (s *Store) ListDue(ctx context.Context, date string) ([]Item, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT `+itemCols+itemFrom+` WHERE i.deleted_at IS NULL AND i.completed_at IS NULL
		 AND i.due_date IS NOT NULL AND i.due_date <= ?
		 ORDER BY i.due_date, CASE i.priority WHEN 4 THEN 0 WHEN 3 THEN 1 WHEN 2 THEN 2 WHEN 1 THEN 3 ELSE 4 END`,
		date)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.hydrate(ctx, out)
}

// ListDueBetween returns open items due after from and up to to.
func (s *Store) ListDueBetween(ctx context.Context, from, to string) ([]Item, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT `+itemCols+itemFrom+` WHERE i.deleted_at IS NULL AND i.completed_at IS NULL
		 AND i.due_date IS NOT NULL AND i.due_date > ? AND i.due_date <= ?
		 ORDER BY i.due_date`,
		from, to)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.hydrate(ctx, out)
}

// RecentItems returns recently updated live items.
func (s *Store) RecentItems(ctx context.Context, limit int) ([]Item, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT `+itemCols+itemFrom+` WHERE i.deleted_at IS NULL ORDER BY i.updated_at DESC LIMIT ?`, limit)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.hydrate(ctx, out)
}

func (s *Store) hydrate(ctx context.Context, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	rows, err := s.R.QueryContext(ctx,
		`SELECT il.item_id, l.id, l.name, l.color FROM item_labels il
		 JOIN labels l ON l.id = il.label_id
		 WHERE il.item_id IN (`+joinIDs(ids)+`) ORDER BY lower(l.name)`)
	if err != nil {
		return err
	}
	byItem := map[int64][]Label{}
	for rows.Next() {
		var itemID int64
		var l Label
		if err := rows.Scan(&itemID, &l.ID, &l.Name, &l.Color); err != nil {
			rows.Close()
			return err
		}
		byItem[itemID] = append(byItem[itemID], l)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	counts := map[int64]int{}
	crows, err := s.R.QueryContext(ctx,
		`SELECT item_id, COUNT(*) FROM comments WHERE item_id IN (`+joinIDs(ids)+`) GROUP BY item_id`)
	if err != nil {
		return err
	}
	for crows.Next() {
		var id int64
		var n int
		if err := crows.Scan(&id, &n); err != nil {
			crows.Close()
			return err
		}
		counts[id] = n
	}
	if err := crows.Err(); err != nil {
		crows.Close()
		return err
	}
	crows.Close()

	for i := range items {
		items[i].Labels = byItem[items[i].ID]
		items[i].CommentCount = counts[items[i].ID]
	}
	return s.hydrateJobs(ctx, items)
}

// addDays adds n days to a YYYY-MM-DD date string.
func addDays(date string, n int) string {
	t, err := parseDate(date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, n).Format("2006-01-02")
}
