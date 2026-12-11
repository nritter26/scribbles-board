package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"scribbles/internal/scribbles"
	"scribbles/internal/store"
)

// apiLabels lists and creates labels.
func (s *Server) apiLabels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		labels, err := s.store.ListLabels(ctx)
		if err != nil {
			apiError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if labels == nil {
			labels = []store.Label{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"labels": labels})
	case http.MethodPost:
		var req struct {
			Name  string `json:"name"`
			Color string `json:"color"`
		}
		if err := decodeJSON(r, &req); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		label, err := s.store.CreateLabel(ctx, req.Name, req.Color)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, label)
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// apiLabel updates or deletes one label.
func (s *Server) apiLabel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		apiError(w, http.StatusBadRequest, "invalid label id")
		return
	}
	switch r.Method {
	case http.MethodPatch, http.MethodPut:
		var req struct {
			Name  string `json:"name"`
			Color string `json:"color"`
		}
		if err := decodeJSON(r, &req); err != nil {
			apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		label, err := s.store.UpdateLabel(ctx, id, req.Name, req.Color)
		if err != nil {
			apiError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, label)
	case http.MethodDelete:
		if err := s.store.DeleteLabel(ctx, id); err != nil {
			apiError(w, http.StatusNotFound, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
	default:
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// apiOperationRoutes exposes the Scribbles API catalog so scripts can discover
// which routes the board knows how to fire.
func (s *Server) apiOperationRoutes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	routes := scribbles.Routes()
	writeJSON(w, http.StatusOK, map[string]any{
		"base_url": s.cfg.ScribblesAPIURL,
		"groups":   scribbles.RouteGroups,
		"routes":   routes,
	})
}

// apiOperationRequest fires one Scribbles API route. The path must be a
// relative API path, so the endpoint cannot be used as a general proxy.
func (s *Server) apiOperationRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.cfg.AI() {
		apiError(w, http.StatusServiceUnavailable, "AI mode is disabled")
		return
	}
	var req struct {
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Body   json.RawMessage `json:"body"`
	}
	if err := decodeJSON(r, &req); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if !allowedMethod(method) {
		apiError(w, http.StatusBadRequest, "unsupported method")
		return
	}
	path := strings.TrimSpace(req.Path)
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "://") || strings.HasPrefix(path, "//") {
		apiError(w, http.StatusBadRequest, "path must be a relative API path such as /jobs")
		return
	}
	var body []byte
	if len(req.Body) > 0 && string(req.Body) != "null" {
		if !json.Valid(req.Body) {
			apiError(w, http.StatusBadRequest, "body is not valid JSON")
			return
		}
		body = req.Body
	}
	if method == http.MethodGet {
		body = nil
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	started := time.Now()
	resp, err := s.scrib.Do(ctx, method, path, body)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"method": method, "path": path, "error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"method":       method,
		"path":         path,
		"status":       resp.Status,
		"ok":           resp.Status >= 200 && resp.Status < 300,
		"content_type": resp.ContentType,
		"body":         prettyBody(resp.Body, resp.ContentType),
		"duration_ms":  time.Since(started).Milliseconds(),
	})
}

// apiProjectBranding updates the presentation of a project.
func (s *Server) apiProjectBranding(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch && r.Method != http.MethodPut {
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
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
	var req struct {
		Name        *string              `json:"name"`
		Description *string              `json:"description"`
		Icon        *string              `json:"icon"`
		Color       *string              `json:"color"`
		BannerURL   *string              `json:"banner_url"`
		Links       *[]store.ProjectLink `json:"links"`
	}
	if err := decodeJSON(r, &req); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	b := store.ProjectBranding{
		Name: p.Name, Description: p.Description, Icon: p.Icon,
		Color: p.Color, BannerURL: p.BannerURL, Links: p.Links,
	}
	if req.Name != nil {
		b.Name = *req.Name
	}
	if req.Description != nil {
		b.Description = *req.Description
	}
	if req.Icon != nil {
		b.Icon = *req.Icon
	}
	if req.Color != nil {
		b.Color = *req.Color
	}
	if req.BannerURL != nil {
		b.BannerURL = *req.BannerURL
	}
	if req.Links != nil {
		b.Links = *req.Links
	}
	if err := s.store.SetProjectBranding(ctx, p.ID, b); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.refreshTitles(ctx)
	p, _ = s.store.GetProject(ctx, p.ID)
	writeJSON(w, http.StatusOK, p)
}

// apiProjectsReorder stores a manual dashboard order.
func (s *Server) apiProjectsReorder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if err := s.store.SetProjectPositions(r.Context(), req.IDs); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"order": req.IDs})
}
