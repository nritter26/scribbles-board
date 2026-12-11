package scribbles

import "strings"

// Param is one path placeholder in a route template. The operations console
// renders one input per parameter and substitutes the escaped value before
// sending the request.
type Param struct {
	Name string
}

// Route describes one Scribbles Cloud API endpoint. The catalog is the list
// rendered on the Operations page; it mirrors the public API documentation so
// the board can fire every route instead of only the three job actions.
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
var RouteGroups = []string{"Jobs", "Workers", "Events", "Health", "Kubernetes"}

// Routes returns the full Scribbles API catalog.
func Routes() []Route {
	return []Route{
		// Jobs.
		{Group: "Jobs", Method: "GET", Path: "/jobs", Summary: "List jobs, optionally filtered with ?status=, ?updated_after= and ?group_id=."},
		{Group: "Jobs", Method: "POST", Path: "/jobs", Summary: "Submit a job. Use execution_target to pick the pull-worker or Kubernetes path.",
			Body: `{"type":"mnist_mlp","title":"mnist test","config":{"epochs":2,"batch_size":64,"learning_rate":0.001,"hidden_size":128},"execution_target":"pull"}`},
		{Group: "Jobs", Method: "GET", Path: "/jobs/{job_id}", Summary: "Inspect one job, including its state and reported metrics.", Params: []Param{{Name: "job_id"}}},
		{Group: "Jobs", Method: "POST", Path: "/jobs/{job_id}/cancel", Summary: "Cancel a queued or running job. Cancellation is terminal.", Body: `{}`, Params: []Param{{Name: "job_id"}}},
		{Group: "Jobs", Method: "POST", Path: "/jobs/{job_id}/retry", Summary: "Queue a failed job for another attempt.", Body: `{}`, Params: []Param{{Name: "job_id"}}},
		{Group: "Jobs", Method: "GET", Path: "/jobs/{job_id}/metrics", Summary: "Read the metric history reported for a job.", Params: []Param{{Name: "job_id"}}},

		// Workers.
		{Group: "Workers", Method: "GET", Path: "/workers", Summary: "List every registered worker with its advertised capabilities."},
		{Group: "Workers", Method: "POST", Path: "/workers/register", Summary: "Register a worker and advertise its capabilities.",
			Body: `{"worker_id":"board-console","platform":"linux","architecture":"amd64","job_types":["fake"],"accelerators":["cpu"],"memory_mb":2048,"available_memory_mb":2048,"max_concurrent_jobs":1}`},
		{Group: "Workers", Method: "GET", Path: "/workers/{worker_id}", Summary: "Inspect one worker.", Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/heartbeat", Summary: "Send a heartbeat for a worker.", Body: `{}`, Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/claim", Summary: "Claim the next compatible job for a worker.", Body: `{}`, Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "GET", Path: "/workers/{worker_id}/jobs", Summary: "List the jobs assigned to a worker.", Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "GET", Path: "/workers/{worker_id}/capacity", Summary: "Inspect job slots, memory and VRAM reservations and schedulable capacity.", Params: []Param{{Name: "worker_id"}}},
		{Group: "Workers", Method: "GET", Path: "/workers/{worker_id}/jobs/{job_id}/status", Summary: "Ask for the scheduler state of one assigned job.", Params: []Param{{Name: "worker_id"}, {Name: "job_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/jobs/{job_id}/metrics", Summary: "Report epoch or step metrics for a running job.",
			Body:   `{"metrics":{"train_loss":1.09,"train_acc":0.78,"test_loss":1.08,"test_acc":0.79}}`,
			Params: []Param{{Name: "worker_id"}, {Name: "job_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/jobs/{job_id}/complete", Summary: "Report a successful execution.", Body: `{}`, Params: []Param{{Name: "worker_id"}, {Name: "job_id"}}},
		{Group: "Workers", Method: "POST", Path: "/workers/{worker_id}/jobs/{job_id}/fail", Summary: "Report a failed execution so the retry policy applies.",
			Body: `{"error":"worker stopped"}`, Params: []Param{{Name: "worker_id"}, {Name: "job_id"}}},

		// Events and health.
		{Group: "Events", Method: "GET", Path: "/events", Summary: "Read the ordered event outbox after a cursor (?after=)."},
		{Group: "Health", Method: "GET", Path: "/healthz", Summary: "Check that the Scribbles API is reachable."},

		// Kubernetes execution path.
		{Group: "Kubernetes", Method: "GET", Path: "/jobs", Summary: "Controller-submitted jobs carry SUBMITTING while resources are created; filter the list to see them.", K8s: true},
		{Group: "Kubernetes", Method: "POST", Path: "/jobs", Summary: "Submit a Kubernetes job: the controller claims it and creates a Kubernetes Job.", K8s: true,
			Body: `{"type":"mnist_mlp","title":"mnist k8s","execution_target":"k8s","requirements":{"accelerator":"cuda","min_vram_mb":512},"config":{"epochs":2,"batch_size":64,"learning_rate":0.001,"hidden_size":128}}`},
		{Group: "Kubernetes", Method: "POST", Path: "/jobs/{job_id}/cancel", Summary: "Cancel a Kubernetes job; the reconciler removes its resources.", Body: `{}`, K8s: true, Params: []Param{{Name: "job_id"}}},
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
		"/", "%2F", "?", "%3F", "#", "%23", " ", "%20", "%", "%25",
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
