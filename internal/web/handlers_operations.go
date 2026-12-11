package web

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"scribbles/internal/scribbles"
	"scribbles/internal/store"
)

// OperationsView is the AI operations console payload: connectivity, the
// Kubernetes controller section, training metrics and the worker fleet.
type OperationsView struct {
	BaseURL   string
	TokenSet  bool
	PingOK    bool
	PingCode  int
	PingError string

	Cursor    int64
	CursorOK  bool
	LagSecond int64
	Applied   uint64
	Errors    uint64
	LastError string

	Workers []store.Worker
	Online  int
	Offline int

	Jobs        []store.JobRow
	RunCount    int
	MetricKeys  []string
	K8sJobs     []store.JobRow
	K8sActive   int
	Submitting  int
	Templates   []store.JobTemplate
	RouteCount  int
	K8sRouteCnt int
	Groups      []string
	Routes      map[string][]scribbles.Route

	MLflowBase  string
	LokiBase    string
	Prometheus  string
	LinkMLflow  string
	LinkLoki    string
	ScribblesUI string
}

// handleOperations renders the operations console.
func (s *Server) handleOperations(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	view := OperationsView{
		BaseURL:     s.cfg.ScribblesAPIURL,
		TokenSet:    s.cfg.ScribblesAPIToken != "",
		MLflowBase:  s.cfg.MLflowBase(),
		LokiBase:    s.cfg.LokiBase(),
		Prometheus:  s.cfg.PrometheusURL,
		LinkMLflow:  s.cfg.LinkMLflow,
		LinkLoki:    s.cfg.LinkLoki,
		ScribblesUI: s.cfg.ScribblesURL,
		RouteCount:  len(scribbles.Routes()),
	}
	for _, route := range scribbles.Routes() {
		if route.K8s {
			view.K8sRouteCnt++
		}
	}

	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	if code, err := s.scrib.Ping(pingCtx); err != nil {
		view.PingError = err.Error()
	} else {
		view.PingOK = code >= 200 && code < 300
		view.PingCode = code
	}
	cancel()

	if state, err := s.store.GetSyncState(ctx); err == nil {
		view.Cursor = state.Cursor
		view.CursorOK = state.LastSuccess != nil && *state.LastSuccess != ""
	}
	if s.jobs != nil {
		stats := s.jobs.Stats()
		view.Applied = stats.Applied
		view.Errors = stats.Errors
		view.LagSecond = stats.LagSeconds
		view.LastError = stats.LastError
	}

	workers, _ := s.store.ListWorkers(ctx)
	view.Workers = workers
	for _, wk := range workers {
		if wk.Online {
			view.Online++
		} else {
			view.Offline++
		}
	}

	jobs, _ := s.store.ListJobs(ctx, store.JobFilter{Limit: 60})
	view.Jobs = jobs
	view.RunCount = len(jobs)
	view.MetricKeys = store.ListRunMetrics(jobs)
	for _, row := range jobs {
		status := strings.ToUpper(row.Job.LastStatus)
		if status == "SUBMITTING" {
			view.Submitting++
		}
		// Kubernetes execution is visible as SUBMITTING while the controller
		// creates resources, and as gpu_demo workloads on the push path.
		if status == "SUBMITTING" || row.Job.JobType == "gpu_demo" {
			view.K8sJobs = append(view.K8sJobs, row)
		}
		if status == "RUNNING" || status == "SUBMITTING" {
			view.K8sActive++
		}
	}
	sort.SliceStable(view.K8sJobs, func(i, j int) bool {
		return view.K8sJobs[i].Job.ScribblesJobID > view.K8sJobs[j].Job.ScribblesJobID
	})
	view.Templates, _ = s.store.ListJobTemplates(ctx)
	view.Groups = scribbles.RouteGroups
	view.Routes = scribbles.RoutesByGroup(scribbles.Routes())

	s.render(w, r, "operations", "Operations", view)
}

// handleOperationRequest fires one Scribbles API route for the operations
// console and returns the response as an HTMX fragment.
func (s *Server) handleOperationRequest(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	method := strings.ToUpper(strings.TrimSpace(r.PostFormValue("method")))
	pathTemplate := strings.TrimSpace(r.PostFormValue("path"))
	if !allowedMethod(method) {
		s.renderOperationResult(w, OperationResult{Method: method, Path: pathTemplate, Error: "unsupported method"})
		return
	}
	if !strings.HasPrefix(pathTemplate, "/") || strings.Contains(pathTemplate, "://") || strings.HasPrefix(pathTemplate, "//") {
		s.renderOperationResult(w, OperationResult{Method: method, Path: pathTemplate, Error: "path must be a relative API path such as /jobs"})
		return
	}
	values := map[string]string{}
	for _, name := range scribbles.RouteParamNames(pathTemplate) {
		values[name] = r.PostFormValue("p_" + name)
	}
	path, missing := scribbles.FillRoutePath(pathTemplate, values)
	if len(missing) > 0 {
		s.renderOperationResult(w, OperationResult{
			Method: method, Path: pathTemplate,
			Error: "missing path values: " + strings.Join(missing, ", "),
		})
		return
	}

	var body []byte
	if raw := strings.TrimSpace(r.PostFormValue("body")); raw != "" {
		if !json.Valid([]byte(raw)) {
			s.renderOperationResult(w, OperationResult{Method: method, Path: path, Error: "body is not valid JSON"})
			return
		}
		body = []byte(raw)
	}
	if method == http.MethodGet {
		body = nil
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	started := time.Now()
	resp, err := s.scrib.Do(ctx, method, path, body)
	if err != nil {
		s.renderOperationResult(w, OperationResult{Method: method, Path: path, Error: err.Error()})
		return
	}
	s.renderOperationResult(w, OperationResult{
		Method:   method,
		Path:     path,
		Status:   resp.Status,
		OK:       resp.Status >= 200 && resp.Status < 300,
		Body:     prettyBody(resp.Body, resp.ContentType),
		Duration: time.Since(started).Round(time.Millisecond).String(),
	})
}

// OperationResult is the fragment payload for one fired route.
type OperationResult struct {
	Method   string
	Path     string
	Status   int
	OK       bool
	Body     string
	Duration string
	Error    string
}

func (s *Server) renderOperationResult(w http.ResponseWriter, result OperationResult) {
	s.renderFragment(w, "op_result", result)
}

func allowedMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// prettyBody formats JSON for display and leaves any other content type alone.
func prettyBody(raw []byte, contentType string) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "(empty response)"
	}
	if strings.Contains(contentType, "json") || strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			if out, err := json.MarshalIndent(v, "", "  "); err == nil {
				return string(out)
			}
		}
	}
	if len(trimmed) > 4000 {
		return trimmed[:4000] + "\n… (truncated)"
	}
	return trimmed
}

// configNumber reads a numeric job config value for the training metrics
// table. JSON numbers decode as float64, but strings and ints are accepted.
func configNumber(raw, key string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return ""
	}
	switch v := cfg[key].(type) {
	case float64:
		return strconv.FormatFloat(v, 'g', 6, 64)
	case int:
		return strconv.Itoa(v)
	case string:
		return v
	default:
		return ""
	}
}

// metricValue formats one metric, or a dash when the run has none yet.
func metricValue(snap *store.RunSnapshot, keys ...string) string {
	if snap == nil {
		return "—"
	}
	for _, key := range keys {
		if v, ok := snap.Metrics[key]; ok {
			return strconv.FormatFloat(v, 'g', 4, 64)
		}
	}
	return "—"
}
