package web

import (
	"context"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"scribbles/internal/fuzzy"
	"scribbles/internal/github"
	"scribbles/internal/notify"
	"scribbles/internal/store"
)

func dayOffset(n int) string {
	return time.Now().UTC().AddDate(0, 0, n).Format("2006-01-02")
}

// githubActivity loads the cached repo snapshot for a linked project. A nil
// snapshot is normal (no link, no token, or a GitHub failure) and the returned
// message tells the UI why.
func (s *Server) githubActivity(ctx context.Context, p store.Project) (*github.Activity, string) {
	if p.GitHubFullName == "" {
		return nil, ""
	}
	if !s.gh.Configured() {
		return nil, "Set GITHUB_TOKEN to load repository activity."
	}
	act, err := s.gh.Activity(ctx, p.GitHubFullName)
	if err != nil {
		return nil, err.Error()
	}
	return act, ""
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	today := store.Today()
	due, _ := s.store.ListDue(ctx, today)
	soon, _ := s.store.ListDueBetween(ctx, today, dayOffset(7))
	recent, _ := s.store.RecentItems(ctx, 8)
	pinned, _ := s.store.ListPinnedDocs(ctx)
	projects, _ := s.store.ListProjects(ctx, false)
	openCount, _ := s.store.CountOpenItems(ctx)

	var cards []ProjectCard
	for _, p := range projects {
		items, _ := s.store.ListItemsByProject(ctx, p.ID)
		done := 0
		for _, it := range items {
			if it.CompletedAt != nil {
				done++
			}
		}
		cards = append(cards, ProjectCard{
			Project: p, Open: len(items) - done, Done: done, Total: len(items),
			URL: "/projects/" + p.Key,
		})
	}
	s.render(w, r, "dashboard", "Dashboard", DashboardView{
		Today:     s.itemViews(due),
		DueSoon:   s.itemViews(soon),
		Recent:    s.itemViews(recent),
		Pinned:    pinned,
		Projects:  cards,
		OpenCount: openCount,
		TodayDate: time.Now().UTC().Format("Monday, January 2"),
	})
}

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.store.GetProjectByKey(ctx, s.params(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	states, _ := s.store.ListStates(ctx, p.ID)
	items, _ := s.store.ListItemsByProject(ctx, p.ID)
	labels, _ := s.store.ListLabels(ctx)

	// Group cards own their job cards, which are collapsed under the group.
	groupItems := map[int64]bool{}
	for _, it := range items {
		if it.Kind == "group" {
			groupItems[it.ID] = true
		}
	}
	type groupStat struct{ total, done, failed int }
	stats := map[int64]*groupStat{}
	for _, it := range items {
		if it.ParentID == nil || !groupItems[*it.ParentID] {
			continue
		}
		st := stats[*it.ParentID]
		if st == nil {
			st = &groupStat{}
			stats[*it.ParentID] = st
		}
		st.total++
		if it.CompletedAt != nil {
			st.done++
		}
		if it.Job != nil && it.Job.LastStatus == "FAILED" && !it.Job.RetryScheduled {
			st.failed++
		}
	}
	byState := map[int64][]ItemView{}
	total, done := 0, 0
	for _, it := range items {
		if it.ParentID != nil && groupItems[*it.ParentID] {
			continue
		}
		total++
		if it.CompletedAt != nil {
			done++
		}
		if it.StateID != nil {
			v := s.itemView(it)
			if st := stats[it.ID]; st != nil {
				v.GroupTotal, v.GroupDone, v.GroupFailed = st.total, st.done, st.failed
			}
			byState[*it.StateID] = append(byState[*it.StateID], v)
		}
	}
	var cols []BoardColumn
	for _, st := range states {
		cols = append(cols, BoardColumn{
			State: st, Items: byState[st.ID],
			Attention: st.Name == "Needs attention",
		})
	}
	gh, ghErr := s.githubActivity(ctx, p)
	s.render(w, r, "board", p.Name, BoardView{
		Project: p, Columns: cols, States: states, Labels: labels,
		Total: total, Done: done, Archived: p.Archived,
		CSRF: s.session(r).CSRF, ReturnTo: "/projects/" + p.Key,
		GitHub: gh, GitHubError: ghErr,
	})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.store.GetProjectByKey(ctx, s.params(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f := store.ItemFilter{ProjectID: &p.ID}
	q := r.URL.Query()
	if v := q.Get("state"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			f.StateID = &id
		}
	}
	if v := q.Get("label"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			f.LabelID = &id
		}
	}
	if v := q.Get("priority"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			f.Priority = &n
		}
	}
	f.Due = q.Get("due")
	items, _ := s.store.ListItems(ctx, f)
	states, _ := s.store.ListStates(ctx, p.ID)
	labels, _ := s.store.ListLabels(ctx)
	s.render(w, r, "list", p.Name+" · List", ListView{
		Project: p, Items: s.itemViews(items), States: states, Labels: labels,
		StateID: q.Get("state"), LabelID: q.Get("label"), Priority: q.Get("priority"),
		Due: q.Get("due"), Archived: p.Archived,
	})
}

func (s *Server) handleInbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	items, _ := s.store.ListInbox(ctx)
	labels, _ := s.store.ListLabels(ctx)
	s.render(w, r, "inbox", "Inbox", ListView{Items: s.itemViews(items), Labels: labels, Inbox: true})
}

func (s *Server) handleItemPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	it, err := s.store.GetItem(ctx, id)
	if err != nil || it.DeletedAt != nil {
		http.NotFound(w, r)
		return
	}
	view := s.itemView(it)
	view.BodyHTML = s.renderMarkdown(ctx, it.Body)

	comments, _ := s.store.ListComments(ctx, id)
	cvs := make([]CommentView, 0, len(comments))
	for _, c := range comments {
		cvs = append(cvs, CommentView{Comment: c, BodyHTML: s.renderMarkdown(ctx, c.Body)})
	}
	var states []store.State
	var project *store.Project
	if it.ProjectID != nil {
		if p, err := s.store.GetProject(ctx, *it.ProjectID); err == nil {
			project = &p
			states, _ = s.store.ListStates(ctx, p.ID)
		}
	}
	labels, _ := s.store.ListLabels(ctx)

	var parent *ItemView
	if it.ParentID != nil {
		if p, err := s.store.GetItem(ctx, *it.ParentID); err == nil {
			pv := s.itemView(p)
			parent = &pv
		}
	}
	var all []store.Item
	if it.ProjectID != nil {
		all, _ = s.store.ListItemsByProject(ctx, *it.ProjectID)
	} else {
		all, _ = s.store.ListInbox(ctx)
	}
	var children []ItemView
	var parentOptions []ItemView
	for _, cand := range all {
		if cand.ParentID != nil && *cand.ParentID == it.ID {
			children = append(children, s.itemView(cand))
		}
		if cand.ID != it.ID {
			parentOptions = append(parentOptions, s.itemView(cand))
		}
	}
	ret := "/inbox"
	if it.ProjectID != nil {
		ret = "/projects/" + it.ProjectKey
	}
	var group *store.Group
	var groupDoc *store.Doc
	var allDocs []store.Doc
	if it.Kind == "group" {
		if g, err := s.store.GetGroupByItem(ctx, id); err == nil {
			group = &g
			if g.NotesDocID != nil {
				if d, err := s.store.GetDoc(ctx, *g.NotesDocID); err == nil {
					groupDoc = &d
				}
			}
			allDocs, _ = s.store.ListDocs(ctx, nil, true)
		}
	}
	var timeline []TimelineEntry
	if it.Job != nil {
		events, _ := s.store.ListJobEvents(ctx, it.Job.ScribblesJobID, 40)
		timeline = buildJobTimeline(*it.Job, it.CreatedAt, events)
	}
	s.render(w, r, "item", view.Key, ItemPageView{
		Item: view, States: states, Labels: labels, Comments: cvs,
		JobLinks: s.jobPanelData(it), AIEnabled: s.cfg.AI(), JobTimeline: timeline,
		Group: group, GroupDoc: groupDoc, Docs: allDocs,
		Backlinks: s.backlinks(ctx, "item", id), Children: children, Parent: parent,
		Project: project, ReturnTo: ret, AllItems: parentOptions,
	})
}

func (s *Server) handleDocsIndex(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	docs, _ := s.store.ListDocs(ctx, nil, true)
	nodes := flattenDocs(docs)
	// Attach project names.
	projects, _ := s.store.ListProjects(ctx, true)
	names := map[int64]string{}
	for _, p := range projects {
		names[p.ID] = p.Name
	}
	for i := range nodes {
		if nodes[i].ProjectID != nil {
			nodes[i].ProjectName = names[*nodes[i].ProjectID]
		}
	}
	s.render(w, r, "docs", "Docs", DocsIndexView{Nodes: nodes})
}

func (s *Server) handleDocNew(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	projects, _ := s.store.ListProjects(ctx, false)
	all, _ := s.store.ListDocs(ctx, nil, true)
	var projectID *int64
	if key := r.URL.Query().Get("project"); key != "" {
		if p, err := s.store.GetProjectByKey(ctx, key); err == nil {
			projectID = &p.ID
		}
	}
	doc := store.Doc{ProjectID: projectID}
	var project *store.Project
	if projectID != nil {
		if p, err := s.store.GetProject(ctx, *projectID); err == nil {
			project = &p
		}
	}
	s.render(w, r, "doc_edit", "New doc", DocEditView{
		Doc: doc, IsNew: true, Projects: projects,
		AllDocs: docParentOptions(all, 0), Project: project,
	})
}

func (s *Server) handleDocPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.store.GetDoc(ctx, id)
	if err != nil || d.DeletedAt != nil {
		http.NotFound(w, r)
		return
	}
	var siblings []store.Doc
	if d.ProjectID != nil {
		siblings, _ = s.store.ListDocs(ctx, d.ProjectID, true)
	} else {
		siblings, _ = s.store.ListDocs(ctx, nil, true)
	}
	var children []store.Doc
	for _, cand := range siblings {
		if cand.ParentID != nil && *cand.ParentID == d.ID {
			children = append(children, cand)
		}
	}
	revs, _ := s.store.ListRevisions(ctx, id)
	var project *store.Project
	if d.ProjectID != nil {
		if p, err := s.store.GetProject(ctx, *d.ProjectID); err == nil {
			project = &p
		}
	}
	s.render(w, r, "doc", d.Title, DocPageView{
		Doc:       DocView{Doc: d, URL: "/docs/" + strconv.FormatInt(d.ID, 10), BodyHTML: s.renderMarkdown(ctx, d.Body)},
		Children:  children,
		Backlinks: s.backlinks(ctx, "doc", id),
		Revisions: revs,
		Project:   project,
	})
}

func (s *Server) handleDocEdit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.store.GetDoc(ctx, id)
	if err != nil || d.DeletedAt != nil {
		http.NotFound(w, r)
		return
	}
	projects, _ := s.store.ListProjects(ctx, false)
	all, _ := s.store.ListDocs(ctx, nil, true)
	var project *store.Project
	if d.ProjectID != nil {
		if p, err := s.store.GetProject(ctx, *d.ProjectID); err == nil {
			project = &p
		}
	}
	s.render(w, r, "doc_edit", "Edit · "+d.Title, DocEditView{
		Doc: d, Projects: projects, AllDocs: docParentOptions(all, d.ID), Project: project,
	})
}

func (s *Server) handleDocRevisions(w http.ResponseWriter, r *http.Request) {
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
	revs, _ := s.store.ListRevisions(ctx, id)
	views := make([]RevisionView, 0, len(revs))
	for _, rv := range revs {
		views = append(views, RevisionView{DocRevision: rv, BodyHTML: s.renderMarkdown(ctx, rv.Body)})
	}
	s.render(w, r, "revisions", "Revisions · "+d.Title, RevisionsView{Doc: d, Revs: views})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	view := SearchView{Query: q}
	if q == "" {
		s.render(w, r, "search", "Search", view)
		return
	}
	seen := map[string]bool{}
	if hits, err := s.store.Search(ctx, q, 40); err == nil {
		for _, h := range hits {
			var u string
			switch h.Kind {
			case "item":
				u = "/items/" + strconv.FormatInt(h.RefID, 10)
			case "doc":
				u = "/docs/" + strconv.FormatInt(h.RefID, 10)
			default:
				continue
			}
			if seen[u] {
				continue
			}
			seen[u] = true
			kind := "Task"
			if h.Kind == "doc" {
				kind = "Doc"
			}
			view.Hits = append(view.Hits, SearchHitView{
				Title: h.Title, URL: u, Kind: kind,
				Snippet: template.HTML(s.md.SanitizeSnippet(h.Snippet)),
			})
		}
	}
	// Add fuzzy title matches (also covers <3 char queries).
	type scored struct {
		entry store.TitleEntry
		score int
	}
	var extra []scored
	for _, t := range s.titleSnapshot() {
		if score, ok := fuzzy.Match(q, t.Title+" "+t.Subtitle); ok && !seen[t.URL] {
			extra = append(extra, scored{t, score})
		}
	}
	sort.SliceStable(extra, func(i, j int) bool { return extra[i].score > extra[j].score })
	for i, e := range extra {
		if i >= 10 {
			break
		}
		seen[e.entry.URL] = true
		kind := "Task"
		switch e.entry.Kind {
		case "doc":
			kind = "Doc"
		case "project":
			kind = "Project"
		}
		view.Hits = append(view.Hits, SearchHitView{
			Title: e.entry.Title, URL: e.entry.URL, Kind: kind,
			Snippet: template.HTML(template.HTMLEscapeString(e.entry.Subtitle)),
		})
	}
	s.render(w, r, "search", "Search · "+q, view)
}

func (s *Server) handleTrash(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	items, _ := s.store.ListDeletedItems(ctx)
	docs, _ := s.store.ListDeletedDocs(ctx)
	s.render(w, r, "trash", "Trash", TrashView{Items: s.itemViews(items), Docs: docs})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name, _ := s.store.GetSetting(ctx, "theme", "midnight")
	labels, _ := s.store.ListLabels(ctx)
	ns := s.notifier.Settings(ctx)
	notifView := NotificationsView{
		NtfyEnabled: ns.NtfyEnabled, NtfyURL: ns.NtfyURL, NtfyTopic: ns.NtfyTopic,
		NtfyReady: ns.NtfyReady(), NtfySubscribe: ns.NtfySubscribe,
		TelegramEnabled: ns.TelegramEnabled,
		TelegramChatID:  ns.TelegramChatID, TelegramTokenMasked: notify.MaskSecret(ns.TelegramToken),
		TelegramReady: ns.TelegramReady(),
	}
	for _, kind := range notify.DefaultEventKinds {
		notifView.Events = append(notifView.Events, NotificationEventView{
			Kind: kind, Label: notify.EventLabels[kind],
			Ntfy: notify.Subscribes(ns.NtfyEvents, kind), Telegram: notify.Subscribes(ns.TelegramEvents, kind),
		})
	}
	s.render(w, r, "settings", "Settings", SettingsView{
		Themes:           ThemeOptions(),
		Current:          name,
		Custom:           s.CurrentCustom(ctx),
		GitHubConfigured: s.gh.Configured(),
		StorageKind:      s.storage.Kind(),
		AuthEnabled:      s.auth.Enabled,
		APIEnabled:       s.cfg.APIToken != "",
		DBPath:           s.cfg.DBPath,
		MaxUploadMB:      s.cfg.MaxUploadMB,
		Version:          s.version,
		Labels:           labels,
		Notifications:    notifView,
	})
}

func (s *Server) handleProjectSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := s.store.GetProjectByKey(ctx, s.params(r, "key"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	states, _ := s.store.ListStates(ctx, p.ID)
	view := ProjectSettingsView{
		Project: p, States: states, CSRF: s.session(r).CSRF,
		ReturnTo: "/projects/" + p.Key + "/settings", GitHubConfigured: s.gh.Configured(),
	}
	if s.gh.Configured() {
		view.GitHub, view.GitHubError = s.githubActivity(ctx, p)
		repos, err := s.gh.Repos(ctx)
		if err != nil {
			view.GitHubError = err.Error()
		}
		for _, repo := range repos {
			sel := p.GitHubRepoID != nil && *p.GitHubRepoID == repo.ID
			view.Repos = append(view.Repos, RepoView{
				ID: repo.ID, FullName: repo.FullName, HTMLURL: repo.HTMLURL,
				Private: repo.Private, Selected: sel, Stars: repo.Stars,
			})
		}
	}
	s.render(w, r, "project_settings", "Settings · "+p.Name, view)
}

func (s *Server) handlePalette(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	view := PaletteView{Query: q}
	actions := []PaletteEntry{
		{Title: "New task", Subtitle: "Create an item", URL: "/inbox?new=1", Kind: "create", IsAction: true},
		{Title: "New doc", Subtitle: "Write a markdown doc", URL: "/docs/new", Kind: "create", IsAction: true},
		{Title: "New project", Subtitle: "Create a board", URL: "/?new=project", Kind: "create", IsAction: true},
		{Title: "Go to inbox", Subtitle: "Items without a project", URL: "/inbox", Kind: "nav", IsAction: true},
		{Title: "Go to docs", Subtitle: "All docs", URL: "/docs", Kind: "nav", IsAction: true},
		{Title: "Go to trash", Subtitle: "Deleted items and docs", URL: "/trash", Kind: "nav", IsAction: true},
		{Title: "Settings", Subtitle: "Theme and app configuration", URL: "/settings", Kind: "nav", IsAction: true},
	}
	if s.cfg.AI() {
		actions = append(actions,
			PaletteEntry{Title: "Runs", Subtitle: "All Scribbles jobs", URL: "/runs", Kind: "nav", IsAction: true},
			PaletteEntry{Title: "Compare runs", Subtitle: "Metrics side by side", URL: "/compare", Kind: "nav", IsAction: true},
			PaletteEntry{Title: "Fleet", Subtitle: "Workers and capacity", URL: "/fleet", Kind: "nav", IsAction: true},
			PaletteEntry{Title: "Models", Subtitle: "Registered model versions", URL: "/models", Kind: "nav", IsAction: true},
		)
	}
	type scored struct {
		entry PaletteEntry
		score int
	}
	var all []scored
	for _, a := range actions {
		if score, ok := fuzzy.Match(q, a.Title+" "+a.Subtitle); ok {
			all = append(all, scored{a, score})
		}
	}
	for _, t := range s.titleSnapshot() {
		if score, ok := fuzzy.Match(q, t.Title+" "+t.Subtitle); ok {
			kind := "item"
			if t.Kind == "project" || t.Kind == "doc" {
				kind = t.Kind
			}
			all = append(all, scored{PaletteEntry{Title: t.Title, Subtitle: t.Subtitle, URL: t.URL, Kind: kind}, score})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].score > all[j].score })
	seen := map[string]bool{}
	for _, e := range all {
		if len(view.Entries) >= 12 {
			break
		}
		key := e.entry.Kind + ":" + e.entry.URL
		if seen[key] {
			continue
		}
		seen[key] = true
		view.Entries = append(view.Entries, e.entry)
	}
	if q != "" {
		view.Entries = append(view.Entries, PaletteEntry{
			Title: `Search all for "` + q + `"`, Subtitle: "Full-text search", Kind: "search",
			URL: "/search?q=" + url.QueryEscape(q), IsAction: true,
		})
	}
	s.renderFragment(w, "palette_results", view)
}

// --- login/logout ---------------------------------------------------------

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if !s.auth.Enabled {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	s.renderMinimal(w, r, "login", "Sign in", LoginView{Next: next})
}

func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	return next
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.auth.Enabled {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	pw := r.PostFormValue("password")
	next := safeNext(r.PostFormValue("next"))
	if !s.auth.VerifyPassword(pw) {
		w.WriteHeader(http.StatusUnauthorized)
		s.renderMinimal(w, r, "login", "Sign in", LoginView{Error: "Incorrect password", Next: next})
		return
	}
	sess := s.auth.NewSession()
	s.setSession(w, r, sess)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSession(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- operational ----------------------------------------------------------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status := "ok"
	code := http.StatusOK
	if err := s.db.Ping(ctx); err != nil {
		status = "error"
		code = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	writeJSONBody(w, map[string]any{
		"status":  status,
		"db":      status,
		"storage": s.storage.Kind(),
		"version": s.version,
		"uptime":  int64(time.Since(s.started).Seconds()),
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	open, _ := s.store.CountOpenItems(ctx)
	var projects, docs, items, attachments int
	_ = s.store.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects`).Scan(&projects)
	_ = s.store.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM docs WHERE deleted_at IS NULL`).Scan(&docs)
	_ = s.store.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM items WHERE deleted_at IS NULL`).Scan(&items)
	_ = s.store.R.QueryRowContext(ctx, `SELECT COUNT(*) FROM attachments`).Scan(&attachments)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	var b strings.Builder
	b.WriteString("# HELP moscovy_up Whether the process is running.\n# TYPE moscovy_up gauge\nmoscovy_up 1\n")
	b.WriteString("# HELP moscovy_uptime_seconds Process uptime.\n# TYPE moscovy_uptime_seconds gauge\n")
	b.WriteString("moscovy_uptime_seconds " + strconv.FormatInt(int64(time.Since(s.started).Seconds()), 10) + "\n")
	b.WriteString("# HELP moscovy_http_requests_total HTTP requests served.\n# TYPE moscovy_http_requests_total counter\n")
	b.WriteString("moscovy_http_requests_total " + strconv.FormatUint(s.requests.Load(), 10) + "\n")
	b.WriteString("# HELP moscovy_items_open Open items.\n# TYPE moscovy_items_open gauge\n")
	b.WriteString("moscovy_items_open " + strconv.Itoa(open) + "\n")
	b.WriteString("# HELP moscovy_items_total Items.\n# TYPE moscovy_items_total gauge\n")
	b.WriteString("moscovy_items_total " + strconv.Itoa(items) + "\n")
	b.WriteString("# HELP moscovy_projects_total Projects.\n# TYPE moscovy_projects_total gauge\n")
	b.WriteString("moscovy_projects_total " + strconv.Itoa(projects) + "\n")
	b.WriteString("# HELP moscovy_docs_total Docs.\n# TYPE moscovy_docs_total gauge\n")
	b.WriteString("moscovy_docs_total " + strconv.Itoa(docs) + "\n")
	b.WriteString("# HELP moscovy_attachments_total Attachments.\n# TYPE moscovy_attachments_total gauge\n")
	b.WriteString("moscovy_attachments_total " + strconv.Itoa(attachments) + "\n")
	if s.jobs != nil {
		jobs, _ := s.store.ListJobs(ctx, store.JobFilter{Limit: 500})
		attention := 0
		for _, j := range jobs {
			if j.Job.LastStatus == "FAILED" && !j.Job.RetryScheduled {
				attention++
			}
		}
		stats := s.jobs.Stats()
		b.WriteString("# HELP scribbles_sync_cursor Last applied Scribbles event sequence.\n# TYPE scribbles_sync_cursor gauge\n")
		b.WriteString("scribbles_sync_cursor " + strconv.FormatInt(stats.Cursor, 10) + "\n")
		b.WriteString("# HELP scribbles_sync_lag_seconds Seconds since the last successful sync.\n# TYPE scribbles_sync_lag_seconds gauge\n")
		b.WriteString("scribbles_sync_lag_seconds " + strconv.FormatInt(stats.LagSeconds, 10) + "\n")
		b.WriteString("# HELP scribbles_events_applied Total events applied.\n# TYPE scribbles_events_applied counter\n")
		b.WriteString("scribbles_events_applied " + strconv.FormatUint(stats.Applied, 10) + "\n")
		b.WriteString("# HELP scribbles_events_errors Total event application errors.\n# TYPE scribbles_events_errors counter\n")
		b.WriteString("scribbles_events_errors " + strconv.FormatUint(stats.Errors, 10) + "\n")
		b.WriteString("# HELP scribbles_jobs_failed_total Jobs waiting in Needs attention.\n# TYPE scribbles_jobs_failed_total gauge\n")
		b.WriteString("scribbles_jobs_failed_total " + strconv.Itoa(attention) + "\n")
	}
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json")
	writeJSONBody(w, map[string]any{
		"name":             "Scribbles Board",
		"short_name":       "Scribbles",
		"description":      "Experiment and job board for the Scribbles AI stack",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"background_color": "#0D0B1A",
		"theme_color":      "#E5374B",
		"icons": []map[string]string{
			{"src": "/static/muscovy.png", "sizes": "1254x1254", "type": "image/png", "purpose": "any"},
			{"src": "/static/icon.svg", "sizes": "any", "type": "image/svg+xml", "purpose": "any"},
		},
	})
}
