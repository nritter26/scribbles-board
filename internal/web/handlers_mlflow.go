package web

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	"scribbles/internal/mlflow"
)

// MLflowArtifact is an artifact plus its download URL.
type MLflowArtifact struct {
	mlflow.Artifact
	URL string
}

// MLflowChartSeries is one plotted metric line.
type MLflowChartSeries struct {
	Name   string
	Points string
	Index  int
	Dots   []MLflowChartPoint
}

// MLflowChartPoint is one rendered data point marker. Label is the hover
// tooltip: metric, step and value.
type MLflowChartPoint struct {
	X     float64
	Y     float64
	Step  int64
	Value float64
	Label string
}

// MLflowChartTick is one axis label with its SVG position.
type MLflowChartTick struct {
	Label string
	X     float64
	Y     float64
}

// MLflowChart is a sized, gridded SVG chart for one run's metric history.
type MLflowChart struct {
	Title   string
	Series  []MLflowChartSeries
	MinStep int64
	MaxStep int64
	XTicks  []MLflowChartTick
	YTicks  []MLflowChartTick
	Grid    []float64
	HasData bool
}

// Chart plot area inside the 640x230 SVG viewBox. The left gutter holds the
// value labels and the bottom gutter holds the step labels.
const (
	chartLeft   = 58.0
	chartRight  = 616.0
	chartTop    = 18.0
	chartBottom = 190.0
)

// formatMetricValue keeps tick labels short across loss and accuracy scales.
func formatMetricValue(v float64) string {
	abs := math.Abs(v)
	switch {
	case abs == 0:
		return "0"
	case abs >= 1000:
		return strconv.FormatFloat(v, 'f', 0, 64)
	case abs >= 10:
		return strconv.FormatFloat(v, 'f', 1, 64)
	case abs >= 1:
		return strconv.FormatFloat(v, 'f', 2, 64)
	case abs >= 0.01:
		return strconv.FormatFloat(v, 'f', 3, 64)
	default:
		return strconv.FormatFloat(v, 'g', 3, 64)
	}
}

// niceTicks builds a rounded value scale with about count intervals.
func niceTicks(min, max float64, count int) []float64 {
	if count < 1 {
		count = 4
	}
	if max < min {
		min, max = max, min
	}
	if max == min {
		span := math.Abs(max) * 0.1
		if span == 0 {
			span = 1
		}
		min, max = min-span, max+span
	}
	raw := (max - min) / float64(count)
	magnitude := math.Pow(10, math.Floor(math.Log10(raw)))
	normalized := raw / magnitude
	var step float64
	switch {
	case normalized <= 1:
		step = magnitude
	case normalized <= 2:
		step = 2 * magnitude
	case normalized <= 5:
		step = 5 * magnitude
	default:
		step = 10 * magnitude
	}
	start := math.Floor(min/step) * step
	end := math.Ceil(max/step) * step
	var ticks []float64
	for v := start; v <= end+step/2; v += step {
		ticks = append(ticks, math.Round(v/step)*step)
	}
	return ticks
}

// MLflowOverlayRun is one comparison run shown in the overlay legend.
type MLflowOverlayRun struct {
	ID    string
	Label string
}

// MLflowView is the experiments page payload.
type MLflowView struct {
	BaseURL       string
	Experiments   []mlflow.Experiment
	ExperimentID  string
	Runs          []mlflow.Run
	Run           *mlflow.Run
	Artifacts     []MLflowArtifact
	RunURL        string
	Error         string
	JobID         string
	Charts        []MLflowChart
	OverlayParam  string
	OverlayRuns   []MLflowOverlayRun
	OverlayCharts []MLflowChart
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

// chartSeriesInput is one named metric history to plot.
type chartSeriesInput struct {
	Name    string
	Metrics []mlflow.Metric
}

// buildMLflowChart converts one run's metric histories into chart series.
func buildMLflowChart(
	title string,
	histories map[string][]mlflow.Metric,
	keys []string,
) MLflowChart {
	inputs := make([]chartSeriesInput, 0, len(keys))
	for _, key := range keys {
		if len(histories[key]) > 0 {
			inputs = append(inputs, chartSeriesInput{Name: key, Metrics: histories[key]})
		}
	}
	return buildChart(title, inputs)
}

// buildChart lays out a chart from an arbitrary list of named series. The
// overlay view passes one series per run and metric, so the single-run and
// comparison charts share the same axes, grid and tooltip code.
func buildChart(title string, inputs []chartSeriesInput) MLflowChart {
	chart := MLflowChart{Title: title}

	var all []mlflow.Metric
	for _, input := range inputs {
		all = append(all, input.Metrics...)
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
	chart.HasData = true

	stepRange := float64(maxStep - minStep)
	if stepRange == 0 {
		stepRange = 1
	}

	// A rounded value scale keeps the axis readable for both losses below 1
	// and accuracy percentages.
	valueTicks := niceTicks(minValue, maxValue, 4)
	yMin, yMax := valueTicks[0], valueTicks[len(valueTicks)-1]
	valueRange := yMax - yMin
	if valueRange == 0 {
		valueRange = 1
	}
	for _, tick := range valueTicks {
		y := chartBottom - (tick-yMin)/valueRange*(chartBottom-chartTop)
		chart.YTicks = append(chart.YTicks, MLflowChartTick{
			Label: formatMetricValue(tick), X: chartLeft - 8, Y: y + 3.5,
		})
		chart.Grid = append(chart.Grid, y)
	}

	// X axis: show at most five evenly spaced steps, always including the
	// first and last one.
	tickCount := 4
	if maxStep-minStep <= 4 {
		tickCount = int(maxStep - minStep)
	}
	for i := 0; i <= tickCount; i++ {
		step := minStep
		if tickCount > 0 {
			step = minStep + int64(math.Round(float64(maxStep-minStep)*float64(i)/float64(tickCount)))
		}
		x := chartLeft + float64(step-minStep)/stepRange*(chartRight-chartLeft)
		chart.XTicks = append(chart.XTicks, MLflowChartTick{
			Label: "Step " + strconv.FormatInt(step, 10),
			X:     x,
			Y:     chartBottom + 20,
		})
	}

	for index, input := range inputs {
		var points []string
		series := MLflowChartSeries{Name: input.Name, Index: index}
		for _, metric := range input.Metrics {
			x := chartLeft + float64(metric.Step-minStep)/stepRange*(chartRight-chartLeft)
			y := chartBottom - (metric.Value-yMin)/valueRange*(chartBottom-chartTop)
			points = append(points, fmt.Sprintf("%.1f,%.1f", x, y))
			if len(input.Metrics) <= 120 {
				series.Dots = append(series.Dots, MLflowChartPoint{
					X: x, Y: y, Step: metric.Step, Value: metric.Value,
					Label: input.Name + " · step " + strconv.FormatInt(metric.Step, 10) +
						" · " + formatMetricValue(metric.Value),
				})
			}
		}
		series.Points = strings.Join(points, " ")
		chart.Series = append(chart.Series, series)
	}

	return chart
}

// overlayRun is one run taking part in a comparison chart.
type overlayRun struct {
	ID        string
	Label     string
	Histories map[string][]mlflow.Metric
}

// buildOverlayChart plots the same metric from several runs. The base run
// keeps the plain metric name; comparison runs are prefixed with their label
// so the legend stays readable.
func buildOverlayChart(title string, keys []string, runs []overlayRun) MLflowChart {
	var inputs []chartSeriesInput
	for index, run := range runs {
		for _, key := range keys {
			if len(run.Histories[key]) == 0 {
				continue
			}
			name := key
			if index > 0 && run.Label != "" {
				name = run.Label + " · " + key
			}
			inputs = append(inputs, chartSeriesInput{Name: name, Metrics: run.Histories[key]})
		}
	}
	return buildChart(title, inputs)
}

// loadMetricHistories fetches the metric histories plotted for one run. The
// requests are independent, so they are issued together; doing them one after
// another made a run page wait a full round trip per metric.
func loadMetricHistories(
	ctx context.Context,
	client *mlflow.Client,
	runID string,
	run mlflow.Run,
	keys []string,
) (map[string][]mlflow.Metric, error) {
	results := make([][]mlflow.Metric, len(keys))
	errs := make([]error, len(keys))

	var wg sync.WaitGroup

	for i, key := range keys {
		if _, exists := run.MetricValue(key); !exists {
			continue
		}

		wg.Add(1)
		go func() {
			defer wg.Done()

			history, err := client.GetMetricHistory(ctx, runID, key)
			if err != nil {
				errs[i] = fmt.Errorf(
					"Could not load metric history for %s: %w",
					key,
					err,
				)
				return
			}

			results[i] = history
		}()
	}

	wg.Wait()

	histories := make(map[string][]mlflow.Metric, len(keys))

	var firstErr error

	for i, key := range keys {
		if errs[i] != nil && firstErr == nil {
			firstErr = errs[i]
		}

		if results[i] != nil {
			histories[key] = results[i]
		}
	}

	return histories, firstErr
}

// overlayRunLabel keeps legend entries short for long run ids.
func overlayRunLabel(run mlflow.Run) string {
	if name := strings.TrimSpace(run.Name); name != "" {
		return name
	}
	if len(run.ID) > 8 {
		return run.ID[len(run.ID)-8:]
	}
	return run.ID
}

// parseOverlayRuns normalises the comma separated comparison list, dropping
// the selected run, duplicates and anything past the cap.
func parseOverlayRuns(raw, base string, max int) []string {
	seen := map[string]bool{}
	if base != "" {
		seen[base] = true
	}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		id := strings.TrimSpace(part)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) >= max {
			break
		}
	}
	return out
}

// experimentsResult carries the experiment lookup that runs alongside the
// rest of an MLflow page load.
type experimentsResult struct {
	experiments []mlflow.Experiment
	err         error
}

// hasExperiment reports whether the experiment list contains id.
func hasExperiment(experiments []mlflow.Experiment, id string) bool {
	for _, experiment := range experiments {
		if experiment.ID == id {
			return true
		}
	}

	return false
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

	// Keep the requested experiment selected in the picker while the run
	// itself loads; a run overrides it with its own experiment below.
	view.ExperimentID = strings.TrimSpace(q.Get("experiment"))

	// The experiment list feeds the selector on every page, but loading one
	// run does not depend on it, so fetch it alongside the run instead of
	// making the run page wait for both round trips in turn.
	experimentsCh := make(chan experimentsResult, 1)

	go func() {
		experiments, err := client.SearchExperiments(r.Context(), 1000)
		experimentsCh <- experimentsResult{experiments: experiments, err: err}
	}()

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

		// Collect the experiment lookup now that the run request is in
		// flight; it has usually finished by this point.
		experiments := <-experimentsCh
		if experiments.err != nil {
			view.Error = "Could not load MLflow experiments: " + experiments.err.Error()
		} else {
			view.Experiments = experiments.experiments
		}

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

			// Optional overlay: plot the same metrics from other runs so
			// execution paths can be compared inside one chart.
			overlayIDs := parseOverlayRuns(q.Get("overlay"), runID, 3)
			view.OverlayParam = strings.Join(overlayIDs, ", ")

			// Every MLflow call below is an independent round trip, so run
			// them together: a run page otherwise pays one request per
			// metric plus one per comparison run, serially.
			chartKeys := []string{"loss", "loss_test", "accuracy", "accuracy_test"}

			histories := make(map[string][]mlflow.Metric)
			var historyErr error

			var overlayRuns []overlayRun
			overlayErr := make([]error, len(overlayIDs))
			var artifacts []mlflow.Artifact

			var wg sync.WaitGroup

			wg.Add(1)
			go func() {
				defer wg.Done()
				histories, historyErr = loadMetricHistories(
					r.Context(),
					client,
					runID,
					run,
					chartKeys,
				)
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				loaded, err := client.ListArtifacts(r.Context(), runID, "")
				if err == nil {
					artifacts = loaded
				}
			}()

			overlayRuns = make([]overlayRun, len(overlayIDs))
			for i, overlayID := range overlayIDs {
				wg.Add(1)
				go func() {
					defer wg.Done()
					other, err := client.GetRun(r.Context(), overlayID)
					if err != nil {
						overlayErr[i] = err
						return
					}
					otherHistories, err := loadMetricHistories(
						r.Context(),
						client,
						overlayID,
						other,
						chartKeys,
					)
					if err != nil {
						overlayErr[i] = err
						return
					}
					overlayRuns[i] = overlayRun{
						ID: overlayID, Label: overlayRunLabel(other), Histories: otherHistories,
					}
				}()
			}

			wg.Wait()

			if historyErr != nil && view.Error == "" {
				view.Error = historyErr.Error()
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

			if len(overlayIDs) > 0 {
				runs := []overlayRun{{
					ID: runID, Label: overlayRunLabel(run), Histories: histories,
				}}
				for i, overlayID := range overlayIDs {
					if overlayErr[i] != nil {
						if view.Error == "" {
							view.Error = "Could not load comparison run " + overlayID +
								": " + overlayErr[i].Error()
						}
						continue
					}
					runs = append(runs, overlayRuns[i])
					view.OverlayRuns = append(view.OverlayRuns, MLflowOverlayRun{
						ID: overlayID, Label: overlayRuns[i].Label,
					})
				}
				if len(runs) > 1 {
					view.OverlayCharts = []MLflowChart{
						buildOverlayChart("Loss comparison", []string{"loss", "loss_test"}, runs),
						buildOverlayChart("Accuracy comparison", []string{"accuracy", "accuracy_test"}, runs),
					}
				}
			}

			view.RunURL = client.RunURL(runID)

			// The run itself is authoritative about its experiment.
			if run.ExperimentID != "" {
				view.ExperimentID = run.ExperimentID
			}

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
	} else {
		experiments := <-experimentsCh
		if experiments.err != nil {
			view.Error = "Could not load MLflow experiments: " + experiments.err.Error()
		} else {
			view.Experiments = experiments.experiments
		}

		// Select the requested experiment, defaulting to Scribbles.
		view.ExperimentID = strings.TrimSpace(q.Get("experiment"))

		if view.ExperimentID == "" {
			view.ExperimentID = defaultMLflowExperiment(experiments.experiments)
		} else if !hasExperiment(experiments.experiments, view.ExperimentID) &&
			view.Error == "" {
			view.Error = "The selected MLflow experiment was not found."
		}

		if view.ExperimentID != "" {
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
