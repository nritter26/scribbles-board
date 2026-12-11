package web

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"scribbles/internal/github"
	"scribbles/internal/store"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONBody(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(dst)
}

func (s *Server) apiProjects(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		projects, err := s.store.ListProjects(ctx, r.URL.Query().Get("archived") == "1")
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"projects": projects})
	case http.MethodPost:
		var req struct {
			Key         string `json:"key"`
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if err := decodeJSON(r, &req); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		p, err := s.store.CreateProject(ctx, req.Key, req.Name, req.Description)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.refreshTitles(ctx)
		writeJSON(w, http.StatusCreated, p)
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) apiProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	p, err := s.store.GetProject(ctx, id)
	if err != nil {
		apiError(w, http.StatusNotFound, "project not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		states, _ := s.store.ListStates(ctx, p.ID)
		writeJSON(w, http.StatusOK, map[string]any{"project": p, "states": states})
	case http.MethodPatch:
		var req struct {
			Name        *string `json:"name"`
			Description *string `json:"description"`
			Archived    *bool   `json:"archived"`
		}
		if err := decodeJSON(r, &req); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		name, desc := p.Name, p.Description
		if req.Name != nil {
			name = *req.Name
		}
		if req.Description != nil {
			desc = *req.Description
		}
		if err := s.store.UpdateProject(ctx, p.ID, name, desc); err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		if req.Archived != nil {
			if err := s.store.SetArchived(ctx, p.ID, *req.Archived); err != nil {
				apiError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		s.refreshTitles(ctx)
		p, _ = s.store.GetProject(ctx, p.ID)
		writeJSON(w, http.StatusOK, p)
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) apiProjectRepo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	p, err := s.store.GetProject(ctx, id)
	if err != nil {
		apiError(w, http.StatusNotFound, "project not found")
		return
	}
	if r.Method == http.MethodDelete {
		if err := s.store.SetProjectRepo(ctx, p.ID, nil, "", ""); err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		p, _ = s.store.GetProject(ctx, p.ID)
		writeJSON(w, http.StatusOK, p)
		return
	}
	var req struct {
		RepoID   *int64 `json:"repo_id"`
		FullName string `json:"full_name"`
		HTMLURL  string `json:"html_url"`
	}
	if err := decodeJSON(r, &req); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.RepoID == nil || *req.RepoID <= 0 || req.FullName == "" {
		apiError(w, http.StatusBadRequest, "repo_id and full_name are required")
		return
	}
	if err := s.store.SetProjectRepo(ctx, p.ID, req.RepoID, req.FullName, req.HTMLURL); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	p, _ = s.store.GetProject(ctx, p.ID)
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) apiProjectItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	p, err := s.store.GetProject(ctx, id)
	if err != nil {
		apiError(w, http.StatusNotFound, "project not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		f := store.ItemFilter{ProjectID: &p.ID}
		q := r.URL.Query()
		if v, err := strconv.ParseInt(q.Get("state_id"), 10, 64); err == nil {
			f.StateID = &v
		}
		if v, err := strconv.ParseInt(q.Get("label_id"), 10, 64); err == nil {
			f.LabelID = &v
		}
		if v, err := strconv.Atoi(q.Get("priority")); err == nil {
			f.Priority = &v
		}
		f.Due = q.Get("due")
		items, err := s.store.ListItems(ctx, f)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			Title    string  `json:"title"`
			Body     string  `json:"body"`
			StateID  *int64  `json:"state_id"`
			Priority int     `json:"priority"`
			DueDate  *string `json:"due_date"`
			ParentID *int64  `json:"parent_id"`
			Labels   []int64 `json:"labels"`
		}
		if err := decodeJSON(r, &req); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		it, err := s.store.CreateItem(ctx, store.ItemInput{
			ProjectID: &p.ID, Title: req.Title, Body: req.Body, StateID: req.StateID,
			Priority: req.Priority, DueDate: req.DueDate, ParentID: req.ParentID,
			LabelIDs: req.Labels,
		})
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.syncLinks(ctx, "item", it.ID, it.Body)
		s.refreshTitles(ctx)
		writeJSON(w, http.StatusCreated, it)
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

type apiItemPatch struct {
	Title    *string  `json:"title"`
	Body     *string  `json:"body"`
	StateID  *int64   `json:"state_id"`
	Priority *int     `json:"priority"`
	DueDate  *string  `json:"due_date"`
	ParentID *int64   `json:"parent_id"`
	Labels   *[]int64 `json:"labels"`
}

func (s *Server) apiItem(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid item id")
		return
	}
	it, err := s.store.GetItem(ctx, id)
	if err != nil || it.DeletedAt != nil {
		apiError(w, http.StatusNotFound, "item not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, it)
	case http.MethodPatch:
		var req apiItemPatch
		if err := decodeJSON(r, &req); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		up := store.ItemUpdate{
			Title: it.Title, Body: it.Body, StateID: it.StateID,
			Priority: it.Priority, DueDate: it.DueDate, ParentID: it.ParentID,
		}
		if req.Title != nil {
			up.Title = *req.Title
		}
		if req.Body != nil {
			up.Body = *req.Body
		}
		if req.StateID != nil {
			up.StateID = req.StateID
		}
		if req.Priority != nil {
			up.Priority = *req.Priority
		}
		if req.DueDate != nil {
			up.DueDate = nil
			if strings.TrimSpace(*req.DueDate) != "" {
				up.DueDate = req.DueDate
			}
		}
		if req.ParentID != nil {
			up.ParentID = req.ParentID
			if *req.ParentID == 0 {
				up.ParentID = nil
			}
		}
		if err := s.store.UpdateItem(ctx, id, up); err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		if req.Labels != nil {
			if err := s.store.SetItemLabels(ctx, id, *req.Labels); err != nil {
				apiError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		s.syncLinks(ctx, "item", id, up.Body)
		s.refreshTitles(ctx)
		it, _ = s.store.GetItem(ctx, id)
		writeJSON(w, http.StatusOK, it)
	case http.MethodDelete:
		if err := s.store.SoftDeleteItem(ctx, id); err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.refreshTitles(ctx)
		w.WriteHeader(http.StatusNoContent)
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) apiItemMove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid item id")
		return
	}
	it, err := s.store.GetItem(ctx, id)
	if err != nil || it.DeletedAt != nil {
		apiError(w, http.StatusNotFound, "item not found")
		return
	}
	if it.Job != nil {
		apiError(w, http.StatusConflict, "job cards follow the scheduler")
		return
	}
	var req struct {
		StateID  int64   `json:"state_id"`
		Position float64 `json:"position"`
	}
	if err := decodeJSON(r, &req); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	st, err := s.store.GetState(ctx, req.StateID)
	if err != nil || it.ProjectID == nil || st.ProjectID != *it.ProjectID {
		apiError(w, http.StatusBadRequest, "state does not belong to the item's project")
		return
	}
	if req.Position == 0 {
		req.Position = 1000
	}
	if err := s.store.MoveItem(ctx, id, req.StateID, req.Position); err != nil {
		apiError(w, http.StatusInternalServerError, err.Error())
		return
	}
	it, _ = s.store.GetItem(ctx, id)
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) apiDocs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		var projectID *int64
		if v := r.URL.Query().Get("project_id"); v != "" {
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				projectID = &n
			}
		}
		includeGlobal := r.URL.Query().Get("global") != "0"
		docs, err := s.store.ListDocs(ctx, projectID, includeGlobal)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"docs": docs})
	case http.MethodPost:
		var req struct {
			ProjectID *int64 `json:"project_id"`
			ParentID  *int64 `json:"parent_id"`
			Title     string `json:"title"`
			Body      string `json:"body"`
			Pinned    bool   `json:"pinned"`
		}
		if err := decodeJSON(r, &req); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		d, err := s.store.CreateDoc(ctx, store.DocInput{
			ProjectID: req.ProjectID, ParentID: req.ParentID, Title: req.Title,
			Body: req.Body, Pinned: req.Pinned,
		})
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.syncLinks(ctx, "doc", d.ID, d.Body)
		s.refreshTitles(ctx)
		writeJSON(w, http.StatusCreated, d)
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) apiDoc(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid doc id")
		return
	}
	d, err := s.store.GetDoc(ctx, id)
	if err != nil || d.DeletedAt != nil {
		apiError(w, http.StatusNotFound, "doc not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, d)
	case http.MethodPatch:
		var req struct {
			Title    *string `json:"title"`
			Body     *string `json:"body"`
			ParentID *int64  `json:"parent_id"`
			Pinned   *bool   `json:"pinned"`
		}
		if err := decodeJSON(r, &req); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		title, body, parent, pinned := d.Title, d.Body, d.ParentID, d.Pinned
		if req.Title != nil {
			title = *req.Title
		}
		if req.Body != nil {
			body = *req.Body
		}
		if req.ParentID != nil {
			parent = req.ParentID
			if *req.ParentID == 0 {
				parent = nil
			}
		}
		if req.Pinned != nil {
			pinned = *req.Pinned
		}
		if err := s.store.UpdateDoc(ctx, id, title, body, parent, pinned); err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.syncLinks(ctx, "doc", id, body)
		s.refreshTitles(ctx)
		d, _ = s.store.GetDoc(ctx, id)
		writeJSON(w, http.StatusOK, d)
	case http.MethodDelete:
		if err := s.store.SoftDeleteDoc(ctx, id); err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.refreshTitles(ctx)
		w.WriteHeader(http.StatusNoContent)
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// apiProjectGitHub returns the cached GitHub snapshot for a linked project.
// Add ?refresh=1 to bypass the cache.
func (s *Server) apiProjectGitHub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, ok := paramInt(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid project id")
		return
	}
	p, err := s.store.GetProject(r.Context(), id)
	if err != nil {
		apiError(w, http.StatusNotFound, "project not found")
		return
	}
	if p.GitHubFullName == "" {
		apiError(w, http.StatusConflict, "project has no linked GitHub repository")
		return
	}
	s.writeGitHubActivity(w, r, p.GitHubFullName)
}

// apiGitHubRepo returns the snapshot for any owner/repo, linked or not.
func (s *Server) apiGitHubRepo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	fullName := s.params(r, "owner") + "/" + s.params(r, "repo")
	s.writeGitHubActivity(w, r, fullName)
}

func (s *Server) writeGitHubActivity(w http.ResponseWriter, r *http.Request, fullName string) {
	ctx := r.Context()
	var (
		act *github.Activity
		err error
	)
	if r.URL.Query().Get("refresh") == "1" {
		act, err = s.gh.RefreshActivity(ctx, fullName)
	} else {
		act, err = s.gh.Activity(ctx, fullName)
	}
	if err != nil {
		status := http.StatusBadGateway
		if !s.gh.Configured() {
			status = http.StatusServiceUnavailable
		}
		apiError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, act)
}

func (s *Server) apiGitHubRepos(w http.ResponseWriter, r *http.Request) {
	repos, err := s.gh.Repos(r.Context())
	if err != nil {
		status := http.StatusBadGateway
		if !s.gh.Configured() {
			status = http.StatusServiceUnavailable
		}
		apiError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repos": repos})
}

func (s *Server) apiCapture(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Title     string `json:"title"`
		Body      string `json:"body"`
		ProjectID *int64 `json:"project_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		apiError(w, http.StatusBadRequest, "title is required")
		return
	}
	it, err := s.store.CreateItem(ctx, store.ItemInput{
		ProjectID: req.ProjectID, Title: req.Title, Body: req.Body,
	})
	if err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.syncLinks(ctx, "item", it.ID, it.Body)
	s.refreshTitles(ctx)
	writeJSON(w, http.StatusCreated, it)
}
