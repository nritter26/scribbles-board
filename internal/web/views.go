package web

import (
	"context"
	"html/template"
	"sort"
	"strconv"
	"strings"
	"time"

	"scribbles/internal/github"
	"scribbles/internal/markdown"
	"scribbles/internal/scribbles"
	"scribbles/internal/store"
)

// ItemView is an item plus display helpers.
type ItemView struct {
	store.Item
	Key           string
	JobLinks      scribbles.Links
	GroupTotal    int
	GroupDone     int
	GroupFailed   int
	URL           string
	ProjectURL    string
	BodyHTML      template.HTML
	PriorityLabel string
	PriorityClass string
	DueLabel      string
	DueClass      string
	Percent       int
}

var priorityNames = map[int]string{1: "Low", 2: "Medium", 3: "High", 4: "Urgent"}

func (s *Server) itemView(it store.Item) ItemView {
	v := ItemView{Item: it, URL: "/items/" + strconv.FormatInt(it.ID, 10), Key: it.Key()}
	if it.ProjectID != nil {
		v.ProjectURL = "/projects/" + it.ProjectKey
	}
	v.PriorityLabel = priorityNames[it.Priority]
	if v.PriorityLabel == "" {
		v.PriorityLabel = "None"
	}
	if it.Priority > 0 {
		v.PriorityClass = "p" + strconv.Itoa(it.Priority)
	}
	done, total := markdown.ChecklistCounts(it.Body)
	v.ChecklistDone, v.ChecklistTotal = done, total
	if total > 0 {
		v.Percent = done * 100 / total
	}
	if it.DueDate != nil {
		v.DueLabel, v.DueClass = dueLabel(*it.DueDate, it.CompletedAt != nil)
	}
	if it.Job != nil {
		v.JobLinks = s.jobLinks(*it.Job)
	}
	return v
}

func (s *Server) itemViews(items []store.Item) []ItemView {
	out := make([]ItemView, 0, len(items))
	for _, it := range items {
		out = append(out, s.itemView(it))
	}
	return out
}

func dueLabel(date string, completed bool) (string, string) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date, "muted"
	}
	now := time.Now().UTC()
	today, _ := time.Parse("2006-01-02", now.Format("2006-01-02"))
	days := int(d.Sub(today).Hours() / 24)
	label := d.Format("Jan 2")
	class := "muted"
	switch {
	case completed:
		class = "done"
	case days < 0:
		label = "Overdue · " + d.Format("Jan 2")
		class = "danger"
	case days == 0:
		label = "Today"
		class = "today"
	case days == 1:
		label = "Tomorrow"
		class = "soon"
	case days <= 7:
		label = d.Format("Mon, Jan 2")
		class = "soon"
	}
	return label, class
}

func relTime(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h ago"
	case d < 7*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + "d ago"
	default:
		return t.Format("Jan 2, 2006")
	}
}

// BoardColumn is one kanban column.
type BoardColumn struct {
	State     store.State
	Items     []ItemView
	Attention bool
}

// BoardView is the board page payload.
type BoardView struct {
	Project  store.Project
	Columns  []BoardColumn
	States   []store.State
	Labels   []store.Label
	Total    int
	Done     int
	Archived bool
	CSRF     string
	ReturnTo string
	// GitHub is the read-only repo snapshot, when the project is linked and a
	// token is configured. GitHubError explains why it is missing.
	GitHub      *github.Activity
	GitHubError string
}

// ListView is the filtered list page payload.
type ListView struct {
	Project  store.Project
	Items    []ItemView
	States   []store.State
	Labels   []store.Label
	StateID  string
	LabelID  string
	Priority string
	Due      string
	Inbox    bool
	Archived bool
}

// DashboardView is the home page payload.
type DashboardView struct {
	Today     []ItemView
	DueSoon   []ItemView
	Recent    []ItemView
	Pinned    []store.Doc
	Projects  []ProjectCard
	OpenCount int
	TodayDate string
}

// ProjectCard is a project summary tile.
type ProjectCard struct {
	Project store.Project
	Open    int
	Done    int
	Total   int
	URL     string
}

// CommentView is a rendered comment.
type CommentView struct {
	store.Comment
	BodyHTML template.HTML
}

// BacklinkView is a linked-from entry.
type BacklinkView struct {
	Title    string
	URL      string
	Subtitle string
	Kind     string
}

// ItemPageView is the item detail payload.
type ItemPageView struct {
	Item        ItemView
	JobTimeline []TimelineEntry
	JobLinks    scribbles.Links
	AIEnabled   bool
	Group       *store.Group
	GroupDoc    *store.Doc
	Docs        []store.Doc
	States      []store.State
	Labels      []store.Label
	Comments    []CommentView
	Backlinks   []BacklinkView
	Children    []ItemView
	Parent      *ItemView
	Project     *store.Project
	ReturnTo    string
	AllItems    []ItemView
}

// TimelineEntry is one point in the unified job timeline.
type TimelineEntry struct {
	At     string
	Label  string
	Detail string
	Tone   string
}

// DocView is a doc plus display helpers.
type DocView struct {
	store.Doc
	URL      string
	BodyHTML template.HTML
}

// DocPageView is the doc page payload.
type DocPageView struct {
	Doc       DocView
	Children  []store.Doc
	Backlinks []BacklinkView
	Revisions []store.DocRevision
	Project   *store.Project
	Prev      *DocView
	Next      *DocView
}

// DocNode is a flattened doc tree row.
type DocNode struct {
	store.Doc
	URL         string
	Depth       int
	ProjectName string
}

// DocsIndexView is the docs index payload.
type DocsIndexView struct {
	Nodes []DocNode
}

// DocEditView is the doc editor payload.
type DocEditView struct {
	Doc      store.Doc
	IsNew    bool
	Projects []store.Project
	AllDocs  []store.Doc
	Project  *store.Project
}

// RevisionsView is the revision history payload.
type RevisionsView struct {
	Doc  store.Doc
	Revs []RevisionView
}

// RevisionView is one rendered revision.
type RevisionView struct {
	store.DocRevision
	BodyHTML template.HTML
}

// SearchHitView is a rendered search hit.
type SearchHitView struct {
	Title   string
	URL     string
	Kind    string
	Snippet template.HTML
}

// SearchView is the search page payload.
type SearchView struct {
	Query string
	Hits  []SearchHitView
}

// TrashView is the trash page payload.
type TrashView struct {
	Items []ItemView
	Docs  []store.Doc
}

// NotificationEventView is one subscribable notification kind.
type NotificationEventView struct {
	Kind     string
	Label    string
	Ntfy     bool
	Telegram bool
}

// NotificationsView is the notification settings payload.
type NotificationsView struct {
	NtfyEnabled         bool
	NtfyURL             string
	NtfyTopic           string
	NtfyReady           bool
	NtfySubscribe       bool
	TelegramEnabled     bool
	TelegramChatID      string
	TelegramTokenMasked string
	TelegramReady       bool
	Events              []NotificationEventView
}

// SettingsView is the settings page payload.
type SettingsView struct {
	Themes           []ThemeOption
	Current          string
	Custom           ThemeColors
	GitHubConfigured bool
	StorageKind      string
	AuthEnabled      bool
	APIEnabled       bool
	DBPath           string
	MaxUploadMB      int64
	Version          string
	Labels           []store.Label
	Notifications    NotificationsView
}

// ProjectSettingsView is the project settings payload.
type ProjectSettingsView struct {
	Project          store.Project
	States           []store.State
	Repos            []RepoView
	CSRF             string
	ReturnTo         string
	GitHub           *github.Activity
	GitHubConfigured bool
	GitHubError      string
}

// RepoView is a GitHub repo option.
type RepoView struct {
	ID       int64
	FullName string
	HTMLURL  string
	Private  bool
	Stars    int
	Selected bool
}

// PaletteView is the palette fragment payload.
type PaletteView struct {
	Query   string
	Entries []PaletteEntry
}

// PaletteEntry is a palette result.
type PaletteEntry struct {
	Title    string
	Subtitle string
	URL      string
	Kind     string
	IsAction bool
}

// LoginView is the login page payload.
type LoginView struct {
	Error string
	Next  string
}

// resolver builds an on-demand markdown resolver for the current request.
func (s *Server) resolver(ctx context.Context) markdown.Resolver {
	return markdown.Resolver{
		Wiki: func(title string) (string, bool) {
			d, err := s.store.FindDocByTitle(ctx, title)
			if err != nil {
				return "", false
			}
			return "/docs/" + strconv.FormatInt(d.ID, 10), true
		},
		Item: func(key string) (string, bool) {
			it, err := s.store.GetItemByKey(ctx, key)
			if err != nil {
				return "", false
			}
			return "/items/" + strconv.FormatInt(it.ID, 10), true
		},
	}
}

// renderMarkdown renders a body with wiki/item link resolution.
func (s *Server) renderMarkdown(ctx context.Context, body string) template.HTML {
	out, err := s.md.Render(ctx, body, s.resolver(ctx))
	if err != nil {
		return template.HTML(template.HTMLEscapeString(body))
	}
	return template.HTML(out)
}

// syncLinks rebuilds the backlink rows for an item or doc body.
func (s *Server) syncLinks(ctx context.Context, kind string, id int64, body string) {
	var refs []store.LinkRef
	seen := map[string]bool{}
	for _, l := range markdown.ExtractLinks(body) {
		var targetType string
		var targetID int64
		switch l.Kind {
		case "doc":
			d, err := s.store.FindDocByTitle(ctx, l.Value)
			if err != nil {
				continue
			}
			targetType, targetID = "doc", d.ID
		case "item":
			it, err := s.store.GetItemByKey(ctx, l.Value)
			if err != nil {
				continue
			}
			targetType, targetID = "item", it.ID
		default:
			continue
		}
		if targetType == kind && targetID == id {
			continue
		}
		k := targetType + ":" + strconv.FormatInt(targetID, 10)
		if seen[k] {
			continue
		}
		seen[k] = true
		refs = append(refs, store.LinkRef{TargetType: targetType, TargetID: targetID})
	}
	_ = s.store.RebuildLinks(ctx, kind, id, refs)
}

func (s *Server) backlinks(ctx context.Context, kind string, id int64) []BacklinkView {
	links, err := s.store.Backlinks(ctx, kind, id)
	if err != nil {
		return nil
	}
	out := make([]BacklinkView, 0, len(links))
	for _, l := range links {
		b := BacklinkView{Title: l.Title, Kind: l.SourceType}
		if l.SourceType == "item" {
			b.URL = "/items/" + strconv.FormatInt(l.SourceID, 10)
			b.Subtitle = l.ProjectKey + "-" + strconv.FormatInt(l.Number, 10)
			if b.Subtitle == "-0" {
				b.Subtitle = "Inbox"
			}
		} else {
			b.URL = "/docs/" + strconv.FormatInt(l.SourceID, 10)
			b.Subtitle = "Doc"
		}
		out = append(out, b)
	}
	return out
}

// refreshTitles rebuilds the in-memory palette index.
func (s *Server) refreshTitles(ctx context.Context) {
	entries, err := s.store.ListTitles(ctx)
	if err != nil {
		return
	}
	s.titlesMu.Lock()
	s.titles = entries
	s.titlesMu.Unlock()
}

func (s *Server) titleSnapshot() []store.TitleEntry {
	s.titlesMu.RLock()
	defer s.titlesMu.RUnlock()
	out := make([]store.TitleEntry, len(s.titles))
	copy(out, s.titles)
	return out
}

// flattenDocs builds an ordered, depth-first tree list.
func flattenDocs(docs []store.Doc) []DocNode {
	byID := map[int64]store.Doc{}
	for _, d := range docs {
		byID[d.ID] = d
	}
	children := map[int64][]store.Doc{}
	var roots []store.Doc
	for _, d := range docs {
		if d.ParentID != nil {
			if _, ok := byID[*d.ParentID]; ok {
				children[*d.ParentID] = append(children[*d.ParentID], d)
				continue
			}
		}
		roots = append(roots, d)
	}
	sort.SliceStable(roots, func(i, j int) bool {
		if roots[i].Position == roots[j].Position {
			return roots[i].ID < roots[j].ID
		}
		return roots[i].Position < roots[j].Position
	})
	for id := range children {
		list := children[id]
		sort.SliceStable(list, func(i, j int) bool { return list[i].Position < list[j].Position })
		children[id] = list
	}
	var out []DocNode
	var walk func(d store.Doc, depth int)
	walk = func(d store.Doc, depth int) {
		out = append(out, DocNode{Doc: d, URL: "/docs/" + strconv.FormatInt(d.ID, 10), Depth: depth})
		for _, c := range children[d.ID] {
			walk(c, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 0)
	}
	return out
}

func docEditURL(id int64) string {
	return "/docs/" + strconv.FormatInt(id, 10) + "/edit"
}

// docSelectOptions returns docs that can be a parent (excluding self and its
// descendants) for the editor.
func docParentOptions(all []store.Doc, excludeID int64) []store.Doc {
	excluded := map[int64]bool{excludeID: true}
	if excludeID != 0 {
		for changed := true; changed; {
			changed = false
			for _, d := range all {
				if d.ParentID != nil && excluded[*d.ParentID] && !excluded[d.ID] {
					excluded[d.ID] = true
					changed = true
				}
			}
		}
	}
	out := make([]store.Doc, 0, len(all))
	for _, d := range all {
		if !excluded[d.ID] {
			out = append(out, d)
		}
	}
	return out
}

// --- AI views -------------------------------------------------------------

// RunsView is the runs table payload.
type RunsView struct {
	Runs       []store.JobRow
	HasActive  bool
	Groups     []store.Group
	Workers    []store.Worker
	MetricKeys []string
	GroupID    string
	WorkerID   string
	Status     string
	Sort       string
	AIEnabled  bool
}

// CompareView is the run comparison payload.
type CompareView struct {
	Runs       []store.JobRow
	Rows       []CompareRow
	Detail     []CompareRow
	MetricKeys []string
	All        []store.JobRow
	AIEnabled  bool
}

// CompareRow is one metric row across the selected runs.
type CompareRow struct {
	Label  string
	Values []string
}

// FleetView is the worker fleet payload.
type FleetView struct {
	Workers   []store.Worker
	Alloc     map[string][]store.JobRow
	Jobs      []store.JobRow
	Online    int
	Offline   int
	AIEnabled bool
}

// ModelsView is the registered models payload.
type ModelsView struct {
	Models    []store.Model
	Runs      []store.JobRow
	Docs      []store.Doc
	AIEnabled bool
}

// JobLinks are the expanded URL templates for one job card.
func (s *Server) jobLinks(j store.JobInfo) scribbles.Links {
	return scribbles.ExpandLinks(s.links, scribbles.Job{
		ID: j.ScribblesJobID, MLFlowRunID: j.MLFlowRunID,
		WorkerID: j.WorkerID, GroupID: j.GroupID,
	})
}

// metricCell formats one metric value for the compare table.
func metricCell(r store.JobRow, key string) string {
	if r.Snapshot == nil {
		return "—"
	}
	v, ok := r.Snapshot.Metrics[key]
	if !ok {
		return "—"
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// compareRows builds aligned metric rows for the selected runs.
func compareRows(runs []store.JobRow, keys []string) []CompareRow {
	rows := make([]CompareRow, 0, len(keys)+1)
	rows = append(rows, CompareRow{Label: "status", Values: jobValues(runs, func(r store.JobRow) string {
		return strings.ToUpper(r.Job.LastStatus)
	})})
	for _, key := range keys {
		k := key
		rows = append(rows, CompareRow{Label: k, Values: jobValues(runs, func(r store.JobRow) string {
			return metricCell(r, k)
		})})
	}
	return rows
}

// detailRows builds the reproducibility block for the compare view.
func detailRows(runs []store.JobRow) []CompareRow {
	return []CompareRow{
		{Label: "job type", Values: jobValues(runs, func(r store.JobRow) string { return dash(r.Job.JobType) })},
		{Label: "worker", Values: jobValues(runs, func(r store.JobRow) string { return dash(r.Job.WorkerID) })},
		{Label: "hardware", Values: jobValues(runs, func(r store.JobRow) string { return r.HardwareLabel() })},
		{Label: "duration", Values: jobValues(runs, func(r store.JobRow) string { return r.DurationLabel() })},
		{Label: "git commit", Values: jobValues(runs, func(r store.JobRow) string {
			if r.Snapshot != nil && r.Snapshot.GitCommit != "" {
				return shortSHA(r.Snapshot.GitCommit)
			}
			return shortSHA(r.Job.GitCommit)
		})},
		{Label: "seed", Values: jobValues(runs, func(r store.JobRow) string {
			if r.Snapshot != nil && r.Snapshot.Seed != "" {
				return r.Snapshot.Seed
			}
			return dash(r.Job.Seed)
		})},
	}
}

func jobValues(runs []store.JobRow, f func(store.JobRow) string) []string {
	out := make([]string, 0, len(runs))
	for _, r := range runs {
		out = append(out, f(r))
	}
	return out
}

func dash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func shortSHA(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return dash(s)
}
