package web

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"scribbles/internal/mlflow"
)

// MLflowArtifact is an artifact plus its download URL.
type MLflowArtifact struct {
	mlflow.Artifact
	URL string
}

// MLflowView is the experiments page payload.
type MLflowView struct {
	BaseURL   string
	Runs      []mlflow.Run
	Run       *mlflow.Run
	Artifacts []MLflowArtifact
	RunURL    string
	Error     string
	JobID     string
}

// handleMLflow lists recent runs or shows one run with metrics, parameters and
// artifacts. Training writes the runs; the board links and reads them.
func (s *Server) handleMLflow(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	base := s.cfg.MLflowBase()
	client := mlflow.New(base)
	view := MLflowView{BaseURL: base}
	q := r.URL.Query()

	runID := strings.TrimSpace(q.Get("run"))
	if jobID := strings.TrimSpace(q.Get("job")); jobID != "" {
		view.JobID = jobID
		if id, err := strconv.ParseInt(jobID, 10, 64); err == nil {
			if job, err := s.store.GetJobByScribblesID(r.Context(), id); err == nil && job.MLFlowRunID != "" {
				runID = job.MLFlowRunID
			}
		}
	}
	if runID != "" {
		run, err := client.GetRun(r.Context(), runID)
		if err != nil {
			view.Error = err.Error()
		} else {
			sort.SliceStable(run.Metrics, func(i, j int) bool { return run.Metrics[i].Key < run.Metrics[j].Key })
			sort.SliceStable(run.Params, func(i, j int) bool { return run.Params[i].Key < run.Params[j].Key })
			view.Run = &run
			view.RunURL = client.RunURL(runID)
			if artifacts, err := client.ListArtifacts(r.Context(), runID, ""); err == nil {
				for _, a := range artifacts {
					view.Artifacts = append(view.Artifacts, MLflowArtifact{Artifact: a, URL: client.ArtifactURL(runID, a.Path)})
				}
			}
		}
	} else {
		runs, err := client.SearchRuns(r.Context(), strings.TrimSpace(q.Get("experiment")), 100)
		if err != nil {
			view.Error = err.Error()
		} else {
			for i := range runs {
				if runs[i].Name == "" {
					runs[i].Name = runs[i].ID
				}
			}
			view.Runs = runs
		}
	}
	s.render(w, r, "mlflow", "MLflow", view)
}

// mlflowParam finds a hyperparameter for the run table.
func mlflowParam(run mlflow.Run, key string) string {
	if v, ok := run.ParamValue(key); ok {
		return v
	}
	return "—"
}

// mlflowMetric renders the latest value of a metric.
func mlflowMetric(run mlflow.Run, key string) string {
	if v, ok := run.MetricValue(key); ok {
		return strconv.FormatFloat(v, 'g', 4, 64)
	}
	return "—"
}
