package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Dataset is one versioned dataset in the registry. Training outputs stay in
// the model registry; a dataset row describes an input used by jobs.
type Dataset struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Version     string            `json:"version"`
	Checksum    string            `json:"checksum"`
	SizeBytes   int64             `json:"size_bytes"`
	StorageURI  string            `json:"storage_uri"`
	SchemaName  string            `json:"schema_name"`
	Profile     string            `json:"profile"`
	Metadata    map[string]string `json:"metadata"`
	Retention   string            `json:"retention"`
	SourceJobID *int64            `json:"source_job_id,omitempty"`
	MLflowRunID string            `json:"mlflow_run_id"`
	CreatedAt   string            `json:"created_at"`
	UpdatedAt   string            `json:"updated_at"`
}

// SizeLabel formats the stored byte count for the datasets table.
func (d Dataset) SizeLabel() string {
	const unit = 1024
	if d.SizeBytes <= 0 {
		return "—"
	}
	value := float64(d.SizeBytes)
	for _, suffix := range []string{"B", "KB", "MB", "GB", "TB"} {
		if value < unit {
			if suffix == "B" {
				return fmt.Sprintf("%.0f %s", value, suffix)
			}
			return fmt.Sprintf("%.1f %s", value, suffix)
		}
		value /= unit
	}
	return fmt.Sprintf("%.1f PB", value)
}

// DatasetGroup collects the versions of one dataset for the page.
type DatasetGroup struct {
	Name     string    `json:"name"`
	Versions []Dataset `json:"versions"`
}

// GroupDatasets groups versions by name, keeping the newest version first.
func GroupDatasets(rows []Dataset) []DatasetGroup {
	byName := map[string][]Dataset{}
	order := []string{}
	for _, d := range rows {
		if _, ok := byName[d.Name]; !ok {
			order = append(order, d.Name)
		}
		byName[d.Name] = append(byName[d.Name], d)
	}
	sort.Strings(order)
	out := make([]DatasetGroup, 0, len(order))
	for _, name := range order {
		versions := byName[name]
		sort.SliceStable(versions, func(i, j int) bool {
			if versions[i].Version == versions[j].Version {
				return versions[i].ID > versions[j].ID
			}
			return versions[i].Version > versions[j].Version
		})
		out = append(out, DatasetGroup{Name: name, Versions: versions})
	}
	return out
}

// parseDatasetMetadata accepts a JSON object of string values. Plain
// key=value lines are accepted too, which keeps the form forgiving.
func parseDatasetMetadata(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return map[string]string{}, nil
	}
	if strings.HasPrefix(raw, "{") {
		out := map[string]string{}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, errors.New("metadata must be a JSON object of strings")
		}
		return out, nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, errors.New("metadata lines must look like key=value")
		}
		out[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return out, nil
}

// CreateDataset registers a dataset version. The name/version pair is unique;
// saving the same pair updates the row.
func (s *Store) CreateDataset(ctx context.Context, d Dataset) (Dataset, error) {
	d.Name = strings.TrimSpace(d.Name)
	d.Version = strings.TrimSpace(d.Version)
	if d.Name == "" {
		return d, errors.New("dataset name is required")
	}
	if d.Version == "" {
		d.Version = "v1"
	}
	checksum := strings.ToLower(strings.TrimSpace(d.Checksum))
	if checksum != "" && len(checksum) != 64 {
		return d, errors.New("checksum must be a sha256 hex digest")
	}
	if d.Metadata == nil {
		d.Metadata = map[string]string{}
	}
	meta, err := json.Marshal(d.Metadata)
	if err != nil {
		return d, err
	}
	now := Now()
	res, err := s.W.ExecContext(ctx,
		`INSERT INTO datasets(name,description,version,checksum,size_bytes,storage_uri,schema_name,
		   profile,metadata,retention,source_job_id,mlflow_run_id,created_at,updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(name,version) DO UPDATE SET description = excluded.description,
		   checksum = excluded.checksum, size_bytes = excluded.size_bytes,
		   storage_uri = excluded.storage_uri, schema_name = excluded.schema_name,
		   profile = excluded.profile, metadata = excluded.metadata,
		   retention = excluded.retention, source_job_id = excluded.source_job_id,
		   mlflow_run_id = excluded.mlflow_run_id, updated_at = excluded.updated_at`,
		d.Name, d.Description, d.Version, checksum, d.SizeBytes, d.StorageURI,
		d.SchemaName, d.Profile, string(meta), d.Retention, int64Arg(d.SourceJobID),
		d.MLflowRunID, now, now)
	if err != nil {
		return d, err
	}
	id, _ := res.LastInsertId()
	if id == 0 {
		_ = s.R.QueryRowContext(ctx, `SELECT id FROM datasets WHERE name = ? AND version = ?`,
			d.Name, d.Version).Scan(&id)
	}
	return s.GetDataset(ctx, id)
}

// GetDataset loads one dataset version.
func (s *Store) GetDataset(ctx context.Context, id int64) (Dataset, error) {
	var d Dataset
	var src sql.NullInt64
	var meta string
	err := s.R.QueryRowContext(ctx,
		`SELECT id,name,description,version,checksum,size_bytes,storage_uri,schema_name,profile,
		   metadata,retention,source_job_id,mlflow_run_id,created_at,updated_at
		 FROM datasets WHERE id = ?`, id).
		Scan(&d.ID, &d.Name, &d.Description, &d.Version, &d.Checksum, &d.SizeBytes,
			&d.StorageURI, &d.SchemaName, &d.Profile, &meta, &d.Retention, &src,
			&d.MLflowRunID, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	if src.Valid {
		d.SourceJobID = &src.Int64
	}
	d.Metadata = map[string]string{}
	_ = json.Unmarshal([]byte(meta), &d.Metadata)
	return d, nil
}

// ListDatasets returns every registered dataset version, newest first.
func (s *Store) ListDatasets(ctx context.Context) ([]Dataset, error) {
	rows, err := s.R.QueryContext(ctx,
		`SELECT id,name,description,version,checksum,size_bytes,storage_uri,schema_name,profile,
		   metadata,retention,source_job_id,mlflow_run_id,created_at,updated_at
		 FROM datasets ORDER BY name, created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Dataset
	for rows.Next() {
		var d Dataset
		var src sql.NullInt64
		var meta string
		if err := rows.Scan(&d.ID, &d.Name, &d.Description, &d.Version, &d.Checksum,
			&d.SizeBytes, &d.StorageURI, &d.SchemaName, &d.Profile, &meta, &d.Retention,
			&src, &d.MLflowRunID, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		if src.Valid {
			d.SourceJobID = &src.Int64
		}
		d.Metadata = map[string]string{}
		_ = json.Unmarshal([]byte(meta), &d.Metadata)
		out = append(out, d)
	}
	return out, rows.Err()
}

// DeleteDataset removes one version. Versions are deleted individually so a
// bad upload never removes the whole dataset.
func (s *Store) DeleteDataset(ctx context.Context, id int64) error {
	res, err := s.W.ExecContext(ctx, `DELETE FROM datasets WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DatasetMetadata parses the form field. It is exported for the handler tests.
func DatasetMetadata(raw string) (map[string]string, error) { return parseDatasetMetadata(raw) }
