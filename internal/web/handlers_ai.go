package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"scribbles/internal/scribbles"
	"scribbles/internal/store"
)

var jobStatuses = []string{"QUEUED", "SUBMITTING", "RUNNING", "SUCCEEDED", "FAILED", "CANCELLED"}

func (s *Server) aiReady(w http.ResponseWriter, r *http.Request) bool {
	if !s.cfg.AI() || s.jobs == nil {
		http.NotFound(w, r)
		return false
	}
	return true
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	f := store.JobFilter{
		GroupID:  strings.TrimSpace(q.Get("group")),
		WorkerID: strings.TrimSpace(q.Get("worker")),
		Status:   strings.ToUpper(strings.TrimSpace(q.Get("status"))),
		Limit:    200,
	}
	runs, _ := s.store.ListJobs(ctx, f)
	sortKey := strings.TrimSpace(q.Get("sort"))
	switch sortKey {
	case "job":
		sort.SliceStable(runs, func(i, j int) bool { return runs[i].Job.ScribblesJobID < runs[j].Job.ScribblesJobID })
	case "status":
		sort.SliceStable(runs, func(i, j int) bool { return runs[i].Job.LastStatus < runs[j].Job.LastStatus })
	case "worker":
		sort.SliceStable(runs, func(i, j int) bool { return runs[i].Job.WorkerID < runs[j].Job.WorkerID })
	case "duration":
		sort.SliceStable(runs, func(i, j int) bool { return runDuration(runs[i]) > runDuration(runs[j]) })
	case "priority":
		sort.SliceStable(runs, func(i, j int) bool {
			if runs[i].Job.Priority == runs[j].Job.Priority {
				return runs[i].Job.ScribblesJobID > runs[j].Job.ScribblesJobID
			}
			return runs[i].Job.Priority > runs[j].Job.Priority
		})
	default:
		sortKey = "recent"
	}
	groups, _ := s.store.ListGroups(ctx)
	workers, _ := s.store.ListWorkers(ctx)
	hasActive := false
	for _, row := range runs {
		switch strings.ToUpper(row.Job.LastStatus) {
		case "QUEUED", "SUBMITTING", "RUNNING":
			hasActive = true
		}
	}
	s.render(w, r, "runs", "Runs", RunsView{
		Runs: runs, HasActive: hasActive, Groups: groups, Workers: workers,
		MetricKeys: store.ListRunMetrics(runs),
		GroupID:    f.GroupID, WorkerID: f.WorkerID, Status: f.Status, Sort: sortKey,
		AIEnabled: s.cfg.AI(),
	})
}

func (s *Server) handleCompare(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	raw := strings.TrimSpace(strings.Join(q["ids"], ","))
	var ids []int64
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil && id > 0 {
			ids = append(ids, id)
		}
		if len(ids) >= 6 {
			break
		}
	}
	all, _ := s.store.ListJobs(ctx, store.JobFilter{Limit: 100})
	selected := all
	if len(ids) > 0 {
		selected = nil
		for _, id := range ids {
			for _, row := range all {
				if row.Job.ScribblesJobID == id {
					selected = append(selected, row)
					break
				}
			}
		}
	}
	if len(selected) > 6 {
		selected = selected[:6]
	}
	if raw == "" {
		// Default to the most recent finished runs, newest first.
		var finished []store.JobRow
		for _, row := range all {
			if row.Snapshot != nil {
				finished = append(finished, row)
			}
			if len(finished) >= 6 {
				break
			}
		}
		selected = finished
	}
	keys := store.ListRunMetrics(selected)
	var chosen []int64
	for _, row := range selected {
		chosen = append(chosen, row.Job.ScribblesJobID)
	}
	sort.SliceStable(chosen, func(i, j int) bool { return chosen[i] < chosen[j] })
	s.render(w, r, "compare", "Compare runs", CompareView{
		Runs: selected, Rows: compareRows(selected, keys), Detail: detailRows(selected),
		MetricKeys: keys, All: all, AIEnabled: s.cfg.AI(),
	})
}

// formPriority reads the Board-side queue priority from the submit form.
func formPriority(r *http.Request) int {
	switch strings.ToLower(strings.TrimSpace(r.PostFormValue("priority"))) {
	case "high", "urgent", "2":
		return 2
	case "elevated", "1":
		return 1
	case "low", "-1":
		return -1
	default:
		return 0
	}
}

// jsonString marshals a value, returning "{}" for anything unencodable.
func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func runDuration(r store.JobRow) float64 {
	if r.Snapshot != nil {
		return r.Snapshot.DurationSeconds
	}
	if r.Job.StartedAt != nil && r.Job.FinishedAt != nil {
		start, err1 := time.Parse(time.RFC3339, *r.Job.StartedAt)
		end, err2 := time.Parse(time.RFC3339, *r.Job.FinishedAt)
		if err1 == nil && err2 == nil {
			return end.Sub(start).Seconds()
		}
	}
	return 0
}

func (s *Server) handleFleet(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	workers, _ := s.store.ListWorkers(ctx)
	active, _ := s.store.ListJobs(ctx, store.JobFilter{Status: "RUNNING", Limit: 100})
	queued, _ := s.store.ListJobs(ctx, store.JobFilter{Status: "QUEUED", Limit: 100})
	jobs := append(active, queued...)
	alloc := map[string][]store.JobRow{}
	for _, row := range jobs {
		worker := row.Job.WorkerID
		if worker == "" {
			worker = "unclaimed"
		}
		alloc[worker] = append(alloc[worker], row)
	}
	online := 0
	for _, w := range workers {
		if w.Online {
			online++
		}
	}
	s.render(w, r, "fleet", "Fleet", FleetView{
		Workers: workers, Alloc: alloc, Jobs: jobs, Online: online,
		Offline: len(workers) - online, AIEnabled: s.cfg.AI(),
	})
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	models, _ := s.store.ListModels(ctx)
	runs, _ := s.store.ListJobs(ctx, store.JobFilter{Limit: 100})
	docs, _ := s.store.ListDocs(ctx, nil, true)
	s.render(w, r, "models", "Models", ModelsView{
		Models: models, Runs: runs, Docs: docs, AIEnabled: s.cfg.AI(),
	})
}

func (s *Server) handleModelCreate(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	target := "/models"
	ctx := r.Context()
	m := store.Model{
		Name:        strings.TrimSpace(r.PostFormValue("name")),
		Version:     strings.TrimSpace(r.PostFormValue("version")),
		MLFlowURL:   strings.TrimSpace(r.PostFormValue("mlflow_url")),
		ArtifactURI: strings.TrimSpace(r.PostFormValue("artifact_uri")),
	}
	m.SourceJobID = formInt64(r, "source_job_id")
	m.NotesDocID = formInt64(r, "notes_doc_id")
	if _, err := s.store.CreateModel(ctx, m); err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	s.flashRedirect(w, r, target, "Model version saved")
}

// handleModelPromote marks a version as production and archives the rest of
// that model. Promoting an older version is the rollback path.
func (s *Server) handleModelPromote(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	id, ok := paramInt(r, "id")
	if !ok {
		s.errorRedirect(w, r, "/models", errors.New("bad model id"))
		return
	}
	m, err := s.store.PromoteModel(r.Context(), id)
	if err != nil {
		s.errorRedirect(w, r, "/models", err)
		return
	}
	s.flashRedirect(w, r, "/models", m.Name+" "+m.Version+" is now production; earlier versions were archived")
}

// handleModelArchive retires a version while keeping its provenance.
func (s *Server) handleModelArchive(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	id, ok := paramInt(r, "id")
	if !ok {
		s.errorRedirect(w, r, "/models", errors.New("bad model id"))
		return
	}
	m, err := s.store.ArchiveModel(r.Context(), id)
	if err != nil {
		s.errorRedirect(w, r, "/models", err)
		return
	}
	s.flashRedirect(w, r, "/models", m.Name+" "+m.Version+" archived")
}

// jobForItem resolves the scheduler job behind a card.
func (s *Server) jobForItem(r *http.Request) (store.Item, store.JobInfo, error) {
	id, ok := paramInt(r, "id")
	if !ok {
		return store.Item{}, store.JobInfo{}, errors.New("bad item id")
	}
	it, err := s.store.GetItem(r.Context(), id)
	if err != nil {
		return it, store.JobInfo{}, err
	}
	if it.Job == nil {
		return it, store.JobInfo{}, errors.New("card is not linked to a job")
	}
	return it, *it.Job, nil
}

func (s *Server) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	target := refererOr(r, "/runs")
	_, job, err := s.jobForItem(r)
	if err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	if err := s.scrib.Cancel(r.Context(), job.ScribblesJobID); err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	_ = s.store.SetJobStatus(r.Context(), job.ScribblesJobID, "CANCELLED")
	s.flashRedirect(w, r, target, "Cancel requested for job #"+strconv.FormatInt(job.ScribblesJobID, 10))
}

func (s *Server) handleJobRetry(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	target := refererOr(r, "/runs")
	_, job, err := s.jobForItem(r)
	if err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	if err := s.scrib.Retry(r.Context(), job.ScribblesJobID); err == nil {
		_ = s.store.SetJobStatus(r.Context(), job.ScribblesJobID, "QUEUED")
		s.flashRedirect(w, r, target, "Retry requested for job #"+strconv.FormatInt(job.ScribblesJobID, 10))
		return
	} else if !missingEndpoint(err) {
		s.errorRedirect(w, r, target, err)
		return
	}
	// The current API has no /retry route. Resubmit the stored config instead
	// so the action still does the useful thing.
	var cfg map[string]any
	_ = json.Unmarshal([]byte(job.Config), &cfg)
	jobType := job.JobType
	if jobType == "" {
		if v, ok := cfg["type"].(string); ok {
			jobType = v
		}
	}
	payload := buildSubmitPayload(jobType, "", cfg, nil)
	newJob, err := s.scrib.Submit(r.Context(), payload)
	if err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	if newJob.ID > 0 {
		_ = s.jobs.Track(r.Context(), newJob)
	}
	s.flashRedirect(w, r, target, "Re-submitted as job #"+strconv.FormatInt(newJob.ID, 10)+" (the API has no retry route)")
}

func (s *Server) handleJobSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	target := "/runs"
	name := strings.TrimSpace(r.PostFormValue("template"))
	title := strings.TrimSpace(r.PostFormValue("title"))
	raw := strings.TrimSpace(r.PostFormValue("config"))
	if name == "" {
		s.errorRedirect(w, r, target, errors.New("choose or name a job template"))
		return
	}
	var cfg map[string]any
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			s.errorRedirect(w, r, target, errors.New("config must be a JSON object"))
			return
		}
	}
	payload := buildSubmitPayload(name, r.PostFormValue("target"), cfg, jobRequirementsForm(r))
	job, err := s.scrib.Submit(ctx, payload)
	if err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	if r.PostFormValue("save_template") != "" && raw != "" {
		_ = s.store.SaveJobTemplate(ctx, store.JobTemplate{
			Name: name, Config: raw, Priority: formPriority(r),
			Target:       normalizeExecutionTarget(r.PostFormValue("target")),
			Requirements: jsonString(jobRequirementsForm(r)),
		})
	}
	// Show the job on the board immediately; the poll loop keeps it up to date
	// from here.
	if job.ID > 0 {
		if job.Title == "" {
			job.Title = title
		}
		if err := s.jobs.Track(ctx, job); err != nil {
			s.logger.Printf("submit: track job #%d: %v", job.ID, err)
		}
		if p := formPriority(r); p != 0 {
			if err := s.store.SetJobPriority(ctx, job.ID, p); err != nil {
				s.logger.Printf("submit: priority job #%d: %v", job.ID, err)
			}
		}
	}
	msg := "Submitted " + name
	if job.ID > 0 {
		msg += " as job #" + strconv.FormatInt(job.ID, 10)
	}
	if payload["execution_target"] == "kubernetes" {
		msg += " on the Kubernetes path"
	}
	s.flashRedirect(w, r, target, msg)
}

// expandSweep builds the cartesian product of a parameter grid, capped at 50
// combinations so one form cannot submit thousands of jobs.
func expandSweep(base map[string]any, grid map[string][]any) ([]map[string]any, []string, error) {
	keys := make([]string, 0, len(grid))
	for k, vals := range grid {
		if len(vals) == 0 {
			return nil, nil, fmt.Errorf("grid parameter %q has no values", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	start := map[string]any{}
	for k, v := range base {
		start[k] = v
	}
	combos := []map[string]any{}
	var build func(i int, cur map[string]any)
	build = func(i int, cur map[string]any) {
		if len(combos) >= 50 {
			return
		}
		if i == len(keys) {
			combos = append(combos, cur)
			return
		}
		for _, v := range grid[keys[i]] {
			next := map[string]any{}
			for k, val := range cur {
				next[k] = val
			}
			next[keys[i]] = v
			build(i+1, next)
		}
	}
	build(0, start)
	if len(combos) == 0 {
		combos = []map[string]any{start}
	}
	return combos, keys, nil
}

// normalizeExecutionTarget accepts the form values used by the submit forms
// and returns the API enum: "worker" for HTTP pull workers, "kubernetes" for
// the controller path, or "" when the scheduler default applies.
// missingEndpoint reports whether an API error is a 404/405, used to fall back
// when an optional route is absent.
func missingEndpoint(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, " 404 ") || strings.Contains(msg, " 405 ")
}

func normalizeExecutionTarget(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "pull", "worker", "pull-worker", "api":
		return "worker"
	case "k8s", "kubernetes", "controller":
		return "kubernetes"
	default:
		return ""
	}
}

// jobRequirementsForm reads the optional scheduling requirements. The API
// rejects unknown keys, so only the documented fields are sent.
func jobRequirementsForm(r *http.Request) map[string]any {
	out := map[string]any{}
	if v := strings.ToLower(strings.TrimSpace(r.PostFormValue("accelerator"))); v == "cpu" || v == "cuda" {
		out["accelerator"] = v
	}
	for _, key := range []string{"min_memory_mb", "min_vram_mb"} {
		if v := strings.TrimSpace(r.PostFormValue(key)); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				out[key] = n
			}
		}
	}
	if v := splitTags(r.PostFormValue("platforms")); len(v) > 0 {
		out["platforms"] = v
	}
	if v := splitTags(r.PostFormValue("architectures")); len(v) > 0 {
		out["architectures"] = v
	}
	return out
}

// buildSubmitPayload matches POST /jobs: the workload type lives inside
// config, requirements are top level and execution_target is the API enum.
func buildSubmitPayload(jobType, target string, cfg map[string]any, requirements map[string]any) map[string]any {
	body := map[string]any{}
	for k, v := range cfg {
		body[k] = v
	}
	if jobType != "" {
		body["type"] = jobType
	}
	payload := map[string]any{"config": body}
	if len(requirements) > 0 {
		payload["requirements"] = requirements
	}
	if v := normalizeExecutionTarget(target); v != "" {
		payload["execution_target"] = v
	}
	return payload
}

func splitTags(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// handleJobSweep expands a parameter grid into one job per combination and
// submits them under a single group, which becomes one board card.
func (s *Server) handleJobSweep(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	target := "/runs"
	jobType := strings.TrimSpace(r.PostFormValue("type"))
	if jobType == "" {
		s.errorRedirect(w, r, target, errors.New("job type is required"))
		return
	}
	var base map[string]any
	if raw := strings.TrimSpace(r.PostFormValue("config")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &base); err != nil {
			s.errorRedirect(w, r, target, errors.New("base config must be a JSON object"))
			return
		}
	}
	var grid map[string][]any
	if raw := strings.TrimSpace(r.PostFormValue("grid")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &grid); err != nil {
			s.errorRedirect(w, r, target, errors.New("grid must be a JSON object of arrays"))
			return
		}
	}
	combos, keys, err := expandSweep(base, grid)
	if err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	groupID := "sweep-" + time.Now().UTC().Format("20060102-150405")
	groupName := strings.TrimSpace(r.PostFormValue("group_name"))
	if groupName == "" {
		groupName = jobType + " sweep"
	}
	prefix := strings.TrimSpace(r.PostFormValue("title"))
	if prefix == "" {
		prefix = groupName
	}
	if _, err := s.store.EnsureGroupCard(ctx, s.aiProject.ID, groupID, groupName,
		fmt.Sprintf("%d jobs from %s", len(combos), strings.Join(keys, ", "))); err != nil {
		s.errorRedirect(w, r, target, err)
		return
	}
	submitted, failed := 0, 0
	var lastErr error
	for i, cfg := range combos {
		title := fmt.Sprintf("%s %d/%d", prefix, i+1, len(combos))
		payload := buildSubmitPayload(jobType, r.PostFormValue("target"), cfg, jobRequirementsForm(r))
		job, err := s.scrib.Submit(ctx, payload)
		if err != nil {
			failed++
			lastErr = err
			continue
		}
		if job.ID > 0 {
			if job.Title == "" {
				job.Title = title
			}
			job.GroupID = groupID
			if err := s.jobs.Track(ctx, job); err != nil {
				s.logger.Printf("sweep: track job #%d: %v", job.ID, err)
			}
		}
		submitted++
	}
	if submitted == 0 {
		s.errorRedirect(w, r, target, lastErr)
		return
	}
	msg := fmt.Sprintf("Sweep %s: %d jobs submitted", groupID, submitted)
	if failed > 0 {
		msg += fmt.Sprintf(", %d failed", failed)
	}
	s.flashRedirect(w, r, target, msg)
}

// handleGroupNotesDoc links a sweep group to a write-up doc.
func (s *Server) handleGroupNotesDoc(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	id, ok := paramInt(r, "id")
	if !ok {
		http.NotFound(w, r)
		return
	}
	it, err := s.store.GetItem(r.Context(), id)
	if err != nil || it.Kind != "group" {
		http.NotFound(w, r)
		return
	}
	g, err := s.store.GetGroupByItem(r.Context(), id)
	if err != nil {
		s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
		return
	}
	if err := s.store.SetGroupNotesDoc(r.Context(), g.GroupID, formInt64(r, "notes_doc_id")); err != nil {
		s.errorRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), err)
		return
	}
	s.flashRedirect(w, r, "/items/"+strconv.FormatInt(id, 10), "Group notes doc updated")
}

// --- JSON API -------------------------------------------------------------

func (s *Server) apiJobs(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.AI() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "ai mode is disabled"})
		return
	}
	q := r.URL.Query()
	f := store.JobFilter{
		GroupID:  strings.TrimSpace(q.Get("group")),
		WorkerID: strings.TrimSpace(q.Get("worker")),
		Status:   strings.ToUpper(strings.TrimSpace(q.Get("status"))),
		Limit:    200,
	}
	jobs, err := s.store.ListJobs(r.Context(), f)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) apiRuns(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.AI() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "ai mode is disabled"})
		return
	}
	runs, err := s.store.ListJobs(r.Context(), store.JobFilter{Limit: 200})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "metrics": store.ListRunMetrics(runs)})
}

func (s *Server) apiWorkers(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.AI() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "ai mode is disabled"})
		return
	}
	workers, err := s.store.ListWorkers(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workers": workers})
}

func (s *Server) apiModels(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.AI() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "ai mode is disabled"})
		return
	}
	models, err := s.store.ListModels(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

func (s *Server) apiSync(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.AI() || s.jobs == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "ai mode is disabled"})
		return
	}
	state, _ := s.store.GetSyncState(r.Context())
	stats := s.jobs.Stats()
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":           "ai",
		"project":        s.aiProject.Key,
		"cursor":         stats.Cursor,
		"events_applied": stats.Applied,
		"errors":         stats.Errors,
		"last_sync":      stats.LastSync,
		"lag_seconds":    stats.LagSeconds,
		"last_error":     stats.LastError,
		"stored_cursor":  state.Cursor,
	})
}

// jobPanelData builds the link set for the item page.
func (s *Server) jobPanelData(it store.Item) scribbles.Links {
	if it.Job == nil {
		return scribbles.Links{}
	}
	return s.jobLinks(*it.Job)
}

// handleJobWriteup creates a doc from a finished job, pre-filled with the
// config, metrics and links. This is the "run write-up from a card" action.
func (s *Server) handleJobWriteup(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	it, job, err := s.jobForItem(r)
	if err != nil {
		s.errorRedirect(w, r, refererOr(r, "/runs"), err)
		return
	}
	links := s.jobLinks(job)
	var b strings.Builder
	fmt.Fprintf(&b, "## Run #%d · %s\n\n", job.ScribblesJobID, it.Title)
	fmt.Fprintf(&b, "- **Type:** `%s`\n", dash(job.JobType))
	fmt.Fprintf(&b, "- **Status:** %s\n", strings.ToUpper(job.LastStatus))
	fmt.Fprintf(&b, "- **Worker:** `%s`\n", dash(job.WorkerID))
	fmt.Fprintf(&b, "- **Accelerator:** %s\n", dash(job.Accelerator))
	if job.GroupID != "" {
		fmt.Fprintf(&b, "- **Group:** `%s`\n", job.GroupID)
	}
	if job.MLFlowRunID != "" {
		fmt.Fprintf(&b, "- **MLflow run:** `%s`\n", job.MLFlowRunID)
	}
	if job.GitCommit != "" {
		fmt.Fprintf(&b, "- **Git commit:** `%s`\n", job.GitCommit)
	}
	if job.Seed != "" {
		fmt.Fprintf(&b, "- **Seed:** `%s`\n", job.Seed)
	}
	if job.StartedAt != nil {
		fmt.Fprintf(&b, "- **Started:** %s\n", *job.StartedAt)
	}
	if job.FinishedAt != nil {
		fmt.Fprintf(&b, "- **Finished:** %s\n", *job.FinishedAt)
	}
	if snap, err := s.store.GetRunSnapshot(ctx, job.ScribblesJobID); err == nil {
		if snap.Hardware != "" {
			fmt.Fprintf(&b, "- **Hardware:** %s\n", snap.Hardware)
		}
		if snap.DurationSeconds > 0 {
			fmt.Fprintf(&b, "- **Duration:** %s\n", durationString(snap.DurationSeconds))
		}
	}
	b.WriteString("\n### Findings\n\n_What did this run tell us?_\n\n")
	if snap, err := s.store.GetRunSnapshot(ctx, job.ScribblesJobID); err == nil && len(snap.Metrics) > 0 {
		b.WriteString("### Metrics\n\n| metric | value |\n| --- | --- |\n")
		keys := make([]string, 0, len(snap.Metrics))
		for k := range snap.Metrics {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "| %s | %s |\n", k, strconv.FormatFloat(snap.Metrics[k], 'g', 6, 64))
		}
		b.WriteString("\n")
	}
	var linkLines []string
	if links.MLflow != "" {
		linkLines = append(linkLines, "- [MLflow run]("+links.MLflow+")")
	}
	if links.Grafana != "" {
		linkLines = append(linkLines, "- [Grafana dashboard]("+links.Grafana+")")
	}
	if links.Loki != "" {
		linkLines = append(linkLines, "- [Loki logs]("+links.Loki+")")
	}
	if len(linkLines) > 0 {
		b.WriteString("### Links\n\n" + strings.Join(linkLines, "\n") + "\n")
	}
	doc, err := s.store.CreateDoc(ctx, store.DocInput{
		ProjectID: it.ProjectID,
		Title:     "Run write-up · #" + strconv.FormatInt(job.ScribblesJobID, 10) + " " + it.Title,
		Body:      b.String(),
	})
	if err != nil {
		s.errorRedirect(w, r, refererOr(r, "/runs"), err)
		return
	}
	s.refreshTitles(ctx)
	s.flashRedirect(w, r, "/docs/"+strconv.FormatInt(doc.ID, 10), "Write-up created")
}

func durationString(secs float64) string {
	if secs < 60 {
		return strconv.Itoa(int(secs)) + "s"
	}
	if secs < 3600 {
		return strconv.Itoa(int(secs/60)) + "m"
	}
	return strconv.FormatFloat(secs/3600, 'f', 1, 64) + "h"
}
