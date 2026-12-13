// Package web implements the Scribbles Board HTTP UI, fragments and JSON API.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"scribbles/internal/auth"
	"scribbles/internal/config"
	"scribbles/internal/db"
	"scribbles/internal/github"
	"scribbles/internal/markdown"
	"scribbles/internal/notify"
	"scribbles/internal/scribbles"
	"scribbles/internal/storage"
	"scribbles/internal/store"
)

//go:embed templates/*.html templates/pages/*.html static/* static/fonts/*
var assets embed.FS

// Server is the application.
type Server struct {
	cfg     config.Config
	db      *db.DB
	store   *store.Store
	storage storage.Storage
	md      *markdown.Renderer
	gh      *github.Client
	auth    *auth.Manager

	// AI mode: job cards, catch-up sync and the webhook processor.
	jobs      *scribbles.Processor
	scrib     *scribbles.Client
	aiProject store.Project
	links     scribbles.Links
	notifier  *notify.Notifier

	mux    *http.ServeMux
	pages  map[string]*template.Template
	frag   *template.Template
	logger *log.Logger

	titlesMu sync.RWMutex
	titles   []store.TitleEntry

	started  time.Time
	requests atomic.Uint64
	version  string
}

const Version = "0.2.0"

// New opens the database, builds services and templates.
func New(cfg config.Config) (*Server, error) {
	d, err := db.Open(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	st := store.New(d)
	stor, err := storage.New(context.Background(), cfg)
	if err != nil {
		d.Close()
		return nil, err
	}
	s := &Server{
		cfg:     cfg,
		db:      d,
		store:   st,
		storage: stor,
		md:      markdown.New(),
		gh:      github.New(cfg.GitHubToken, st),
		auth:    auth.New(cfg.PasswordHash, cfg.APIToken),
		logger:  log.New(os.Stdout, "board ", log.LstdFlags|log.Lmsgprefix),
		started: time.Now(),
		version: Version,
	}
	// Notification settings live in SQLite so they can be changed at runtime.
	// Environment values only seed the first start; channels stay off.
	s.notifier = notify.New(st, s.logger, cfg.NtfyURL, cfg.NtfyTopic, cfg.TelegramBotToken, cfg.TelegramChatID)
	if err := notify.Seed(context.Background(), st, cfg.NtfyURL, cfg.NtfyTopic, cfg.TelegramBotToken, cfg.TelegramChatID); err != nil {
		s.logger.Printf("notify: seed settings: %v", err)
	}
	if err := s.loadTemplates(); err != nil {
		d.Close()
		return nil, err
	}
	s.setupAI()
	s.refreshTitles(context.Background())
	s.routes()
	return s, nil
}

// Close releases resources.
func (s *Server) Close() { _ = s.db.Close() }

// setupAI prepares the AI integration when BOARD_MODE=ai.
func (s *Server) setupAI() {
	if !s.cfg.AI() {
		return
	}
	p, err := s.store.EnsureProject(context.Background(), s.cfg.ProjectKey, s.cfg.ProjectName)
	if err != nil {
		s.logger.Printf("ai: prepare project: %v", err)
		return
	}
	s.aiProject = p
	s.links = scribbles.Links{
		MLflow: s.cfg.LinkMLflow, Grafana: s.cfg.LinkGrafana,
		Loki: s.cfg.LinkLoki, Workers: s.cfg.LinkWorkers,
	}
	s.scrib = scribbles.NewClient(s.cfg.ScribblesAPIURL, s.cfg.ScribblesAPIToken)
	s.jobs = scribbles.NewProcessor(s.store, s.scrib, scribbles.Options{
		ProjectID:             p.ID,
		LinkTemplates:         s.links,
		NtfyURL:               s.cfg.NtfyURL,
		NtfyTopic:             s.cfg.NtfyTopic,
		Notifier:              s.notifier,
		Logger:                s.logger,
		AlertWorkerOfflineMin: s.cfg.AlertWorkerOfflineMin,
		AlertQueuedMin:        s.cfg.AlertQueuedMin,
	})
}

// StartAI runs the event catch-up loop. The webhook listener is served by the
// hook handler on its own address.
func (s *Server) StartAI(ctx context.Context) {
	if s.jobs == nil {
		return
	}
	go func() {
		// Rebuild from GET /jobs when the local card table is empty (a fresh
		// volume or a lost SQLite file). Replays do not notify.
		if jobs, err := s.store.ListJobs(ctx, store.JobFilter{Limit: 1}); err == nil && len(jobs) == 0 {
			if err := s.jobs.Backfill(ctx); err != nil {
				s.logger.Printf("ai: backfill: %v", err)
			}
		}
		s.jobs.Run(ctx, time.Minute)
	}()
}

// HookHandler serves the Scribbles webhook listener. It only accepts signed
// calls and answers fast, deferring card updates to a goroutine.
func (s *Server) HookHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","listener":"hooks"}`))
	})
	mux.HandleFunc("POST /hooks/scribbles", func(w http.ResponseWriter, r *http.Request) {
		if s.jobs == nil {
			http.Error(w, "ai mode is disabled", http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if !scribbles.VerifySignature(s.cfg.HookSecret, body, r.Header.Get("X-Scribbles-Signature")) {
			s.logger.Printf("hooks: rejected signature from %s", r.RemoteAddr)
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		events, err := decodeHookBody(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			for _, ev := range events {
				if err := s.jobs.Apply(ctx, ev); err != nil {
					s.logger.Printf("hooks: apply %s: %v", ev.ID, err)
				}
			}
		}()
	})
	return mux
}

func decodeHookBody(body []byte) ([]scribbles.Event, error) {
	var one scribbles.Event
	if err := json.Unmarshal(body, &one); err == nil && one.ID != "" {
		return []scribbles.Event{one}, nil
	}
	var batch struct {
		Events []scribbles.Event `json:"events"`
	}
	if err := json.Unmarshal(body, &batch); err != nil {
		return nil, fmt.Errorf("invalid event payload")
	}
	if len(batch.Events) == 0 {
		return nil, fmt.Errorf("no events in payload")
	}
	return batch.Events, nil
}

// Store exposes the store (used by the reminder worker).
func (s *Server) Store() *store.Store { return s.store }

func (s *Server) loadTemplates() error {
	funcs := template.FuncMap{
		"relTime": relTime,
		"add":     func(a, b int) int { return a + b },
		"sub":     func(a, b int) int { return a - b },
		"pct": func(done, total int) int {
			if total == 0 {
				return 0
			}
			return done * 100 / total
		},
		"lower":         strings.ToLower,
		"priorityLabel": store.PriorityLabel,
		"jobStatuses": func() []string {
			return jobStatuses
		},
		"upper": strings.ToUpper,
		"repeat": func(s string, n int) string {
			if n < 0 {
				return ""
			}
			return strings.Repeat(s, n)
		},
		"deref": func(v *int64) int64 {
			if v == nil {
				return 0
			}
			return *v
		},
		"derefStr": func(v *string) string {
			if v == nil {
				return ""
			}
			return *v
		},
		"configNumber": configNumber,
		"mlflowParam":  mlflowParam,
		"mlflowMetric": mlflowMetric,
		"logTime":      logTime,
		"metricValue":  metricValue,
		"hasLabel": func(labels []store.Label, id int64) bool {
			for _, l := range labels {
				if l.ID == id {
					return true
				}
			}
			return false
		},
	}
	s.pages = map[string]*template.Template{}
	entries, err := fs.ReadDir(assets, "templates/pages")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".html") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".html")
		t, err := template.New("layout").Funcs(funcs).ParseFS(assets,
			"templates/layout.html",
			"templates/partials.html",
			"templates/fragments.html",
			"templates/pages/"+e.Name(),
		)
		if err != nil {
			return fmt.Errorf("parse template %s: %w", name, err)
		}
		s.pages[name] = t
	}
	s.frag, err = template.New("frag").Funcs(funcs).ParseFS(assets,
		"templates/fragments.html", "templates/partials.html")
	if err != nil {
		return err
	}
	return nil
}

func (s *Server) routes() {
	s.mux = http.NewServeMux()

	staticSub, _ := fs.Sub(assets, "static")
	staticFiles := http.StripPrefix("/static/", http.FileServer(http.FS(staticSub)))
	s.mux.Handle("GET /static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Assets are not content-hashed, so the longer lifetime covers the
		// files that only change with a release (fonts, images) while CSS
		// and JS keep a short one so a deploy is picked up quickly.
		maxAge := "300"
		if strings.HasPrefix(r.URL.Path, "/static/fonts/") ||
			strings.HasSuffix(r.URL.Path, ".png") ||
			strings.HasSuffix(r.URL.Path, ".svg") {
			maxAge = "86400"
		}

		w.Header().Set("Cache-Control", "public, max-age="+maxAge)
		staticFiles.ServeHTTP(w, r)
	}))

	// Auth.
	s.ui("GET /login", s.handleLoginPage)
	s.ui("POST /login", s.handleLogin)
	s.ui("POST /logout", s.handleLogout)

	// Pages.
	s.ui("GET /", s.handleDashboard)
	s.ui("GET /inbox", s.handleInbox)
	s.ui("GET /projects/{key}", s.handleBoard)
	s.ui("GET /projects/{key}/list", s.handleList)
	s.ui("GET /projects/{key}/settings", s.handleProjectSettings)
	s.ui("GET /items/{id}", s.handleItemPage)
	s.ui("GET /docs", s.handleDocsIndex)
	s.ui("GET /docs/new", s.handleDocNew)
	s.ui("GET /docs/{id}", s.handleDocPage)
	s.ui("GET /docs/{id}/edit", s.handleDocEdit)
	s.ui("GET /docs/{id}/revisions", s.handleDocRevisions)
	s.ui("GET /search", s.handleSearch)
	s.ui("GET /trash", s.handleTrash)
	s.ui("GET /settings", s.handleSettings)
	s.ui("GET /export", s.handleExportUI)
	s.ui("GET /palette", s.handlePalette)

	// AI views (available when BOARD_MODE=ai).
	s.ui("GET /runs", s.handleRuns)
	s.ui("GET /compare", s.handleCompare)
	s.ui("GET /fleet", s.handleFleet)
	s.ui("GET /models", s.handleModels)
	s.ui("GET /datasets", s.handleDatasets)
	s.ui("GET /operations", s.handleOperations)
	s.ui("GET /templates", s.handleTemplates)
	s.ui("GET /workspace", s.handleWorkspace)
	s.ui("GET /cluster", s.handleCluster)
	s.ui("GET /gpus", s.handleGPUs)
	s.ui("GET /power", s.handlePower)
	s.ui("GET /storage", s.handleStorage)
	s.ui("GET /network", s.handleNetwork)
	s.ui("GET /efficiency", s.handleEfficiency)
	s.ui("GET /mlflow", s.handleMLflow)
	s.ui("GET /logs", s.handleLogs)
	s.ui("GET /notifications", s.handleNotifications)
	s.ui("POST /notifications/clear", s.handleNotificationsClear)
	s.ui("POST /operations/request", s.handleOperationRequest)

	// Project actions.
	s.ui("POST /projects", s.handleProjectCreate)
	s.ui("POST /projects/{key}/settings", s.handleProjectUpdate)
	s.ui("POST /projects/{key}/archive", s.handleProjectArchive)
	s.ui("POST /projects/reorder", s.handleProjectReorder)
	s.ui("POST /projects/{key}/repo", s.handleProjectRepo)
	s.ui("POST /projects/{key}/repo/clear", s.handleProjectRepoClear)
	s.ui("POST /projects/{key}/repos/refresh", s.handleGitHubRefresh)

	// Item actions.
	s.ui("POST /items", s.handleItemCreate)
	s.ui("POST /items/{id}", s.handleItemUpdate)
	s.ui("PATCH /items/{id}", s.handleItemUpdate)
	s.ui("DELETE /items/{id}", s.handleItemDelete)
	s.ui("POST /items/{id}/delete", s.handleItemDelete)
	s.ui("POST /items/{id}/complete", s.handleItemComplete)
	s.ui("POST /items/{id}/move", s.handleItemMove)
	s.ui("POST /items/{id}/comments", s.handleCommentCreate)
	s.ui("POST /items/{id}/comments/{cid}/delete", s.handleCommentDelete)
	s.ui("POST /items/{id}/labels", s.handleItemLabels)

	// Doc actions.
	s.ui("POST /docs", s.handleDocCreate)
	s.ui("POST /docs/{id}", s.handleDocUpdate)
	s.ui("PATCH /docs/{id}", s.handleDocUpdate)
	s.ui("DELETE /docs/{id}", s.handleDocDelete)
	s.ui("POST /docs/{id}/delete", s.handleDocDelete)
	s.ui("POST /docs/{id}/pin", s.handleDocPin)

	// Files.
	s.ui("POST /attachments", s.handleAttachmentUpload)
	s.ui("GET /files/{id}", s.handleFileGet)

	// Trash.
	s.ui("POST /trash/{kind}/{id}/restore", s.handleTrashRestore)
	s.ui("POST /trash/{kind}/{id}/purge", s.handleTrashPurge)

	// Settings.
	s.ui("POST /preview", s.handlePreview)
	s.ui("POST /settings/theme", s.handleThemeSave)
	s.ui("POST /settings/theme/reset", s.handleThemeReset)
	s.ui("POST /labels", s.handleLabelCreate)
	s.ui("POST /labels/{id}", s.handleLabelUpdate)
	s.ui("POST /labels/{id}/delete", s.handleLabelDelete)
	s.ui("POST /settings/notifications", s.handleNotificationSettings)
	s.ui("POST /settings/notifications/test", s.handleNotificationTest)

	// Capture.
	s.ui("POST /capture", s.handleCapture)

	// AI actions.
	s.ui("POST /models", s.handleModelCreate)
	s.ui("POST /models/{id}/promote", s.handleModelPromote)
	s.ui("POST /models/{id}/archive", s.handleModelArchive)
	s.ui("POST /datasets", s.handleDatasetCreate)
	s.ui("POST /datasets/{id}/delete", s.handleDatasetDelete)
	s.ui("POST /templates", s.handleTemplateSave)
	s.ui("POST /templates/{name}/run", s.handleTemplateRun)
	s.ui("POST /templates/{name}/delete", s.handleTemplateDelete)
	s.ui("POST /power/{node}/{action}", s.handlePowerAction)
	s.ui("POST /jobs/submit", s.handleJobSubmit)
	s.ui("POST /jobs/sweep", s.handleJobSweep)
	s.ui("POST /items/{id}/job/cancel", s.handleJobCancel)
	s.ui("POST /items/{id}/job/retry", s.handleJobRetry)
	s.ui("POST /items/{id}/job/writeup", s.handleJobWriteup)
	s.ui("POST /items/{id}/group-doc", s.handleGroupNotesDoc)

	// Operational endpoints.
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)
	s.mux.HandleFunc("GET /manifest.webmanifest", s.handleManifest)

	// JSON API.
	s.api("GET /api/v1/projects", s.apiProjects)
	s.api("POST /api/v1/projects", s.apiProjects)
	s.api("GET /api/v1/projects/{id}", s.apiProject)
	s.api("PATCH /api/v1/projects/{id}", s.apiProject)
	s.api("PUT /api/v1/projects/{id}/repo", s.apiProjectRepo)
	s.api("DELETE /api/v1/projects/{id}/repo", s.apiProjectRepo)
	s.api("GET /api/v1/projects/{id}/items", s.apiProjectItems)
	s.api("POST /api/v1/projects/{id}/items", s.apiProjectItems)
	s.api("GET /api/v1/items/{id}", s.apiItem)
	s.api("PATCH /api/v1/items/{id}", s.apiItem)
	s.api("DELETE /api/v1/items/{id}", s.apiItem)
	s.api("POST /api/v1/items/{id}/move", s.apiItemMove)
	s.api("GET /api/v1/docs", s.apiDocs)
	s.api("POST /api/v1/docs", s.apiDocs)
	s.api("GET /api/v1/docs/{id}", s.apiDoc)
	s.api("PATCH /api/v1/docs/{id}", s.apiDoc)
	s.api("DELETE /api/v1/docs/{id}", s.apiDoc)
	s.api("GET /api/v1/github/repos", s.apiGitHubRepos)
	s.api("GET /api/v1/github/repos/{owner}/{repo}", s.apiGitHubRepo)
	s.api("GET /api/v1/projects/{id}/github", s.apiProjectGitHub)
	s.api("POST /api/v1/capture", s.apiCapture)
	s.api("GET /api/v1/export", s.handleExportAPI)
	s.api("GET /api/v1/jobs", s.apiJobs)
	s.api("GET /api/v1/runs", s.apiRuns)
	s.api("GET /api/v1/workers", s.apiWorkers)
	s.api("GET /api/v1/models", s.apiModels)
	s.api("GET /api/v1/datasets", s.apiDatasets)
	s.api("POST /api/v1/datasets", s.apiDatasets)
	s.api("GET /api/v1/sync", s.apiSync)
	s.api("GET /api/v1/labels", s.apiLabels)
	s.api("POST /api/v1/labels", s.apiLabels)
	s.api("PATCH /api/v1/labels/{id}", s.apiLabel)
	s.api("DELETE /api/v1/labels/{id}", s.apiLabel)
	s.api("POST /api/v1/projects/reorder", s.apiProjectsReorder)
	s.api("PATCH /api/v1/projects/{id}/branding", s.apiProjectBranding)
	s.api("GET /api/v1/operations/routes", s.apiOperationRoutes)
	s.api("POST /api/v1/operations/request", s.apiOperationRequest)
}

// Handler returns the root handler with logging, recovery and security
// headers.
func (s *Server) Handler() http.Handler {
	return s.recoverer(s.securityHeaders(s.logRequests(s.mux)))
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.logger.Printf("panic: %v (%s %s)", v, r.Method, r.URL.Path)
				http.Error(w, "internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
				"script-src 'self' 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		s.requests.Add(1)
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			s.logger.Printf("%s %s %d", r.Method, r.URL.Path, sw.status)
		}
	})
}

// --- auth middleware -----------------------------------------------------

type ctxKey int

const (
	sessionKey ctxKey = iota
	authedKey
)

func (s *Server) session(r *http.Request) auth.Session {
	if v, ok := r.Context().Value(sessionKey).(auth.Session); ok {
		return v
	}
	return auth.Session{}
}

func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// sessionFor returns a valid session, creating and setting a cookie when
// needed. The boolean reports whether an existing valid cookie was present.
func (s *Server) sessionFor(w http.ResponseWriter, r *http.Request) (auth.Session, bool) {
	c, err := r.Cookie(auth.CookieName)
	if err == nil {
		if sess, err := s.auth.ParseSession(c.Value); err == nil {
			return sess, true
		}
	}
	sess := s.auth.NewSession()
	auth.SetCookie(w, sess, secureRequest(r))
	return sess, false
}

func (s *Server) ui(pattern string, h http.HandlerFunc) {
	s.mux.Handle(pattern, s.uiMiddleware(h))
}

func (s *Server) uiMiddleware(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, hadValid := s.sessionFor(w, r)
		ctx := context.WithValue(r.Context(), sessionKey, sess)
		r = r.WithContext(ctx)

		p := r.URL.Path
		exempt := p == "/login" || p == "/healthz" || p == "/metrics" ||
			p == "/manifest.webmanifest" || strings.HasPrefix(p, "/static/")

		if !s.auth.Enabled || hadValid {
			ctx = context.WithValue(ctx, authedKey, true)
			r = r.WithContext(ctx)
		}

		if s.auth.Enabled && !hadValid && !exempt {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login?next="+template.URLQueryEscaper(p), http.StatusSeeOther)
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			token := r.Header.Get("X-CSRF-Token")
			if token == "" {
				token = r.PostFormValue("csrf_token")
			}
			if !auth.CheckCSRF(sess, token) {
				http.Error(w, "invalid or missing CSRF token", http.StatusForbidden)
				return
			}
		}
		h(w, r)
	})
}

func (s *Server) api(pattern string, h http.HandlerFunc) {
	s.mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.auth.CheckAPI(r) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		h(w, r)
	}))
}

// --- rendering -----------------------------------------------------------

// PageData is the root template data for every page.
type PageData struct {
	Title        string
	Path         string
	Minimal      bool
	Authed       bool
	CSRF         string
	Theme        Theme
	Projects     []store.Project
	Pinned       []store.Doc
	InboxCount   int
	Flash        string
	Error        string
	Version      string
	HubURL       string
	ScribblesURL string
	AI           bool
	Mode         string
	Data         any
	Now          string
}

func (s *Server) baseData(r *http.Request, title string) PageData {
	ctx := r.Context()
	pd := PageData{
		Title:        title,
		Path:         r.URL.Path,
		CSRF:         s.session(r).CSRF,
		Theme:        s.ResolveTheme(ctx),
		Version:      s.version,
		HubURL:       s.cfg.HubURL,
		ScribblesURL: s.cfg.ScribblesURL,
		AI:           s.cfg.AI(),
		Mode:         s.cfg.Mode,
		Now:          time.Now().Format("Mon, Jan 2"),
		Authed:       r.Context().Value(authedKey) == true,
	}
	pd.Flash = r.URL.Query().Get("msg")
	pd.Error = r.URL.Query().Get("err")
	projects, err := s.store.ListProjects(ctx, false)
	if err == nil {
		pd.Projects = projects
	}
	pinned, err := s.store.ListPinnedDocs(ctx)
	if err == nil {
		pd.Pinned = pinned
	}
	inbox, err := s.store.ListInbox(ctx)
	if err == nil {
		pd.InboxCount = len(inbox)
	}
	return pd
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, page, title string, data any) {
	t, ok := s.pages[page]
	if !ok {
		s.logger.Printf("missing template %q", page)
		http.Error(w, "template not found", http.StatusInternalServerError)
		return
	}
	pd := s.baseData(r, title)
	pd.Data = data
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "layout.html", pd); err != nil {
		s.logger.Printf("render %s: %v", page, err)
	}
}

func (s *Server) renderMinimal(w http.ResponseWriter, r *http.Request, page, title string, data any) {
	t, ok := s.pages[page]
	if !ok {
		http.Error(w, "template not found", http.StatusInternalServerError)
		return
	}
	pd := s.baseData(r, title)
	pd.Minimal = true
	pd.Data = data
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "layout.html", pd); err != nil {
		s.logger.Printf("render %s: %v", page, err)
	}
}

func (s *Server) renderFragment(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.frag.ExecuteTemplate(w, name, data); err != nil {
		s.logger.Printf("render fragment %s: %v", name, err)
	}
}

func (s *Server) params(r *http.Request, key string) string { return r.PathValue(key) }

func paramInt(r *http.Request, key string) (int64, bool) {
	v := r.PathValue(key)
	var n int64
	_, err := fmt.Sscan(v, &n)
	return n, err == nil
}

func (s *Server) flashRedirect(w http.ResponseWriter, r *http.Request, target, msg string) {
	if msg != "" {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + "msg=" + template.URLQueryEscaper(msg)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) errorRedirect(w http.ResponseWriter, r *http.Request, target string, err error) {
	msg := "something went wrong"
	if err != nil {
		msg = err.Error()
	}
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	target += sep + "err=" + template.URLQueryEscaper(msg)
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func refererOr(r *http.Request, fallback string) string {
	ref := r.Header.Get("Referer")
	if ref == "" {
		return fallback
	}
	// Same-origin only.
	if i := strings.Index(ref, "://"); i >= 0 {
		ref = ref[i+3:]
		if j := strings.Index(ref, "/"); j >= 0 {
			ref = ref[j:]
		} else {
			return fallback
		}
	}
	if !strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") {
		return fallback
	}
	return ref
}
