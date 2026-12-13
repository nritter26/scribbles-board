package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"scribbles/internal/store"
)

// DatasetsView is the dataset registry payload.
type DatasetsView struct {
	Groups     []store.DatasetGroup
	Runs       []store.JobRow
	Total      int
	TotalLabel string
	AIEnabled  bool
}

// handleDatasets renders the dataset registry. Jobs reference a dataset name
// and version; the registry keeps checksums, storage and retention next to it.
func (s *Server) handleDatasets(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	rows, _ := s.store.ListDatasets(ctx)
	runs, _ := s.store.ListJobs(ctx, store.JobFilter{Limit: 100})
	var total int64
	for _, d := range rows {
		total += d.SizeBytes
	}
	size := store.Dataset{SizeBytes: total}
	s.render(w, r, "datasets", "Datasets", DatasetsView{
		Groups: store.GroupDatasets(rows), Runs: runs, Total: len(rows),
		TotalLabel: size.SizeLabel(), AIEnabled: s.cfg.AI(),
	})
}

// datasetFromForm builds a registry row from the create form.
func datasetFromForm(r *http.Request) (store.Dataset, error) {
	d := store.Dataset{
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		Description: strings.TrimSpace(r.PostFormValue("description")),
		Version:     strings.TrimSpace(r.PostFormValue("version")),
		Checksum:    strings.TrimSpace(r.PostFormValue("checksum")),
		StorageURI:  strings.TrimSpace(r.PostFormValue("storage_uri")),
		SchemaName:  strings.TrimSpace(r.PostFormValue("schema_name")),
		Profile:     strings.TrimSpace(r.PostFormValue("profile")),
		Retention:   strings.TrimSpace(r.PostFormValue("retention")),
		MLflowRunID: strings.TrimSpace(r.PostFormValue("mlflow_run_id")),
	}
	if raw := strings.TrimSpace(r.PostFormValue("size_mb")); raw != "" {
		mb, err := strconv.ParseFloat(raw, 64)
		if err != nil || mb < 0 {
			return d, errInvalidSize
		}
		d.SizeBytes = int64(mb * 1024 * 1024)
	}
	d.SourceJobID = formInt64(r, "source_job_id")
	meta, err := store.DatasetMetadata(r.PostFormValue("metadata"))
	if err != nil {
		return d, err
	}
	d.Metadata = meta
	return d, nil
}

type formError string

func (e formError) Error() string { return string(e) }

const errInvalidSize = formError("size must be a positive number of megabytes")

// handleDatasetCreate registers one dataset version.
func (s *Server) handleDatasetCreate(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	target := "/datasets"
	d, err := datasetFromForm(r)
	if err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	saved, err := s.store.CreateDataset(r.Context(), d)
	if err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	s.flashRedirect(w, r, target, "Registered "+saved.Name+" "+saved.Version)
}

// handleDatasetDelete removes one dataset version.
func (s *Server) handleDatasetDelete(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	id, ok := paramInt(r, "id")
	if !ok {
		s.errorRedirect(w, r, "/datasets", errors.New("bad dataset id"))
		return
	}
	if err := s.store.DeleteDataset(r.Context(), id); err != nil {
		s.errorRedirect(w, r, "/datasets", err)
		return
	}
	s.flashRedirect(w, r, "/datasets", "Dataset version removed")
}

// apiDatasets lists or registers dataset versions for other tools.
func (s *Server) apiDatasets(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.AI() {
		apiError(w, http.StatusNotFound, "ai mode is disabled")
		return
	}
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		rows, err := s.store.ListDatasets(ctx)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"datasets": rows})
	case http.MethodPost:
		var in struct {
			Name        string            `json:"name"`
			Description string            `json:"description"`
			Version     string            `json:"version"`
			Checksum    string            `json:"checksum"`
			SizeBytes   int64             `json:"size_bytes"`
			StorageURI  string            `json:"storage_uri"`
			Schema      string            `json:"schema"`
			Profile     string            `json:"profile"`
			Metadata    map[string]string `json:"metadata"`
			Retention   string            `json:"retention"`
			SourceJobID *int64            `json:"source_job_id"`
			MLflowRunID string            `json:"mlflow_run_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		saved, err := s.store.CreateDataset(ctx, store.Dataset{
			Name: in.Name, Description: in.Description, Version: in.Version,
			Checksum: in.Checksum, SizeBytes: in.SizeBytes, StorageURI: in.StorageURI,
			SchemaName: in.Schema, Profile: in.Profile, Metadata: in.Metadata,
			Retention: in.Retention, SourceJobID: in.SourceJobID, MLflowRunID: in.MLflowRunID,
		})
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, saved)
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
