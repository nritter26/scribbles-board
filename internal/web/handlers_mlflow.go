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
	BaseURL      string
	Experiments  []mlflow.Experiment
	ExperimentID string
	Runs         []mlflow.Run
	Run          *mlflow.Run
	Artifacts    []MLflowArtifact
	RunURL       string
	Error        string
	JobID        string
}

// defaultMLflowExperiment selects Scribbles when available.
// Otherwise, it selects the first active experiment.
func defaultMLflowExperiment(experiments []mlflow.Experiment) string {
	for _, experiment := range experiments {
		if experiment.Name == "Scribbles" &&
			experiment.LifecycleStage == "active" {
			return experiment.ID
		}
	}

	for _, experiment := range experiments {
		if experiment.LifecycleStage == "active" {
			return experiment.ID
		}
	}

	if len(experiments) > 0 {
		return experiments[0].ID
	}

	return ""
}

// handleMLflow lists recent runs or shows one run with metrics, parameters
// and artifacts. Training writes the runs; the board links and reads them.
func (s *Server) handleMLflow(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}

	base := s.cfg.MLflowBase()
	client := mlflow.New(base)

	view := MLflowView{
		BaseURL: base,
	}

	q := r.URL.Query()

	// Discover experiments before loading runs.
	experiments, err := client.SearchExperiments(r.Context(), 1000)
	if err != nil {
		view.Error = "Could not load MLflow experiments: " + err.Error()
	} else {
		view.Experiments = experiments
	}

	// Select the requested experiment, defaulting to Scribbles.
	view.ExperimentID = strings.TrimSpace(q.Get("experiment"))

	if view.ExperimentID == "" {
		view.ExperimentID = defaultMLflowExperiment(experiments)
	} else {
		found := false
		for _, experiment := range experiments {
			if experiment.ID == view.ExperimentID {
				found = true
				break
			}
		}

		if !found && view.Error == "" {
			view.Error = "The selected MLflow experiment was not found."
		}
	}

	runID := strings.TrimSpace(q.Get("run"))

	// Resolve a Scribbles job to its associated MLflow run.
	if jobID := strings.TrimSpace(q.Get("job")); jobID != "" {
		view.JobID = jobID

		if id, err := strconv.ParseInt(jobID, 10, 64); err == nil {
			if job, err := s.store.GetJobByScribblesID(r.Context(), id); err == nil &&
				job.MLFlowRunID != "" {
				runID = job.MLFlowRunID
			}
		}
	}

	if runID != "" {
		run, err := client.GetRun(r.Context(), runID)
		if err != nil {
			view.Error = err.Error()
		} else {
			sort.SliceStable(run.Metrics, func(i, j int) bool {
				return run.Metrics[i].Key < run.Metrics[j].Key
			})

			sort.SliceStable(run.Params, func(i, j int) bool {
				return run.Params[i].Key < run.Params[j].Key
			})

			view.Run = &run
			view.RunURL = client.RunURL(runID)

			// The run itself is authoritative about its experiment.
			if run.ExperimentID != "" {
				view.ExperimentID = run.ExperimentID
			}

			if artifacts, err := client.ListArtifacts(
				r.Context(),
				runID,
				"",
			); err == nil {
				for _, artifact := range artifacts {
					view.Artifacts = append(
						view.Artifacts,
						MLflowArtifact{
							Artifact: artifact,
							URL:      client.ArtifactURL(runID, artifact.Path),
						},
					)
				}
			}
		}
	} else if view.ExperimentID != "" {
		runs, err := client.SearchRuns(
			r.Context(),
			view.ExperimentID,
			100,
		)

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
	if value, ok := run.ParamValue(key); ok {
		return value
	}

	return "—"
}

// mlflowMetric renders the latest value of a metric.
func mlflowMetric(run mlflow.Run, key string) string {
	if value, ok := run.MetricValue(key); ok {
		return strconv.FormatFloat(value, 'g', 4, 64)
	}

	return "—"
}
