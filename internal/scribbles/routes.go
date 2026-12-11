package scribbles

import "strings"

// Param is one path placeholder in a route template. The operations console
// renders one input per parameter and substitutes the escaped value before
// sending the request.
type Param struct {
	Name string
}

// Route describes one Scribbles Cloud API endpoint. The catalog mirrors the
// FastAPI routers in the Scribbles API exactly, so the board can fire every
// route it exposes.
type Route struct {
	Group   string
	Method  string
	Path    string
	Summary string
	// Body is a sample JSON body for write routes. It is prefilled in the
	// console and may be edited before sending.
	Body string
	// Params are the path placeholders, in order of appearance.
	Params []Param
	// K8s marks routes that belong to the Kubernetes execution section.
	K8s bool
}

// RouteGroups is the display order of the route groups.
var RouteGroups = []string{"Jobs", "Workers", "Kubernetes"}

// Routes returns the full Scribbles API catalog.
func Routes() []Route {
	return []Route{
		// Jobs. These routes are not token protected in the API.
		{Group: "Jobs", Method: "GET", Path: "/jobs", Summary: "List jobs. Filters: job_status, limit (1-200), offset."},
		{Group: "Jobs", Method: "POST", Path: "/jobs", Summary: "Submit a job. The workload type is inside config; requirements and execution_target are optional.",
			Body: `{"config":{"type":"mnist_mlp","epochs":2,"batch_size":64,"learning_rate":0.001,"hidden_size":128},"requirements":{"accelerator":"cpu","min_memory_mb":512},"execution_target":"worker"}`},
		{Group: "Jobs", Method: "GET", Path: "/jobs/{job_id}", Summary: "Inspect one job, including status, attempt, error and mlflow_run_id.", Params: []Param{{Name: "job_id"}}},
		{Group: "Jobs", Method: "POST", Path: "/jobs/{job_id}/cancel", Summary: "Cancel a QUEUED or active job. Cancellation is terminal.", Params: []Param{{Name: "job_id"}}},
		{Group: "Jobs", Method: "GET", Path: "/jobs/{job_id}/metrics", Summary: "Read the metric history. Filters: key, after_id, limit (1-5000).", Params: []Param{{Name: "job_id"}}},

		// Worker protocol. These routes require WORKER_TOKEN.
		{Group: "Workers", Method: "GET", Path: "/workers", Summary: "List registered workers with platform, runtime, capabilities and status."},
		{Group: "Workers", Method: "POST", Path: "/workers/register", Summary: "Register a worker and advertise its capabilities. Requires WORKER_TOKEN.",
			Body: `{"worker_id":"board-console","platform":"linux","architecture":"amd64","runtime":"python","agent_version":"0.1","max_concurrent_jobs":1,"available_memory_mb":2048,"capabilities":{"job_types":["fake"],"accelerators":["cpu"]},"metadata":{}}`},
		{Group: "Workers", Method: "GET", Path: "/workers/{worker_id}", Summary: "Inspect one worker.", Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/heartbeat", Summary: "Send available memory and VRAM. 204 on success.",
			Body: `{"available_memory_mb":2048,"available_vram_mb":0}`, Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/claim", Summary: "Claim the next compatible job; 204 when the queue is empty.", Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "GET", Path: "/workers/{worker_id}/jobs", Summary: "List the jobs assigned to a worker.", Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "GET", Path: "/workers/{worker_id}/capacity", Summary: "Inspect job slots, memory/VRAM reservations and schedulable capacity.", Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "GET", Path: "/workers/{worker_id}/jobs/{job_id}/status", Summary: "Read the scheduler state of one assigned job.", Params: []Param{{Name: "worker_id"}, {Name: "job_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/jobs/{job_id}/metrics", Summary: "Report metric points for a running job. 204 on success.",
			Body:   `{"metrics":[{"key":"train_loss","step":1,"value":1.09},{"key":"train_acc","step":1,"value":0.78}]}`,
			Params: []Param{{Name: "worker_id"}, {Name: "job_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/jobs/{job_id}/complete", Summary: "Report a successful execution.", Params: []Param{{Name: "worker_id"}, {Name: "job_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/jobs/{job_id}/fail", Summary: "Report a failure; the retry policy applies.",
			Body: `{"error":"worker stopped"}`, Params: []Param{{Name: "worker_id"}, {Name: "job_id"}}},

		// Kubernetes execution path.
		{Group: "Kubernetes", Method: "GET", Path: "/jobs", Summary: "Controller jobs appear as SUBMITTING while resources are created. Filter with job_status=SUBMITTING.", K8s: true},
		{Group: "Kubernetes", Method: "POST", Path: "/jobs", Summary: "Submit a Kubernetes job: the controller claims it and creates a Kubernetes Job.", K8s: true,
			Body: `{"config":{"type":"mnist_mlp","epochs":2,"batch_size":64,"learning_rate":0.001,"hidden_size":128},"requirements":{"accelerator":"cuda","min_vram_mb":512},"execution_target":"kubernetes"}`},
		{Group: "Kubernetes", Method: "POST", Path: "/jobs/{job_id}/cancel", Summary: "Cancel a Kubernetes job; the reconciler removes its resources.", K8s: true, Params: []Param{{Name: "job_id"}}},
	}
}

// RouteParamNames returns the placeholder names in a path template.
func RouteParamNames(path string) []string {
	var out []string
	for {
		open := strings.Index(path, "{")
		if open < 0 {
			return out
		}
		end := strings.Index(path[open:], "}")
		if end < 0 {
			return out
		}
		out = append(out, path[open+1:open+end])
		path = path[open+end+1:]
	}
}

// FillRoutePath substitutes "{name}" placeholders with escaped values. Missing
// values leave the placeholder in place so the caller can reject the request.
func FillRoutePath(template string, values map[string]string) (string, []string) {
	path := template
	var missing []string
	for _, name := range RouteParamNames(template) {
		value := strings.TrimSpace(values[name])
		if value == "" {
			missing = append(missing, name)
			continue
		}
		path = strings.ReplaceAll(path, "{"+name+"}", pathEscape(value))
	}
	return path, missing
}

func pathEscape(v string) string {
	// Workers and jobs are simple identifiers; escape everything that would
	// change the meaning of the path.
	replacer := strings.NewReplacer(
		"%", "%25", "/", "%2F", "?", "%3F", "#", "%23", " ", "%20",
	)
	return replacer.Replace(v)
}

// RoutesByGroup keeps catalog order and skips empty groups.
func RoutesByGroup(routes []Route) map[string][]Route {
	out := map[string][]Route{}
	for _, r := range routes {
		out[r.Group] = append(out[r.Group], r)
	}
	return out
}
