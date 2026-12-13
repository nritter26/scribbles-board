package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// JobInfo is the scheduler-side data attached to a job card.
type JobInfo struct {
	ItemID         int64   `json:"item_id"`
	ScribblesJobID int64   `json:"scribbles_job_id"`
	GroupID        string  `json:"group_id"`
	JobType        string  `json:"job_type"`
	WorkerID       string  `json:"worker_id"`
	Accelerator    string  `json:"accelerator"`
	Attempts       int     `json:"attempts"`
	LastStatus     string  `json:"last_status"`
	RetryScheduled bool    `json:"retry_scheduled"`
	MLFlowRunID    string  `json:"mlflow_run_id"`
	GitCommit      string  `json:"git_commit"`
	Seed           string  `json:"seed"`
	Config         string  `json:"config"`
	Priority       int     `json:"priority"`
	LastError      string  `json:"last_error"`
	StartedAt      *string `json:"started_at"`
	FinishedAt     *string `json:"finished_at"`
	LastSeq        int64   `json:"last_seq"`
	UpdatedAt      string  `json:"updated_at"`
}

// RunSnapshot is the final metrics row for a finished job.
type RunSnapshot struct {
	JobID           int64              `json:"job_id"`
	Metrics         map[string]float64 `json:"metrics"`
	DurationSeconds float64            `json:"duration_seconds"`
	Hardware        string             `json:"hardware"`
	GitCommit       string             `json:"git_commit"`
	Seed            string             `json:"seed"`
	CreatedAt       string             `json:"created_at"`
}

// Worker is a fleet entry reported by Scribbles.
type Worker struct {
	ID            string  `json:"id"`
	Online        bool    `json:"online"`
	JobSlots      int     `json:"job_slots"`
	FreeRAMMB     int     `json:"free_ram_mb"`
	FreeVRAMMB    int     `json:"free_vram_mb"`
	LastHeartbeat *string `json:"last_heartbeat"`
	UpdatedAt     string  `json:"updated_at"`
}

// Model is a registered model version.
type Model struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Status      string `json:"status"`
	MLFlowURL   string `json:"mlflow_url"`
	ArtifactURI string `json:"artifact_uri"`
	SourceJobID *int64 `json:"source_job_id"`
	NotesDocID  *int64 `json:"notes_doc_id"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// Group is a sweep group card.
type Group struct {
	GroupID       string `json:"group_id"`
	Name          string `json:"name"`
	ConfigSummary string `json:"config_summary"`
	ItemID        *int64 `json:"item_id"`
	NotesDocID    *int64 `json:"notes_doc_id"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// SyncState is the single-row event sync cursor.
type SyncState struct {
	Cursor        int64   `json:"cursor"`
	LastSuccess   *string `json:"last_success"`
	LastError     string  `json:"last_error"`
	EventsApplied int64   `json:"events_applied"`
	UpdatedAt     string  `json:"updated_at"`
}

const jobLinkCols = `item_id, scribbles_job_id, COALESCE(group_id,''), job_type, COALESCE(worker_id,''),
	COALESCE(accelerator,''), attempts, last_status, retry_scheduled, COALESCE(mlflow_run_id,''),
	COALESCE(git_commit,''), COALESCE(seed,''), COALESCE(config,'{}'), started_at, finished_at, last_seq, updated_at, priority, COALESCE(last_error,'')`

const jobInsertCols = `item_id, scribbles_job_id, group_id, job_type, worker_id, accelerator,
	attempts, last_status, retry_scheduled, mlflow_run_id, git_commit, seed, config, started_at,
	finished_at, last_seq, updated_at, priority, last_error`

func scanJobInfo(sc rowScanner) (JobInfo, error) {
	var j JobInfo
	var started, finished sql.NullString
	var retry int
	err := sc.Scan(&j.ItemID, &j.ScribblesJobID, &j.GroupID, &j.JobType, &j.WorkerID,
		&j.Accelerator, &j.Attempts, &j.LastStatus, &retry, &j.MLFlowRunID,
		&j.GitCommit, &j.Seed, &j.Config, &started, &finished, &j.LastSeq, &j.UpdatedAt, &j.Priority, &j.LastError)
	j.RetryScheduled = retry != 0
	if started.Valid && started.String != "" {
		j.StartedAt = &started.String
	}
	if finished.Valid && finished.String != "" {
		j.FinishedAt = &finished.String
	}
	return j, err
}

// hydrateJobs attaches scheduler data to items loaded from the database.
func (s *Store) hydrateJobs(ctx context.Context, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	rows, err := s.R.QueryContext(ctx,
		`SELECT `+jobLinkCols+` FROM job_links WHERE item_id IN (`+joinIDs(ids)+`)`)
	if err != nil {
		// The table only exists after the AI migration; a plain board build
		// must not fail here.
		return nil
	}
	defer rows.Close()
	byItem := map[int64]JobInfo{}
	for rows.Next() {
		j, err := scanJobInfo(rows)
		if err != nil {
			return err
		}
		byItem[j.ItemID] = j
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range items {
		if j, ok := byItem[items[i].ID]; ok {
			jc := j
			items[i].Kind = "job"
			items[i].GroupKey = j.GroupID
			items[i].Job = &jc
		}
	}
	return nil
}

// GetJobByScribblesID loads the card for a scheduler job id.
func (s *Store) GetJobByScribblesID(ctx context.Context, jobID int64) (JobInfo, error) {
	j, err := scanJobInfo(s.R.QueryRowContext(ctx,
		`SELECT `+jobLinkCols+` FROM job_links WHERE scribbles_job_id = ?`, jobID))
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	return j, err
}

// JobCardInput describes the card state derived from a scheduler event.
type JobCardInput struct {
	ProjectID      int64
	ScribblesJobID int64
	Title          string
	Body           string
	StateName      string
	StateGroup     string
	GroupID        string
	JobType        string
	WorkerID       string
	Accelerator    string
	Attempts       int
	LastStatus     string
	RetryScheduled bool
	MLFlowRunID    string
	GitCommit      string
	Seed           string
	Config         string
	Error          string
	ParentID       *int64
	StartedAt      *string
	FinishedAt     *string
	LastSeq        int64
	LabelNames     []string
}

// UpsertJobCard creates or updates the card for one job. It is idempotent: the
// same job id always maps to the same item.
func (s *Store) UpsertJobCard(ctx context.Context, in JobCardInput) (Item, error) {
	if in.ScribblesJobID == 0 {
		return Item{}, errors.New("scribbles job id is required")
	}
	if in.ProjectID == 0 {
		return Item{}, errors.New("project is required")
	}
	if in.Title == "" {
		in.Title = in.JobType
	}
	if in.Title == "" {
		in.Title = "job"
	}
	stateID, err := s.ensureState(ctx, in.ProjectID, in.StateName, in.StateGroup)
	if err != nil {
		return Item{}, err
	}
	now := Now()
	if in.StateGroup == "done" && in.FinishedAt == nil {
		in.FinishedAt = &now
	}
	if in.StateGroup == "in_progress" && in.StartedAt == nil {
		in.StartedAt = &now
	}

	existing, err := s.GetJobByScribblesID(ctx, in.ScribblesJobID)
	if errors.Is(err, ErrNotFound) {
		it, err := s.CreateItem(ctx, ItemInput{
			ProjectID: &in.ProjectID, Title: in.Title, Body: in.Body, StateID: &stateID,
			ParentID: in.ParentID,
		})
		if err != nil {
			return Item{}, err
		}
		if _, err := s.W.ExecContext(ctx,
			`UPDATE items SET kind = 'job', group_key = ?, parent_id = COALESCE(?, parent_id) WHERE id = ?`,
			in.GroupID, int64Arg(in.ParentID), it.ID); err != nil {
			return Item{}, err
		}
		if err := s.setJobLabels(ctx, it.ID, in.LabelNames); err != nil {
			return Item{}, err
		}
		if _, err := s.W.ExecContext(ctx,
			`INSERT INTO job_links(`+jobInsertCols+`)
			 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,'')`,
			it.ID, in.ScribblesJobID, in.GroupID, in.JobType, in.WorkerID,
			in.Accelerator, maxInt(in.Attempts, 1), in.LastStatus, boolInt(in.RetryScheduled),
			in.MLFlowRunID, in.GitCommit, in.Seed, configOr(in.Config), in.StartedAt, in.FinishedAt, in.LastSeq, now); err != nil {
			return Item{}, err
		}
		return s.GetItem(ctx, it.ID)
	}
	if err != nil {
		return Item{}, err
	}

	// The API job response does not expose the worker, attempt, group or
	// title that an event payload or a board submission can carry. Keep the
	// known value instead of clearing it on every poll.
	if in.GroupID == "" {
		in.GroupID = existing.GroupID
	}
	if in.JobType == "" {
		in.JobType = existing.JobType
	}
	if in.WorkerID == "" {
		in.WorkerID = existing.WorkerID
	}
	if in.Accelerator == "" {
		in.Accelerator = existing.Accelerator
	}
	if in.Attempts == 0 {
		in.Attempts = existing.Attempts
	}
	if in.MLFlowRunID == "" {
		in.MLFlowRunID = existing.MLFlowRunID
	}
	if in.GitCommit == "" {
		in.GitCommit = existing.GitCommit
	}
	if in.Seed == "" {
		in.Seed = existing.Seed
	}
	if in.Config == "" || in.Config == "{}" {
		in.Config = existing.Config
	}
	if in.StartedAt == nil {
		in.StartedAt = existing.StartedAt
	}
	if in.FinishedAt == nil {
		in.FinishedAt = existing.FinishedAt
	}

	// Update the existing card. Move it only when the mapped column changes,
	// and always append at the end of the target column.
	if _, err := s.W.ExecContext(ctx,
		`UPDATE items SET title = ?, body = ?, group_key = ?, parent_id = COALESCE(?, parent_id), updated_at = ? WHERE id = ?`,
		in.Title, in.Body, in.GroupID, int64Arg(in.ParentID), now, existing.ItemID); err != nil {
		return Item{}, err
	}
	cur, err := s.GetItem(ctx, existing.ItemID)
	if err != nil {
		return Item{}, err
	}
	if cur.StateID == nil || *cur.StateID != stateID {
		var maxPos sql.NullFloat64
		if err := s.R.QueryRowContext(ctx,
			`SELECT MAX(position) FROM items WHERE state_id = ? AND deleted_at IS NULL`, stateID).Scan(&maxPos); err != nil {
			return Item{}, err
		}
		if err := s.MoveItem(ctx, existing.ItemID, stateID, maxPos.Float64+1000); err != nil {
			return Item{}, err
		}
	}
	if err := s.setJobLabels(ctx, existing.ItemID, in.LabelNames); err != nil {
		return Item{}, err
	}
	if _, err := s.W.ExecContext(ctx,
		`UPDATE job_links SET group_id = ?, job_type = ?, worker_id = ?, accelerator = ?,
		 attempts = ?, last_status = ?, retry_scheduled = ?, mlflow_run_id = ?, git_commit = ?,
		 seed = ?, config = ?, started_at = COALESCE(?, started_at), finished_at = COALESCE(?, finished_at),
		 last_seq = ?, updated_at = ?
		 WHERE scribbles_job_id = ?`,
		in.GroupID, in.JobType, in.WorkerID, in.Accelerator, maxInt(in.Attempts, 1),
		in.LastStatus, boolInt(in.RetryScheduled), in.MLFlowRunID, in.GitCommit, in.Seed, configOr(in.Config),
		in.StartedAt, in.FinishedAt, in.LastSeq, now, in.ScribblesJobID); err != nil {
		return Item{}, err
	}
	return s.GetItem(ctx, existing.ItemID)
}

// configOr keeps the config column valid JSON.
func configOr(v string) string {
	if strings.TrimSpace(v) == "" {
		return "{}"
	}
	return v
}

// SetJobStatus records a scheduler status on an existing card.
func (s *Store) SetJobStatus(ctx context.Context, jobID int64, status string) error {
	_, err := s.W.ExecContext(ctx,
		`UPDATE job_links SET last_status = ?, updated_at = ? WHERE scribbles_job_id = ?`,
		status, Now(), jobID)
	return err
}

func (s *Store) setJobLabels(ctx context.Context, itemID int64, names []string) error {
	var ids []int64
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		color := "#888888"
		switch name {
		case "failed":
			color = "#E5484D"
		case "cancelled":
			color = "#8B8D98"
		case "job":
			color = "#7C6CF0"
		}
		l, err := s.CreateLabel(ctx, name, color)
		if err != nil {
			return err
		}
		ids = append(ids, l.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	return s.SetItemLabels(ctx, itemID, ids)
}

// ensureState returns the project state with the given name, creating it at
// the end of the board when it does not exist yet.
func (s *Store) ensureState(ctx context.Context, projectID int64, name, grp string) (int64, error) {
	if name == "" {
		name = "Todo"
	}
	if grp == "" {
		grp = "todo"
	}
	var id int64
	err := s.R.QueryRowContext(ctx,
		`SELECT id FROM states WHERE project_id = ? AND name = ?`, projectID, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var maxPos sql.NullFloat64
	if err := s.R.QueryRowContext(ctx,
		`SELECT MAX(position) FROM states WHERE project_id = ?`, projectID).Scan(&maxPos); err != nil {
		return 0, err
	}
	res, err := s.W.ExecContext(ctx,
		`INSERT INTO states(project_id,name,grp,position) VALUES(?,?,?,?)`,
		projectID, name, grp, maxPos.Float64+1000)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// EnsureAttentionState makes sure an AI project has the Needs attention
// column after the normal in-progress columns.
func (s *Store) EnsureAttentionState(ctx context.Context, projectID int64) error {
	_, err := s.ensureState(ctx, projectID, "Needs attention", "in_progress")
	return err
}

// EnsureProject returns the AI project, creating it when it is missing.
func (s *Store) EnsureProject(ctx context.Context, key, name string) (Project, error) {
	if key == "" {
		key = "ML"
	}
	p, err := s.GetProjectByKey(ctx, key)
	if err == nil {
		return p, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return p, err
	}
	if name == "" {
		name = "Scribbles AI"
	}
	p, err = s.CreateProject(ctx, key, name, "Jobs, runs and models from Scribbles Cloud")
	if err != nil {
		return p, err
	}
	if err := s.EnsureAttentionState(ctx, p.ID); err != nil {
		return p, err
	}
	return p, nil
}

// --- run snapshots --------------------------------------------------------

// SaveRunSnapshot upserts the final metrics for a job.
func (s *Store) SaveRunSnapshot(ctx context.Context, snap RunSnapshot) error {
	if snap.Metrics == nil {
		snap.Metrics = map[string]float64{}
	}
	body, err := json.Marshal(snap.Metrics)
	if err != nil {
		return err
	}
	_, err = s.W.ExecContext(ctx,
		`INSERT INTO run_snapshots(job_id,metrics,duration_seconds,hardware,git_commit,seed,created_at)
		 VALUES(?,?,?,?,?,?,?)
		 ON CONFLICT(job_id) DO UPDATE SET metrics = excluded.metrics,
		   duration_seconds = excluded.duration_seconds, hardware = excluded.hardware,
		   git_commit = excluded.git_commit, seed = excluded.seed`,
		snap.JobID, string(body), snap.DurationSeconds, snap.Hardware, snap.GitCommit, snap.Seed, Now())
	return err
}

// GetRunSnapshot loads a snapshot; ErrNotFound when the job has not finished.
func (s *Store) GetRunSnapshot(ctx context.Context, jobID int64) (RunSnapshot, error) {
	var snap RunSnapshot
	var body string
	err := s.R.QueryRowContext(ctx,
		`SELECT job_id, metrics, duration_seconds, hardware, git_commit, seed, created_at
		 FROM run_snapshots WHERE job_id = ?`, jobID).
		Scan(&snap.JobID, &body, &snap.DurationSeconds, &snap.Hardware, &snap.GitCommit, &snap.Seed, &snap.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return snap, ErrNotFound
	}
	if err != nil {
		return snap, err
	}
	snap.Metrics = map[string]float64{}
	_ = json.Unmarshal([]byte(body), &snap.Metrics)
	return snap, nil
}

// --- runs -----------------------------------------------------------------

// JobRow is one row of the Runs table.
type JobRow struct {
	ItemID     int64        `json:"item_id"`
	Key        string       `json:"key"`
	Title      string       `json:"title"`
	URL        string       `json:"url"`
	ProjectKey string       `json:"project_key"`
	StateName  string       `json:"state_name"`
	Job        JobInfo      `json:"job"`
	Snapshot   *RunSnapshot `json:"snapshot,omitempty"`
	Labels     []Label      `json:"labels"`
	CreatedAt  string       `json:"created_at"`
	UpdatedAt  string       `json:"updated_at"`
}

// JobFilter narrows the Runs view.
type JobFilter struct {
	GroupID  string
	WorkerID string
	Status   string
	IDs      []int64 // scribbles job ids (compare view)
	Limit    int
}

// ListJobs returns job cards joined with their snapshots, newest first.
func (s *Store) ListJobs(ctx context.Context, f JobFilter) ([]JobRow, error) {
	var where []string
	var args []any
	where = append(where, "i.deleted_at IS NULL")
	if f.GroupID != "" {
		where = append(where, "j.group_id = ?")
		args = append(args, f.GroupID)
	}
	if f.WorkerID != "" {
		where = append(where, "j.worker_id = ?")
		args = append(args, f.WorkerID)
	}
	if f.Status != "" {
		where = append(where, "j.last_status = ?")
		args = append(args, f.Status)
	}
	if len(f.IDs) > 0 {
		where = append(where, "j.scribbles_job_id IN ("+placeholders(len(f.IDs))+")")
		for _, id := range f.IDs {
			args = append(args, id)
		}
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT i.id, COALESCE(p.key,'') || '-' || i.number, i.title, COALESCE(p.key,''),
		COALESCE(st.name,''), j.scribbles_job_id, COALESCE(j.group_id,''), j.job_type,
		COALESCE(j.worker_id,''), COALESCE(j.accelerator,''), j.attempts, j.last_status,
		j.retry_scheduled, COALESCE(j.mlflow_run_id,''), COALESCE(j.git_commit,''),
		COALESCE(j.seed,''), COALESCE(j.config,'{}'), j.started_at, j.finished_at, j.last_seq, j.updated_at,
		i.created_at, i.updated_at
		FROM job_links j JOIN items i ON i.id = j.item_id
		LEFT JOIN projects p ON p.id = i.project_id
		LEFT JOIN states st ON st.id = i.state_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY COALESCE(j.finished_at, j.updated_at) DESC LIMIT ` + strconv.Itoa(limit)
	rows, err := s.R.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobRow
	for rows.Next() {
		var r JobRow
		var started, finished sql.NullString
		var retry int
		if err := rows.Scan(&r.ItemID, &r.Key, &r.Title, &r.ProjectKey, &r.StateName,
			&r.Job.ScribblesJobID, &r.Job.GroupID, &r.Job.JobType, &r.Job.WorkerID,
			&r.Job.Accelerator, &r.Job.Attempts, &r.Job.LastStatus, &retry,
			&r.Job.MLFlowRunID, &r.Job.GitCommit, &r.Job.Seed, &r.Job.Config, &started, &finished,
			&r.Job.LastSeq, &r.Job.UpdatedAt, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Job.ItemID = r.ItemID
		r.Job.RetryScheduled = retry != 0
		if started.Valid && started.String != "" {
			r.Job.StartedAt = &started.String
		}
		if finished.Valid && finished.String != "" {
			r.Job.FinishedAt = &finished.String
		}
		r.URL = "/items/" + intString(r.ItemID)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if snap, err := s.GetRunSnapshot(ctx, out[i].Job.ScribblesJobID); err == nil {
			out[i].Snapshot = &snap
		}
	}
	return out, nil
}

// ListRunMetrics returns every metric key found in the given runs.
func ListRunMetrics(rows []JobRow) []string {
	seen := map[string]bool{}
	var keys []string
	for _, r := range rows {
		if r.Snapshot == nil {
			continue
		}
		for k := range r.Snapshot.Metrics {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

// --- groups ---------------------------------------------------------------

// EnsureGroup upserts a sweep group.
func (s *Store) EnsureGroup(ctx context.Context, groupID, name, summary string) error {
	if groupID == "" {
		return nil
	}
	now := Now()
	_, err := s.W.ExecContext(ctx,
		`INSERT INTO groups(group_id,name,config_summary,created_at,updated_at) VALUES(?,?,?,?,?)
		 ON CONFLICT(group_id) DO UPDATE SET name = excluded.name,
		   config_summary = excluded.config_summary, updated_at = excluded.updated_at`,
		groupID, name, summary, now, now)
	return err
}

// ListGroups returns sweep groups ordered by most recent activity.
func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT group_id,name,config_summary,item_id,notes_doc_id,created_at,updated_at
		 FROM groups ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		var itemID, notes sql.NullInt64
		if err := rows.Scan(&g.GroupID, &g.Name, &g.ConfigSummary, &itemID, &notes,
			&g.CreatedAt, &g.UpdatedAt); err != nil {
			return nil, err
		}
		if itemID.Valid {
			g.ItemID = &itemID.Int64
		}
		if notes.Valid {
			g.NotesDocID = &notes.Int64
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GetGroupByItem loads the group behind a group card.
func (s *Store) GetGroupByItem(ctx context.Context, itemID int64) (Group, error) {
	var g Group
	var itemIDCol, notes sql.NullInt64
	err := s.R.QueryRowContext(ctx,
		`SELECT group_id,name,config_summary,item_id,notes_doc_id,created_at,updated_at
		 FROM groups WHERE item_id = ?`, itemID).
		Scan(&g.GroupID, &g.Name, &g.ConfigSummary, &itemIDCol, &notes, &g.CreatedAt, &g.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	if itemIDCol.Valid {
		g.ItemID = &itemIDCol.Int64
	}
	if notes.Valid {
		g.NotesDocID = &notes.Int64
	}
	return g, err
}

// SetGroupNotesDoc links a group to a markdown write-up doc.
func (s *Store) SetGroupNotesDoc(ctx context.Context, groupID string, docID *int64) error {
	_, err := s.W.ExecContext(ctx,
		`UPDATE groups SET notes_doc_id = ?, updated_at = ? WHERE group_id = ?`,
		int64Arg(docID), Now(), groupID)
	return err
}

// EnsureGroupCard returns the board card for a sweep group, creating it (and
// the groups row) when it does not exist. Job cards for the group become its
// children and are collapsed under it on the board.
func (s *Store) EnsureGroupCard(ctx context.Context, projectID int64, groupID, name, summary string) (int64, error) {
	if groupID == "" {
		return 0, errors.New("group id is required")
	}
	if err := s.EnsureGroup(ctx, groupID, name, summary); err != nil {
		return 0, err
	}
	var itemID sql.NullInt64
	if err := s.R.QueryRowContext(ctx,
		`SELECT item_id FROM groups WHERE group_id = ?`, groupID).Scan(&itemID); err != nil {
		return 0, err
	}
	if itemID.Valid && itemID.Int64 > 0 {
		var alive int
		if err := s.R.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM items WHERE id = ? AND deleted_at IS NULL`, itemID.Int64).Scan(&alive); err == nil && alive > 0 {
			return itemID.Int64, nil
		}
	}
	if name == "" {
		name = "Sweep " + groupID
	}
	stateID, err := s.ensureState(ctx, projectID, "In Progress", "in_progress")
	if err != nil {
		return 0, err
	}
	it, err := s.CreateItem(ctx, ItemInput{
		ProjectID: &projectID, Title: name, Body: summary, StateID: &stateID,
	})
	if err != nil {
		return 0, err
	}
	if _, err := s.W.ExecContext(ctx,
		`UPDATE items SET kind = 'group' WHERE id = ?`, it.ID); err != nil {
		return 0, err
	}
	if err := s.setJobLabels(ctx, it.ID, []string{"group"}); err != nil {
		return 0, err
	}
	if _, err := s.W.ExecContext(ctx,
		`UPDATE groups SET item_id = ?, updated_at = ? WHERE group_id = ?`, it.ID, Now(), groupID); err != nil {
		return 0, err
	}
	return it.ID, nil
}

// RefreshGroupCard moves the group card to the aggregate column and records a
// short summary: Needs attention when any child failed, Done when all children
// are terminal, In Progress while anything is active, otherwise Todo.
func (s *Store) RefreshGroupCard(ctx context.Context, groupID string) error {
	if groupID == "" {
		return nil
	}
	var itemID sql.NullInt64
	if err := s.R.QueryRowContext(ctx,
		`SELECT item_id FROM groups WHERE group_id = ?`, groupID).Scan(&itemID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if !itemID.Valid || itemID.Int64 == 0 {
		return nil
	}
	var projectID sql.NullInt64
	if err := s.R.QueryRowContext(ctx,
		`SELECT project_id FROM items WHERE id = ?`, itemID.Int64).Scan(&projectID); err != nil {
		return err
	}
	if !projectID.Valid {
		return nil
	}
	rows, err := s.R.QueryContext(ctx,
		`SELECT j.last_status, j.retry_scheduled FROM job_links j
		 JOIN items i ON i.id = j.item_id
		 WHERE j.group_id = ? AND i.deleted_at IS NULL`, groupID)
	if err != nil {
		return err
	}
	defer rows.Close()
	total, ok, failed, active, pending := 0, 0, 0, 0, 0
	for rows.Next() {
		var status string
		var retry int
		if err := rows.Scan(&status, &retry); err != nil {
			return err
		}
		total++
		up := strings.ToUpper(status)
		switch up {
		case "SUCCEEDED", "CANCELLED":
			ok++
		case "FAILED":
			if retry != 0 {
				active++
			} else {
				failed++
			}
		case "RUNNING", "SUBMITTING":
			active++
		default:
			pending++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if total == 0 {
		return nil
	}
	column, grp := "Todo", "todo"
	switch {
	case failed > 0:
		column, grp = "Needs attention", "in_progress"
	case ok == total:
		column, grp = "Done", "done"
	case active > 0:
		column, grp = "In Progress", "in_progress"
	}
	stateID, err := s.ensureState(ctx, projectID.Int64, column, grp)
	if err != nil {
		return err
	}
	cur, err := s.GetItem(ctx, itemID.Int64)
	if err != nil {
		return err
	}
	if cur.StateID == nil || *cur.StateID != stateID {
		var maxPos sql.NullFloat64
		if err := s.R.QueryRowContext(ctx,
			`SELECT MAX(position) FROM items WHERE state_id = ? AND deleted_at IS NULL`, stateID).Scan(&maxPos); err != nil {
			return err
		}
		if err := s.MoveItem(ctx, itemID.Int64, stateID, maxPos.Float64+1000); err != nil {
			return err
		}
	}
	summary := fmt.Sprintf("Sweep **%s** · %d jobs: %d ok, %d failed, %d running, %d queued",
		groupID, total, ok, failed, active, pending)
	_, err = s.W.ExecContext(ctx,
		`UPDATE items SET body = ?, updated_at = ? WHERE id = ?`, summary, Now(), itemID.Int64)
	return err
}

// --- workers --------------------------------------------------------------

// UpsertWorker records a worker heartbeat.
func (s *Store) UpsertWorker(ctx context.Context, w Worker) error {
	if w.ID == "" {
		return errors.New("worker id is required")
	}
	now := Now()
	if w.LastHeartbeat == nil {
		w.LastHeartbeat = &now
	}
	_, err := s.W.ExecContext(ctx,
		`INSERT INTO workers(id,online,job_slots,free_ram_mb,free_vram_mb,last_heartbeat,updated_at)
		 VALUES(?,?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET online = excluded.online, job_slots = excluded.job_slots,
		   free_ram_mb = excluded.free_ram_mb, free_vram_mb = excluded.free_vram_mb,
		   last_heartbeat = excluded.last_heartbeat, updated_at = excluded.updated_at`,
		w.ID, boolInt(w.Online), w.JobSlots, w.FreeRAMMB, w.FreeVRAMMB, w.LastHeartbeat, now)
	return err
}

// ListWorkers returns the fleet, online first.
func (s *Store) ListWorkers(ctx context.Context) ([]Worker, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT id,online,job_slots,free_ram_mb,free_vram_mb,last_heartbeat,updated_at
		 FROM workers ORDER BY online DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Worker
	for rows.Next() {
		var w Worker
		var online int
		var hb sql.NullString
		if err := rows.Scan(&w.ID, &online, &w.JobSlots, &w.FreeRAMMB, &w.FreeVRAMMB, &hb, &w.UpdatedAt); err != nil {
			return nil, err
		}
		w.Online = online != 0
		if hb.Valid && hb.String != "" {
			w.LastHeartbeat = &hb.String
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// --- models ---------------------------------------------------------------

// Model lifecycle statuses.
const (
	ModelCandidate  = "candidate"
	ModelProduction = "production"
	ModelArchived   = "archived"
)

// CreateModel registers a model version.
func (s *Store) CreateModel(ctx context.Context, m Model) (Model, error) {
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		return m, errors.New("model name is required")
	}
	now := Now()
	res, err := s.W.ExecContext(ctx,
		`INSERT INTO models(name,version,mlflow_url,artifact_uri,source_job_id,notes_doc_id,created_at,updated_at)
		 VALUES(?,?,?,?,?,?,?,?)
		 ON CONFLICT(name,version) DO UPDATE SET mlflow_url = excluded.mlflow_url,
		   artifact_uri = excluded.artifact_uri, source_job_id = excluded.source_job_id,
		   notes_doc_id = excluded.notes_doc_id, updated_at = excluded.updated_at`,
		m.Name, m.Version, m.MLFlowURL, m.ArtifactURI, int64Arg(m.SourceJobID), int64Arg(m.NotesDocID), now, now)
	if err != nil {
		return m, err
	}
	id, _ := res.LastInsertId()
	if id == 0 {
		_ = s.R.QueryRowContext(ctx, `SELECT id FROM models WHERE name = ? AND version = ?`,
			m.Name, m.Version).Scan(&id)
	}
	return s.GetModel(ctx, id)
}

// GetModel loads one model row.
func (s *Store) GetModel(ctx context.Context, id int64) (Model, error) {
	var m Model
	var src, notes sql.NullInt64
	err := s.R.QueryRowContext(ctx,
		`SELECT id,name,version,status,mlflow_url,artifact_uri,source_job_id,notes_doc_id,created_at,updated_at
		 FROM models WHERE id = ?`, id).
		Scan(&m.ID, &m.Name, &m.Version, &m.Status, &m.MLFlowURL, &m.ArtifactURI, &src, &notes, &m.CreatedAt, &m.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	if src.Valid {
		m.SourceJobID = &src.Int64
	}
	if notes.Valid {
		m.NotesDocID = &notes.Int64
	}
	return m, err
}

// ListModels returns all registered models, newest first.
func (s *Store) ListModels(ctx context.Context) ([]Model, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT id,name,version,status,mlflow_url,artifact_uri,source_job_id,notes_doc_id,created_at,updated_at
		 FROM models ORDER BY name, version DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Model
	for rows.Next() {
		var m Model
		var src, notes sql.NullInt64
		if err := rows.Scan(&m.ID, &m.Name, &m.Version, &m.Status, &m.MLFlowURL, &m.ArtifactURI, &src, &notes,
			&m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		if src.Valid {
			m.SourceJobID = &src.Int64
		}
		if notes.Valid {
			m.NotesDocID = &notes.Int64
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// PromoteModel marks one version as production and archives the other
// versions of the same model, which also covers rolling back to an older
// version.
func (s *Store) PromoteModel(ctx context.Context, id int64) (Model, error) {
	m, err := s.GetModel(ctx, id)
	if err != nil {
		return m, err
	}
	tx, err := s.W.BeginTx(ctx, nil)
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	now := Now()
	if _, err := tx.ExecContext(ctx,
		`UPDATE models SET status = ?, updated_at = ? WHERE name = ? AND status = ?`,
		ModelArchived, now, m.Name, ModelProduction); err != nil {
		return m, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE models SET status = ?, updated_at = ? WHERE id = ?`,
		ModelProduction, now, id); err != nil {
		return m, err
	}
	if err := tx.Commit(); err != nil {
		return m, err
	}
	return s.GetModel(ctx, id)
}

// ArchiveModel retires a version without deleting its provenance.
func (s *Store) ArchiveModel(ctx context.Context, id int64) (Model, error) {
	if _, err := s.W.ExecContext(ctx,
		`UPDATE models SET status = ?, updated_at = ? WHERE id = ?`,
		ModelArchived, Now(), id); err != nil {
		return Model{}, err
	}
	return s.GetModel(ctx, id)
}

// --- event cursor and dedupe ---------------------------------------------

// GetSyncState loads the cursor row.
func (s *Store) GetSyncState(ctx context.Context) (SyncState, error) {
	var st SyncState
	var last, updated sql.NullString
	err := s.R.QueryRowContext(ctx,
		`SELECT cursor,last_success,COALESCE(last_error,''),events_applied,COALESCE(updated_at,'')
		 FROM sync_state WHERE id = 1`).
		Scan(&st.Cursor, &last, &st.LastError, &st.EventsApplied, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if last.Valid && last.String != "" {
		st.LastSuccess = &last.String
	}
	st.UpdatedAt = updated.String
	return st, err
}

// SetSyncCursor moves the catch-up cursor and records the result.
func (s *Store) SetSyncCursor(ctx context.Context, cursor int64, syncErr string) error {
	now := Now()
	if syncErr != "" {
		_, err := s.W.ExecContext(ctx,
			`UPDATE sync_state SET last_error = ?, updated_at = ? WHERE id = 1`, syncErr, now)
		return err
	}
	_, err := s.W.ExecContext(ctx,
		`UPDATE sync_state SET cursor = MAX(cursor, ?), last_success = ?, last_error = '', updated_at = ? WHERE id = 1`,
		cursor, now, now)
	return err
}

// AddEventsApplied increments the processed-event counter.
func (s *Store) AddEventsApplied(ctx context.Context, n int64) error {
	_, err := s.W.ExecContext(ctx,
		`UPDATE sync_state SET events_applied = events_applied + ? WHERE id = 1`, n)
	return err
}

// RecordEvent stores an event id. It reports false when the event was already
// applied, which makes webhook delivery safe to retry.
func (s *Store) RecordEvent(ctx context.Context, eventID string, seq, jobID int64, typ string) (bool, error) {
	res, err := s.W.ExecContext(ctx,
		`INSERT OR IGNORE INTO scribbles_events(event_id,seq,job_id,type,received_at) VALUES(?,?,?,?,?)`,
		eventID, seq, jobID, typ, Now())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// LastEventSeq returns the highest sequence already applied to a job.
func (s *Store) LastEventSeq(ctx context.Context, jobID int64) int64 {
	var seq int64
	_ = s.R.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq),0) FROM scribbles_events WHERE job_id = ?`, jobID).Scan(&seq)
	return seq
}

// --- templates ------------------------------------------------------------

// JobTemplate is a stored job config used by the submit form. Priority and
// target are Board hints: the Scribbles API accepts the config and execution
// target but has no priority field, so priority orders the Board's own queue.
type JobTemplate struct {
	Name         string `json:"name"`
	Config       string `json:"config"`
	Priority     int    `json:"priority"`
	Target       string `json:"target"`
	Requirements string `json:"requirements"`
	UpdatedAt    string `json:"updated_at"`
}

// PriorityLabel is the readable priority for the template and run tables.
func (t JobTemplate) PriorityLabel() string { return PriorityLabel(t.Priority) }

// PriorityLabel maps a stored priority to a readable label.
func PriorityLabel(priority int) string {
	switch {
	case priority >= 2:
		return "high"
	case priority == 1:
		return "elevated"
	case priority <= -1:
		return "low"
	default:
		return "normal"
	}
}

// SaveJobTemplate stores or replaces a job config template.
func (s *Store) SaveJobTemplate(ctx context.Context, t JobTemplate) error {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" {
		return errors.New("template name is required")
	}
	if strings.TrimSpace(t.Config) == "" {
		t.Config = "{}"
	}
	if strings.TrimSpace(t.Requirements) == "" {
		t.Requirements = "{}"
	}
	_, err := s.W.ExecContext(ctx,
		`INSERT INTO job_templates(name,config,priority,target,requirements,updated_at) VALUES(?,?,?,?,?,?)
		 ON CONFLICT(name) DO UPDATE SET config = excluded.config, priority = excluded.priority,
		   target = excluded.target, requirements = excluded.requirements, updated_at = excluded.updated_at`,
		t.Name, t.Config, t.Priority, t.Target, t.Requirements, Now())
	return err
}

// DeleteJobTemplate removes a saved template.
func (s *Store) DeleteJobTemplate(ctx context.Context, name string) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM job_templates WHERE name = ?`, strings.TrimSpace(name))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetJobTemplate loads one saved template.
func (s *Store) GetJobTemplate(ctx context.Context, name string) (JobTemplate, error) {
	var t JobTemplate
	err := s.R.QueryRowContext(ctx,
		`SELECT name,config,priority,target,requirements,updated_at FROM job_templates WHERE name = ?`,
		strings.TrimSpace(name)).
		Scan(&t.Name, &t.Config, &t.Priority, &t.Target, &t.Requirements, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// ListJobTemplates returns stored templates with the highest priority first.
func (s *Store) ListJobTemplates(ctx context.Context) ([]JobTemplate, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT name,config,priority,target,requirements,updated_at FROM job_templates ORDER BY priority DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobTemplate
	for rows.Next() {
		var t JobTemplate
		if err := rows.Scan(&t.Name, &t.Config, &t.Priority, &t.Target, &t.Requirements, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetJobPriority stores the Board-side priority for a tracked job.
func (s *Store) SetJobPriority(ctx context.Context, scribblesJobID int64, priority int) error {
	_, err := s.W.ExecContext(ctx,
		`UPDATE job_links SET priority = ?, updated_at = ? WHERE scribbles_job_id = ?`,
		priority, Now(), scribblesJobID)
	return err
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func intString(v int64) string {
	return strconv.FormatInt(v, 10)
}

// HasEvent reports whether a webhook event was already applied.
func (s *Store) HasEvent(ctx context.Context, eventID string) bool {
	var n int
	if err := s.R.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM scribbles_events WHERE event_id = ?`, eventID).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

// DurationLabel formats seconds as a short human duration.
func (r JobRow) DurationLabel() string {
	secs := 0.0
	switch {
	case r.Snapshot != nil && r.Snapshot.DurationSeconds > 0:
		secs = r.Snapshot.DurationSeconds
	case r.Job.StartedAt != nil && r.Job.FinishedAt != nil:
		if start, err := time.Parse(time.RFC3339, *r.Job.StartedAt); err == nil {
			if end, err := time.Parse(time.RFC3339, *r.Job.FinishedAt); err == nil {
				secs = end.Sub(start).Seconds()
			}
		}
	}
	if secs <= 0 {
		return "—"
	}
	if secs < 60 {
		return strconv.Itoa(int(secs)) + "s"
	}
	if secs < 3600 {
		return strconv.Itoa(int(secs/60)) + "m"
	}
	return strconv.FormatFloat(secs/3600, 'f', 1, 64) + "h"
}

// PrimaryMetric picks the most useful final metric for a run row.
func (r JobRow) PrimaryMetric() string {
	if r.Snapshot == nil {
		return "—"
	}
	for _, key := range []string{"test_acc", "val_acc", "accuracy", "acc", "test_loss", "loss"} {
		if v, ok := r.Snapshot.Metrics[key]; ok {
			return key + " " + strconv.FormatFloat(v, 'g', 4, 64)
		}
	}
	return fmt.Sprintf("%d metrics", len(r.Snapshot.Metrics))
}

// HardwareLabel returns the worker hardware recorded for a run.
func (r JobRow) HardwareLabel() string {
	if r.Snapshot != nil && r.Snapshot.Hardware != "" {
		return r.Snapshot.Hardware
	}
	if r.Job.Accelerator != "" {
		return r.Job.Accelerator
	}
	return "—"
}

// AdvanceSyncCursor moves the cursor without pretending a full API sync
// succeeded. Webhook deliveries use this so a restart does not refetch cards
// that were already applied.
func (s *Store) AdvanceSyncCursor(ctx context.Context, cursor int64) error {
	_, err := s.W.ExecContext(ctx,
		`UPDATE sync_state SET cursor = MAX(cursor, ?), updated_at = ? WHERE id = 1`, cursor, Now())
	return err
}

// --- notifications (ntfy subscription) -----------------------------------

// Notification is one message received from an external topic.
type Notification struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	Topic      string `json:"topic"`
	Title      string `json:"title"`
	Message    string `json:"message"`
	Tags       string `json:"tags"`
	Priority   int    `json:"priority"`
	ReceivedAt string `json:"received_at"`
	CreatedAt  string `json:"created_at"`
}

// SaveNotification stores a received message. Duplicate ids are ignored, which
// makes an overlapping poll safe.
func (s *Store) SaveNotification(ctx context.Context, n Notification) error {
	if n.ID == "" {
		return errors.New("notification id is required")
	}
	if n.Source == "" {
		n.Source = "ntfy"
	}
	received := n.ReceivedAt
	if received == "" {
		received = Now()
	}
	_, err := s.W.ExecContext(ctx,
		`INSERT OR IGNORE INTO notifications(id,source,topic,title,message,tags,priority,received_at,created_at)
		 VALUES(?,?,?,?,?,?,?,?,?)`,
		n.ID, n.Source, n.Topic, n.Title, n.Message, n.Tags, n.Priority, received, Now())
	return err
}

// ListNotifications returns the most recent messages first.
func (s *Store) ListNotifications(ctx context.Context, limit int) ([]Notification, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.R.QueryContext(ctx,
		`SELECT id,source,topic,title,message,tags,priority,received_at,created_at
		 FROM notifications ORDER BY received_at DESC LIMIT `+strconv.Itoa(limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notification
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Source, &n.Topic, &n.Title, &n.Message, &n.Tags,
			&n.Priority, &n.ReceivedAt, &n.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ClearNotifications removes every stored message.
func (s *Store) ClearNotifications(ctx context.Context) error {
	_, err := s.W.ExecContext(ctx, `DELETE FROM notifications`)
	return err
}

// LastNotificationTime returns the newest received timestamp, used as the ntfy
// poll cursor after a restart.
func (s *Store) LastNotificationTime(ctx context.Context) (string, error) {
	var ts string
	err := s.R.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(received_at),'') FROM notifications`).Scan(&ts)
	if err != nil {
		return "", err
	}
	return ts, nil
}

// JobEvent is one recorded scheduler event for a job card.
type JobEvent struct {
	EventID    string `json:"event_id"`
	Seq        int64  `json:"seq"`
	Type       string `json:"type"`
	ReceivedAt string `json:"received_at"`
}

// ListJobEvents returns the recorded events for one job, oldest first.
func (s *Store) ListJobEvents(ctx context.Context, jobID int64, limit int) ([]JobEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	rows, err := s.R.QueryContext(ctx,
		`SELECT event_id, seq, type, received_at FROM scribbles_events
		 WHERE job_id = ? ORDER BY received_at DESC, seq DESC LIMIT ?`, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobEvent
	for rows.Next() {
		var e JobEvent
		if err := rows.Scan(&e.EventID, &e.Seq, &e.Type, &e.ReceivedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
