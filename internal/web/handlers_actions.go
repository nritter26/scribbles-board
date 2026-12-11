package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"scribbles/internal/auth"
	"scribbles/internal/store"
)

func formInt64(r *http.Request, key string) *int64 {
	v := strings.TrimSpace(r.PostFormValue(key))
	if v == "" || v == "0" {
		return nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func formInt(r *http.Request, key string, def int) int {
	v := strings.TrimSpace(r.PostFormValue(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func formStringPtr(r *http.Request, key string) *string {
	v := strings.TrimSpace(r.PostFormValue(key))
	if v == "" {
		return nil
	}
	return &v
}

func formLabels(r *http.Request) []int64 {
	var out []int64
	for _, v := range r.PostForm["label_ids"] {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func isChecked(r *http.Request, key string) bool {
	v := strings.ToLower(r.PostFormValue(key))
	return v == "1" || v == "on" || v == "true"
}

// --- projects -------------------------------------------------------------

func (s *Server) handleProjectCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/", err)
		return
	}
	p, err := s.store.CreateProject(r.Context(), r.PostFormValue("key"), r.PostFormValue("name"), r.PostFormValue("description"))
	if err != nil {
		s.errorRedirect(w, r, "/", err)
		return
	}
	s.refreshTitles(r.Context())
	s.flashRedirect(w, r, "/projects/"+p.Key, "Project created")
}

func (s *Server) handleProjectUpdate(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProjectByKey(r.Context(), s.params(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/projects/"+p.Key+"/settings", err)
		return
	}
	branding := store.ProjectBranding{
		Name:        r.PostFormValue("name"),
		Description: r.PostFormValue("description"),
		Icon:        r.PostFormValue("icon"),
		Color:       r.PostFormValue("color"),
		BannerURL:   r.PostFormValue("banner_url"),
		Links:       parseProjectLinksText(r.PostFormValue("links")),
	}
	if err := s.store.SetProjectBranding(r.Context(), p.ID, branding); err != nil {
		s.errorRedirect(w, r, "/projects/"+p.Key+"/settings", err)
		return
	}
	err = s.store.SetArchived(r.Context(), p.ID, isChecked(r, "archived"))
	s.refreshTitles(r.Context())
	if err != nil {
		s.errorRedirect(w, r, "/projects/"+p.Key+"/settings", err)
		return
	}
	s.flashRedirect(w, r, "/projects/"+p.Key+"/settings", "Project updated")
}

// parseProjectLinksText reads one link per line. "Label | https://url" sets a
// label; a bare URL uses the URL as its label. Blank lines are skipped and bad
// URLs are dropped here as well as in the store.
func parseProjectLinksText(raw string) []store.ProjectLink {
	var out []store.ProjectLink
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		link := store.ProjectLink{}
		if i := strings.Index(line, "|"); i >= 0 {
			link.Label = strings.TrimSpace(line[:i])
			link.URL = strings.TrimSpace(line[i+1:])
		} else {
			link.URL = line
		}
		if link.URL == "" {
			continue
		}
		out = append(out, link)
	}
	return out
}

func (s *Server) handleProjectArchive(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProjectByKey(r.Context(), s.params(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.store.SetArchived(r.Context(), p.ID, !p.Archived); err != nil {
		s.errorRedirect(w, r, refererOr(r, "/projects/"+p.Key), err)
		return
	}
	s.refreshTitles(r.Context())
	s.flashRedirect(w, r, "/projects/"+p.Key, map[bool]string{true: "Project restored", false: "Project archived"}[p.Archived])
}

func (s *Server) handleProjectRepo(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProjectByKey(r.Context(), s.params(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	raw := r.PostFormValue("repo")
	if raw == "" {
		s.errorRedirect(w, r, "/projects/"+p.Key+"/settings", fmt.Errorf("choose a repository"))
		return
	}
	parts := strings.SplitN(raw, "|", 3)
	if len(parts) != 3 {
		s.errorRedirect(w, r, "/projects/"+p.Key+"/settings", fmt.Errorf("invalid repository selection"))
		return
	}
	repoID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || repoID <= 0 || parts[1] == "" {
		s.errorRedirect(w, r, "/projects/"+p.Key+"/settings", fmt.Errorf("invalid repository selection"))
		return
	}
	if err := s.store.SetProjectRepo(r.Context(), p.ID, &repoID, parts[1], parts[2]); err != nil {
		s.errorRedirect(w, r, "/projects/"+p.Key+"/settings", err)
		return
	}
	s.refreshTitles(r.Context())
	s.flashRedirect(w, r, "/projects/"+p.Key+"/settings", "Repository linked")
}

func (s *Server) handleProjectRepoClear(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProjectByKey(r.Context(), s.params(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.store.SetProjectRepo(r.Context(), p.ID, nil, "", ""); err != nil {
		s.errorRedirect(w, r, "/projects/"+p.Key+"/settings", err)
		return
	}
	s.flashRedirect(w, r, "/projects/"+p.Key+"/settings", "Repository unlinked")
}

func (s *Server) handleGitHubRefresh(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProjectByKey(r.Context(), s.params(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// The same button lives on the board and in settings; only allow the two
	// known project pages as a destination.
	back := "/projects/" + p.Key + "/settings"
	if v := r.PostFormValue("return_to"); v == "/projects/"+p.Key {
		back = v
	}
	if _, err := s.gh.Refresh(r.Context()); err != nil {
		s.errorRedirect(w, r, back, err)
		return
	}
	if p.GitHubFullName != "" {
		if _, err := s.gh.RefreshActivity(r.Context(), p.GitHubFullName); err != nil {
			s.errorRedirect(w, r, back, err)
			return
		}
	}
	s.flashRedirect(w, r, back, "GitHub data refreshed")
}

// --- items ----------------------------------------------------------------

func (s *Server) handleItemCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/inbox", err)
		return
	}
	projectID := formInt64(r, "project_id")
	stateID := formInt64(r, "state_id")
	parentID := formInt64(r, "parent_id")
	in := store.ItemInput{
		ProjectID: projectID,
		Title:     r.PostFormValue("title"),
		Body:      r.PostFormValue("body"),
		StateID:   stateID,
		Priority:  formInt(r, "priority", 0),
		DueDate:   formStringPtr(r, "due_date"),
		ParentID:  parentID,
		LabelIDs:  formLabels(r),
	}
	it, err := s.store.CreateItem(ctx, in)
	if err != nil {
		target := refererOr(r, "/inbox")
		s.errorRedirect(w, r, target, err)
		return
	}
	s.syncLinks(ctx, "item", it.ID, it.Body)
	s.refreshTitles(ctx)
	back := r.PostFormValue("return_to")
	if back == "" {
		back = "/items/" + strconv.FormatInt(it.ID, 10)
	}
	s.flashRedirect(w, r, back, it.Key()+" created")
}

func (s *Server) handleItemUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	cur, err := s.store.GetItem(ctx, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
		return
	}
	up := store.ItemUpdate{
		Title:    r.PostFormValue("title"),
		Body:     r.PostFormValue("body"),
		StateID:  formInt64(r, "state_id"),
		Priority: formInt(r, "priority", 0),
		DueDate:  formStringPtr(r, "due_date"),
		ParentID: formInt64(r, "parent_id"),
	}
	if cur.ProjectID == nil {
		up.StateID = nil
	}
	if cur.Job != nil {
		// Scheduler-owned cards keep their column; title and body stay editable.
		up.StateID = cur.StateID
	}
	if err := s.store.UpdateItem(ctx, id, up); err != nil {
		s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
		return
	}
	if err := s.store.SetItemLabels(ctx, id, formLabels(r)); err != nil {
		s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
		return
	}
	s.syncLinks(ctx, "item", id, up.Body)
	s.refreshTitles(ctx)
	s.flashRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), "Saved")
}

func (s *Server) handleItemDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	it, err := s.store.GetItem(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.store.SoftDeleteItem(r.Context(), id); err != nil {
		s.errorRedirect(w, r, refererOr(r, "/inbox"), err)
		return
	}
	s.refreshTitles(r.Context())
	back := r.PostFormValue("return_to")
	if back == "" {
		back = "/inbox"
		if it.ProjectID != nil {
			back = "/projects/" + it.ProjectKey
		}
	}
	s.flashRedirect(w, r, back, it.Key()+" moved to trash")
}

func (s *Server) handleItemComplete(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	it, err := s.store.GetItem(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if it.Job != nil {
		s.errorRedirect(w, r, refererOr(r, "/inbox"),
			errors.New("job cards follow the scheduler; use Retry or Cancel"))
		return
	}
	changed, err := s.store.CompleteItem(r.Context(), id)
	if err != nil {
		s.errorRedirect(w, r, refererOr(r, "/inbox"), err)
		return
	}
	s.refreshTitles(r.Context())
	msg := it.Key() + " already completed"
	if changed {
		msg = it.Key() + " completed"
	}
	s.flashRedirect(w, r, refererOr(r, "/inbox"), msg)
}

// handleItemMove accepts JSON {"state_id":N,"position":F} from Sortable.js.
func (s *Server) handleItemMove(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid item id"})
		return
	}
	var req struct {
		StateID  int64   `json:"state_id"`
		Position float64 `json:"position"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		req.StateID, _ = strconv.ParseInt(r.PostFormValue("state_id"), 10, 64)
		req.Position, _ = strconv.ParseFloat(r.PostFormValue("position"), 64)
	}
	if req.StateID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "state_id is required"})
		return
	}
	it, err := s.store.GetItem(r.Context(), id)
	if err != nil || it.DeletedAt != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "item not found"})
		return
	}
	if it.Job != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "job cards follow the scheduler"})
		return
	}
	st, err := s.store.GetState(r.Context(), req.StateID)
	if err != nil || it.ProjectID == nil || st.ProjectID != *it.ProjectID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "state does not belong to this project"})
		return
	}
	if req.Position == 0 {
		req.Position = 1000
	}
	if err := s.store.MoveItem(r.Context(), id, req.StateID, req.Position); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state_id": req.StateID, "position": req.Position})
}

func (s *Server) handleCommentCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := s.store.GetItem(r.Context(), id); err != nil {
		http.NotFound(w, r)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	if body != "" {
		if _, err := s.store.AddComment(r.Context(), id, body); err != nil {
			s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
			return
		}
	}
	http.Redirect(w, r, "/items/"+strconv.FormatInt(id, 10)+"#comments", http.StatusSeeOther)
}

func (s *Server) handleCommentDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	cid, ok := paramInt(r, "cid")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.store.DeleteComment(r.Context(), id, cid); err != nil {
		s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
		return
	}
	http.Redirect(w, r, "/items/"+strconv.FormatInt(id, 10)+"#comments", http.StatusSeeOther)
}

func (s *Server) handleItemLabels(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
		return
	}
	if err := s.store.SetItemLabels(r.Context(), id, formLabels(r)); err != nil {
		s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
		return
	}
	s.flashRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), "Labels updated")
}

// --- docs -----------------------------------------------------------------

func (s *Server) handleDocCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/docs/new", err)
		return
	}
	d, err := s.store.CreateDoc(ctx, store.DocInput{
		ProjectID: formInt64(r, "project_id"),
		ParentID:  formInt64(r, "parent_id"),
		Title:     r.PostFormValue("title"),
		Body:      r.PostFormValue("body"),
		Pinned:    isChecked(r, "pinned"),
	})
	if err != nil {
		s.errorRedirect(w, r, "/docs/new", err)
		return
	}
	s.syncLinks(ctx, "doc", d.ID, d.Body)
	s.refreshTitles(ctx)
	s.flashRedirect(w, r, "/docs/"+strconv.FormatInt(d.ID, 10), "Doc created")
}

func (s *Server) handleDocUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.store.GetDoc(ctx, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/docs/"+strconv.FormatInt(id, 10)+"/edit", err)
		return
	}
	title := r.PostFormValue("title")
	body := r.PostFormValue("body")
	parentID := formInt64(r, "parent_id")
	pinned := isChecked(r, "pinned")
	if _, ok := r.PostForm["pinned"]; !ok {
		pinned = d.Pinned
	}
	if _, ok := r.PostForm["parent_id"]; !ok {
		parentID = d.ParentID
	}
	if err := s.store.UpdateDoc(ctx, id, title, body, parentID, pinned); err != nil {
		s.errorRedirect(w, r, "/docs/"+strconv.FormatInt(id, 10)+"/edit", err)
		return
	}
	s.syncLinks(ctx, "doc", id, body)
	s.refreshTitles(ctx)
	s.flashRedirect(w, r, "/docs/"+strconv.FormatInt(id, 10), "Doc saved")
}

func (s *Server) handleDocDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.store.SoftDeleteDoc(r.Context(), id); err != nil {
		s.errorRedirect(w, r, "/docs/"+strconv.FormatInt(id, 10), err)
		return
	}
	s.refreshTitles(r.Context())
	s.flashRedirect(w, r, "/docs", "Doc moved to trash")
}

func (s *Server) handleDocPin(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.store.GetDoc(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := s.store.SetDocPinned(r.Context(), id, !d.Pinned); err != nil {
		s.errorRedirect(w, r, "/docs/"+strconv.FormatInt(id, 10), err)
		return
	}
	s.flashRedirect(w, r, "/docs/"+strconv.FormatInt(id, 10), map[bool]string{true: "Doc unpinned", false: "Doc pinned"}[d.Pinned])
}

// --- attachments ----------------------------------------------------------

var allowedUploads = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
	".pdf":  "application/pdf",
}

func (s *Server) handleAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	max := s.cfg.MaxUploadBytes()
	r.Body = http.MaxBytesReader(w, r.Body, max+1024*1024)
	if err := r.ParseMultipartForm(max); err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file is larger than the configured limit"})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file field"})
		return
	}
	defer file.Close()
	if header.Size > max {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("file exceeds %d MB", s.cfg.MaxUploadMB)})
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read upload"})
		return
	}
	if int64(len(data)) > max {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": fmt.Sprintf("file exceeds %d MB", s.cfg.MaxUploadMB)})
		return
	}
	if len(data) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty file"})
		return
	}
	ext := strings.ToLower(filepath.Ext(header.Filename))
	mimeType, ok := allowedUploads[ext]
	if !ok {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported file type; allowed: png, jpeg, gif, webp, svg, pdf"})
		return
	}
	sniff := http.DetectContentType(data[:min(512, len(data))])
	if !sniffMatches(ext, sniff, data) {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "file content does not match its extension"})
		return
	}
	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])
	if existing, err := s.store.GetAttachmentBySHA(r.Context(), shaHex); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": existing.ID, "url": "/files/" + existing.ID,
			"filename": existing.Filename, "deduplicated": true,
		})
		return
	}
	id := uuid.NewString()
	key := "attachments/" + shaHex + ext
	if err := s.storage.Put(r.Context(), key, data, mimeType); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "could not store file: " + err.Error()})
		return
	}
	name := filepath.Base(header.Filename)
	att := store.Attachment{
		ID: id, Filename: name, Mime: mimeType, Size: int64(len(data)),
		SHA256: shaHex, S3Key: key, CreatedAt: store.Now(),
	}
	if err := s.store.CreateAttachment(r.Context(), att); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": id, "url": "/files/" + id, "filename": name,
		"markdown": "![" + name + "](/files/" + id + ")", "deduplicated": false,
	})
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func sniffMatches(ext, sniff string, data []byte) bool {
	switch ext {
	case ".png":
		return strings.HasPrefix(sniff, "image/png")
	case ".jpg", ".jpeg":
		return strings.HasPrefix(sniff, "image/jpeg")
	case ".gif":
		return strings.HasPrefix(sniff, "image/gif")
	case ".webp":
		return strings.HasPrefix(sniff, "image/webp")
	case ".pdf":
		return strings.HasPrefix(sniff, "application/pdf")
	case ".svg":
		lower := strings.ToLower(string(data[:min(len(data), 4096)]))
		return strings.Contains(lower, "<svg")
	}
	return false
}

func (s *Server) handleFileGet(w http.ResponseWriter, r *http.Request) {
	id := s.params(r, "id")
	att, err := s.store.GetAttachment(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := s.storage.Open(r.Context(), att.S3Key)
	if err != nil {
		http.Error(w, "attachment unavailable", http.StatusBadGateway)
		return
	}
	defer data.Close()
	h := w.Header()
	h.Set("Content-Type", att.Mime)
	h.Set("Content-Length", strconv.FormatInt(att.Size, 10))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	disposition := "inline"
	if att.Mime == "image/svg+xml" || att.Mime == "application/pdf" {
		disposition = "attachment"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": att.Filename}))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, data)
	}
}

// --- trash ----------------------------------------------------------------

func (s *Server) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	kind := s.params(r, "kind")
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	var err error
	switch kind {
	case "item":
		err = s.store.RestoreItem(r.Context(), id)
	case "doc":
		err = s.store.RestoreDoc(r.Context(), id)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.errorRedirect(w, r, "/trash", err)
		return
	}
	s.refreshTitles(r.Context())
	s.flashRedirect(w, r, "/trash", "Restored")
}

func (s *Server) handleTrashPurge(w http.ResponseWriter, r *http.Request) {
	kind := s.params(r, "kind")
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	var err error
	switch kind {
	case "item":
		err = s.store.PurgeItem(r.Context(), id)
	case "doc":
		err = s.store.PurgeDoc(r.Context(), id)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.errorRedirect(w, r, "/trash", err)
		return
	}
	s.refreshTitles(r.Context())
	s.flashRedirect(w, r, "/trash", "Permanently deleted")
}

// handleLabelCreate creates (or recolors) a label.
func (s *Server) handleLabelCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	name := r.PostFormValue("name")
	color := r.PostFormValue("color")
	if color == "" {
		color = "#E5374B"
	}
	if _, err := s.store.CreateLabel(r.Context(), name, color); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	s.flashRedirect(w, r, "/settings", "Label saved")
}

// handlePreview renders a markdown body for the live editor preview.
func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	body := r.PostFormValue("body")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(s.renderMarkdown(r.Context(), body)))
}

// --- theme ----------------------------------------------------------------

func (s *Server) handleThemeSave(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := strings.TrimSpace(r.PostFormValue("theme"))
	if name == "custom" {
		colors := ThemeColors{
			BG: r.PostFormValue("bg"), Surface: r.PostFormValue("surface"),
			Surface2: r.PostFormValue("surface2"), Border: r.PostFormValue("border"),
			Text: r.PostFormValue("text"), Muted: r.PostFormValue("muted"),
			Accent: r.PostFormValue("accent"), Accent2: r.PostFormValue("accent2"),
			Sidebar: r.PostFormValue("sidebar"),
		}
		for field, v := range map[string]string{
			"background": colors.BG, "surface": colors.Surface, "surface 2": colors.Surface2,
			"border": colors.Border, "text": colors.Text, "muted": colors.Muted,
			"accent": colors.Accent, "accent 2": colors.Accent2, "sidebar": colors.Sidebar,
		} {
			if !hexRE.MatchString(v) {
				s.errorRedirect(w, r, "/settings", fmt.Errorf("%s must be a #RRGGBB color", field))
				return
			}
		}
		raw, _ := json.Marshal(colors)
		if err := s.store.SetSetting(ctx, "theme_custom", string(raw)); err != nil {
			s.errorRedirect(w, r, "/settings", err)
			return
		}
	} else {
		if _, ok := presetVars[name]; !ok {
			s.errorRedirect(w, r, "/settings", fmt.Errorf("unknown theme"))
			return
		}
	}
	if err := s.store.SetSetting(ctx, "theme", name); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	s.flashRedirect(w, r, "/settings", "Theme applied")
}

func (s *Server) handleThemeReset(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := s.store.SetSetting(ctx, "theme", "midnight"); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	_ = s.store.SetSetting(ctx, "theme_custom", "")
	s.flashRedirect(w, r, "/settings", "Theme reset to Midnight")
}

// --- capture --------------------------------------------------------------

func (s *Server) handleCapture(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/inbox", err)
		return
	}
	title := strings.TrimSpace(r.PostFormValue("title"))
	if title == "" {
		s.errorRedirect(w, r, refererOr(r, "/inbox"), fmt.Errorf("title is required"))
		return
	}
	it, err := s.store.CreateItem(ctx, store.ItemInput{Title: title, Body: r.PostFormValue("body")})
	if err != nil {
		s.errorRedirect(w, r, refererOr(r, "/inbox"), err)
		return
	}
	s.syncLinks(ctx, "item", it.ID, it.Body)
	s.refreshTitles(ctx)
	back := r.PostFormValue("return_to")
	if back == "" {
		back = "/inbox"
	}
	s.flashRedirect(w, r, back, it.Key()+" captured")
}

// --- login helpers --------------------------------------------------------

func (s *Server) setSession(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	auth.SetCookie(w, sess, secureRequest(r))
}

func (s *Server) clearSession(w http.ResponseWriter) {
	auth.ClearCookie(w)
}

// handleLabelUpdate renames or recolors a label from the settings editor.
func (s *Server) handleLabelUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	if _, err := s.store.UpdateLabel(r.Context(), id, r.PostFormValue("name"), r.PostFormValue("color")); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	s.flashRedirect(w, r, "/settings", "Label updated")
}

// handleLabelDelete removes a label and detaches it from every item.
func (s *Server) handleLabelDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.store.DeleteLabel(r.Context(), id); err != nil {
		s.errorRedirect(w, r, "/settings", err)
		return
	}
	s.flashRedirect(w, r, "/settings", "Label deleted")
}

// handleProjectReorder saves the dashboard order produced by dragging project
// cards. It answers with JSON so the browser can leave the page in place.
func (s *Server) handleProjectReorder(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad form"})
		return
	}
	var ids []int64
	for _, part := range strings.Split(r.PostFormValue("ids"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ids must be project ids"})
			return
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no projects given"})
		return
	}
	if err := s.store.SetProjectPositions(r.Context(), ids); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "order": ids})
}
