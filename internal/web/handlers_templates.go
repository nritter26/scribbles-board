package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"scribbles/internal/store"
)

// TemplatesView is the saved job template payload.
type TemplatesView struct {
	Templates []store.JobTemplate
	AIEnabled bool
}

// handleTemplates lists the saved submit configurations.
func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	templates, _ := s.store.ListJobTemplates(r.Context())
	s.render(w, r, "templates", "Job templates", TemplatesView{
		Templates: templates, AIEnabled: s.cfg.AI(),
	})
}

// templateFromForm builds a template from the save form.
func templateFromForm(r *http.Request) (store.JobTemplate, error) {
	t := store.JobTemplate{
		Name:      strings.TrimSpace(r.PostFormValue("name")),
		Config:    strings.TrimSpace(r.PostFormValue("config")),
		Priority:  formPriority(r),
		Target:    normalizeExecutionTarget(r.PostFormValue("target")),
		UpdatedAt: "",
	}
	if raw := strings.TrimSpace(r.PostFormValue("requirements")); raw != "" {
		if !json.Valid([]byte(raw)) {
			return t, errors.New("requirements must be a JSON object")
		}
		t.Requirements = raw
	}
	return t, nil
}

// handleTemplateSave stores a named configuration. Saving an existing name
// updates it, so the form doubles as an editor.
func (s *Server) handleTemplateSave(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	t, err := templateFromForm(r)
	if err != nil {
		s.errorRedirect(w, r, "/templates", err)
		return
	}
	if t.Config == "" {
		s.errorRedirect(w, r, "/templates", errors.New("config is required"))
		return
	}
	if !json.Valid([]byte(t.Config)) {
		s.errorRedirect(w, r, "/templates", errors.New("config must be a JSON object"))
		return
	}
	if err := s.store.SaveJobTemplate(r.Context(), t); err != nil {
		s.errorRedirect(w, r, "/templates", err)
		return
	}
	s.flashRedirect(w, r, "/templates", "Saved template "+t.Name)
}

// handleTemplateDelete removes a saved template.
func (s *Server) handleTemplateDelete(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	if err := s.store.DeleteJobTemplate(r.Context(), name); err != nil {
		s.errorRedirect(w, r, "/templates", err)
		return
	}
	s.flashRedirect(w, r, "/templates", "Deleted template "+name)
}

// handleTemplateRun submits a job from a saved template. The template decides
// the workload type, config, execution path and scheduling requirements; the
// Board keeps the priority with the tracked card.
func (s *Server) handleTemplateRun(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	name := strings.TrimSpace(r.PathValue("name"))
	t, err := s.store.GetJobTemplate(ctx, name)
	if err != nil {
		s.errorRedirect(w, r, "/templates", err)
		return
	}
	cfg := map[string]any{}
	if err := json.Unmarshal([]byte(t.Config), &cfg); err != nil {
		s.errorRedirect(w, r, "/templates", errors.New("template config is not valid JSON"))
		return
	}
	requirements := map[string]any{}
	if t.Requirements != "" {
		_ = json.Unmarshal([]byte(t.Requirements), &requirements)
	}
	payload := buildSubmitPayload(name, t.Target, cfg, requirements)
	job, err := s.scrib.Submit(ctx, payload)
	if err != nil {
		s.errorRedirect(w, r, "/templates", err)
		return
	}
	if job.ID > 0 {
		if err := s.jobs.Track(ctx, job); err != nil {
			s.logger.Printf("template run: track job #%d: %v", job.ID, err)
		}
		if t.Priority != 0 {
			_ = s.store.SetJobPriority(ctx, job.ID, t.Priority)
		}
	}
	s.flashRedirect(w, r, "/runs", "Submitted "+name+" as job #"+strconv.FormatInt(job.ID, 10))
}
