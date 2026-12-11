package web

import (
	"archive/zip"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"scribbles/internal/store"
)

func yamlString(s string) string { return strconv.Quote(s) }

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_' || r == '/':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "untitled"
	}
	if len(out) > 60 {
		out = out[:60]
	}
	return out
}

// safeFileName keeps the original name but removes path separators and
// characters that are awkward inside zip entries.
func safeFileName(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), ".")
	if out == "" {
		return "file"
	}
	return out
}

func itemMarkdown(it store.Item) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("title: " + yamlString(it.Title) + "\n")
	b.WriteString("key: " + yamlString(it.Key()) + "\n")
	b.WriteString("project: " + yamlString(it.ProjectKey) + "\n")
	b.WriteString("state: " + yamlString(it.StateName) + "\n")
	b.WriteString("priority: " + strconv.Itoa(it.Priority) + "\n")
	if it.DueDate != nil {
		b.WriteString("due: " + yamlString(*it.DueDate) + "\n")
	}
	if len(it.Labels) > 0 {
		var names []string
		for _, l := range it.Labels {
			names = append(names, yamlString(l.Name))
		}
		b.WriteString("labels: [" + strings.Join(names, ", ") + "]\n")
	}
	b.WriteString("created: " + yamlString(it.CreatedAt) + "\n")
	b.WriteString("updated: " + yamlString(it.UpdatedAt) + "\n")
	if it.CompletedAt != nil {
		b.WriteString("completed: " + yamlString(*it.CompletedAt) + "\n")
	}
	b.WriteString("---\n\n")
	b.WriteString(it.Body)
	if !strings.HasSuffix(it.Body, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

func docMarkdown(d store.Doc, all map[int64]store.Doc) string {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("title: " + yamlString(d.Title) + "\n")
	b.WriteString("id: " + strconv.FormatInt(d.ID, 10) + "\n")
	if d.ProjectID != nil {
		b.WriteString("project_id: " + strconv.FormatInt(*d.ProjectID, 10) + "\n")
	}
	if d.ParentID != nil {
		b.WriteString("parent: " + yamlString(all[*d.ParentID].Title) + "\n")
	}
	b.WriteString("pinned: " + strconv.FormatBool(d.Pinned) + "\n")
	b.WriteString("created: " + yamlString(d.CreatedAt) + "\n")
	b.WriteString("updated: " + yamlString(d.UpdatedAt) + "\n")
	b.WriteString("---\n\n")
	b.WriteString(d.Body)
	if !strings.HasSuffix(d.Body, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

// writeExport streams a zip of markdown files and attachments.
func (s *Server) writeExport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := "moscovy-export-" + time.Now().UTC().Format("20060102-150405") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	zw := zip.NewWriter(w)
	defer zw.Close()

	add := func(name, content string) error {
		f, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = f.Write([]byte(content))
		return err
	}

	projects, _ := s.store.ListProjects(ctx, true)
	for _, p := range projects {
		items, err := s.store.ListItemsByProject(ctx, p.ID)
		if err != nil {
			continue
		}
		for _, it := range items {
			fn := fmt.Sprintf("items/%s-%d-%s.md", it.ProjectKey, it.Number, slugify(it.Title))
			if err := add(fn, itemMarkdown(it)); err != nil {
				s.logger.Printf("export: %v", err)
				return
			}
		}
	}
	inbox, _ := s.store.ListInbox(ctx)
	for _, it := range inbox {
		fn := fmt.Sprintf("items/INBOX-%d-%s.md", it.Number, slugify(it.Title))
		if err := add(fn, itemMarkdown(it)); err != nil {
			s.logger.Printf("export: %v", err)
			return
		}
	}

	docs, _ := s.store.ListDocs(ctx, nil, true)
	byID := map[int64]store.Doc{}
	for _, d := range docs {
		byID[d.ID] = d
	}
	for _, d := range docs {
		fn := fmt.Sprintf("docs/%d-%s.md", d.ID, slugify(d.Title))
		if err := add(fn, docMarkdown(d, byID)); err != nil {
			s.logger.Printf("export: %v", err)
			return
		}
	}

	atts, _ := s.store.ListAttachments(ctx)
	for _, a := range atts {
		data, err := s.storage.Get(ctx, a.S3Key)
		if err != nil {
			s.logger.Printf("export attachment %s: %v", a.ID, err)
			continue
		}
		f, err := zw.Create("attachments/" + a.ID + "-" + safeFileName(a.Filename))
		if err != nil {
			return
		}
		if _, err := f.Write(data); err != nil {
			return
		}
	}
}

func (s *Server) handleExportUI(w http.ResponseWriter, r *http.Request)  { s.writeExport(w, r) }
func (s *Server) handleExportAPI(w http.ResponseWriter, r *http.Request) { s.writeExport(w, r) }
