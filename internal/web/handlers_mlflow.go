package web

import (
	"fmt"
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

	type MLflowChartSeries struct {
	Name   string
	Points string
	Index  int
	}

	type MLflowChart struct {
	Title   string
	Series  []MLflowChartSeries
	MinStep int64
	MaxStep int64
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
	Charts       []MLflowChart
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

						// buildMLflowChart converts metric histories into SVG polyline coordinates.
						func buildMLflowChart(
							title string,
histories map[string][]mlflow.Metric,
keys []string,
) MLflowChart {
chart := MLflowChart{Title: title}

var all []mlflow.Metric
for _, key := range keys {
	all = append(all, histories[key]...)
	}

	if len(all) == 0 {
		return chart
		}

		minStep, maxStep := all[0].Step, all[0].Step
		minValue, maxValue := all[0].Value, all[0].Value

		for _, metric := range all {
			if metric.Step < minStep {
				minStep = metric.Step
				}
				if metric.Step > maxStep {
					maxStep = metric.Step
					}
					if metric.Value < minValue {
						minValue = metric.Value
						}
						if metric.Value > maxValue {
							maxValue = metric.Value
							}
							}

							chart.MinStep = minStep
							chart.MaxStep = maxStep

							stepRange := float64(maxStep - minStep)
							valueRange := maxValue - minValue

							if stepRange == 0 {
								stepRange = 1
								}
								if valueRange == 0 {
									valueRange = 1
									}

									for index, key := range keys {
										metrics := histories[key]
										if len(metrics) == 0 {
											continue
											}

											var points []string

											for _, metric := range metrics {
												x := 40 + 560*float64(metric.Step-minStep)/stepRange
												y := 180 - 150*(metric.Value-minValue)/valueRange

												points = append(
													points,
fmt.Sprintf("%.1f,%.1f", x, y),
)
}

chart.Series = append(chart.Series, MLflowChartSeries{
Name:   key,
Points: strings.Join(points, " "),
Index:  index,
})
}

return chart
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

													// Load histories for the metrics used by the charts.
													histories := make(map[string][]mlflow.Metric)

													for _, key := range []string{
														"loss",
"loss_test",
"accuracy",
"accuracy_test",
} {
if _, exists := run.MetricValue(key); !exists {
	continue
	}

	history, err := client.GetMetricHistory(
		r.Context(),
		runID,
key,
)
if err != nil {
	view.Error = "Could not load metric history for " +
	key + ": " + err.Error()
	continue
	}

	histories[key] = history
	}

	view.Charts = []MLflowChart{
	buildMLflowChart(
		"Loss",
histories,
[]string{"loss", "loss_test"},
),
buildMLflowChart(
	"Accuracy",
histories,
[]string{"accuracy", "accuracy_test"},
),
}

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
