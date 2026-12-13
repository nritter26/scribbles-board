package web

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"scribbles/internal/config"
	"scribbles/internal/mlflow"
)

func TestNiceTicksRoundsScale(t *testing.T) {
	ticks := niceTicks(0.12, 0.87, 4)
	if len(ticks) < 4 || ticks[0] > 0.12 || ticks[len(ticks)-1] < 0.87 {
		t.Fatalf("ticks do not cover the range: %v", ticks)
	}
	for i := 1; i < len(ticks); i++ {
		if ticks[i] <= ticks[i-1] {
			t.Fatalf("ticks are not increasing: %v", ticks)
		}
	}
	// A constant series still produces a usable scale.
	constant := niceTicks(5, 5, 4)
	if len(constant) < 2 || constant[0] >= 5 || constant[len(constant)-1] <= 5 {
		t.Fatalf("constant scale = %v", constant)
	}
}

func TestBuildMLflowChartProducesAxesAndPoints(t *testing.T) {
	histories := map[string][]mlflow.Metric{
		"loss":      {{Key: "loss", Step: 0, Value: 2.3}, {Key: "loss", Step: 1, Value: 1.1}, {Key: "loss", Step: 2, Value: 0.4}},
		"loss_test": {{Key: "loss_test", Step: 0, Value: 2.4}, {Key: "loss_test", Step: 2, Value: 0.5}},
	}
	chart := buildMLflowChart("Loss", histories, []string{"loss", "loss_test"})
	if !chart.HasData || chart.MinStep != 0 || chart.MaxStep != 2 {
		t.Fatalf("chart bounds = %+v", chart)
	}
	if len(chart.Series) != 2 {
		t.Fatalf("series = %d", len(chart.Series))
	}
	if len(chart.YTicks) < 4 || len(chart.Grid) != len(chart.YTicks) {
		t.Fatalf("y ticks = %d, grid = %d", len(chart.YTicks), len(chart.Grid))
	}
	if len(chart.XTicks) != 3 {
		t.Fatalf("x ticks = %+v", chart.XTicks)
	}
	if chart.XTicks[0].Label != "Step 0" || chart.XTicks[2].Label != "Step 2" {
		t.Fatalf("x labels = %+v", chart.XTicks)
	}
	if len(chart.Series[0].Dots) != 3 {
		t.Fatalf("dots = %+v", chart.Series[0].Dots)
	}
	if chart.Series[0].Dots[2].Label != "loss · step 2 · 0.400" {
		t.Fatalf("tooltip = %q", chart.Series[0].Dots[2].Label)
	}
	// Every plotted point must stay inside the plot area.
	for _, series := range chart.Series {
		for _, point := range series.Dots {
			if point.X < chartLeft-0.1 || point.X > chartRight+0.1 || point.Y < chartTop-0.1 || point.Y > chartBottom+0.1 {
				t.Fatalf("point outside plot: %+v", point)
			}
		}
		parts := strings.Split(series.Points, " ")
		for _, part := range parts {
			xy := strings.Split(part, ",")
			if len(xy) != 2 {
				t.Fatalf("bad point %q", part)
			}
			if _, err := strconv.ParseFloat(xy[0], 64); err != nil {
				t.Fatalf("bad x %q", xy[0])
			}
		}
	}
	// The highest loss should sit above the lowest one on screen.
	first, last := chart.Series[0].Dots[0], chart.Series[0].Dots[2]
	if first.Y >= last.Y {
		t.Fatalf("loss did not fall on the chart: %+v %+v", first, last)
	}
}

func TestBuildMLflowChartWithoutMetrics(t *testing.T) {
	chart := buildMLflowChart("Accuracy", map[string][]mlflow.Metric{}, []string{"accuracy"})
	if chart.HasData || len(chart.Series) != 0 || len(chart.YTicks) != 0 {
		t.Fatalf("empty chart = %+v", chart)
	}
}

func TestMLflowChartRendersAxesAndDots(t *testing.T) {
	s, err := New(config.Config{DBPath: t.TempDir() + "/board.db", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	histories := map[string][]mlflow.Metric{
		"loss":      {{Step: 0, Value: 2.3}, {Step: 1, Value: 1.1}, {Step: 2, Value: 0.4}},
		"loss_test": {{Step: 0, Value: 2.4}, {Step: 1, Value: 1.2}, {Step: 2, Value: 0.5}},
	}
	view := MLflowView{
		Run:    &mlflow.Run{ID: "run-1", Name: "mnist", Status: "FINISHED"},
		Charts: []MLflowChart{buildMLflowChart("Loss", histories, []string{"loss", "loss_test"})},
	}
	var buf bytes.Buffer
	pd := PageData{Title: "MLflow", Path: "/mlflow", CSRF: "token", Data: view, Now: "today"}
	if err := s.pages["mlflow"].ExecuteTemplate(&buf, "layout.html", pd); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"mlflow-chart-grid", "mlflow-chart-axis", "mlflow-chart-label", "Step 0", "Step 2", "<circle", "<title>loss · step 2 · 0.400</title>", "mlflow-series-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("chart output missing %q", want)
		}
	}
	if strings.Contains(out, "ZgotmplZ") {
		t.Fatal("template sanitised an SVG attribute")
	}
}

func TestParseOverlayRuns(t *testing.T) {
	got := parseOverlayRuns(" run-a, run-b ,run-a, ,run-c,run-d", "base", 3)
	if strings.Join(got, ",") != "run-a,run-b,run-c" {
		t.Fatalf("overlay ids = %v", got)
	}
	if got := parseOverlayRuns("base,other", "base", 3); len(got) != 1 || got[0] != "other" {
		t.Fatalf("base should be dropped: %v", got)
	}
	if got := parseOverlayRuns("", "base", 3); len(got) != 0 {
		t.Fatalf("empty overlay = %v", got)
	}
}

func TestBuildOverlayChartPlotsEachRun(t *testing.T) {
	mk := func(base float64) map[string][]mlflow.Metric {
		var out []mlflow.Metric
		for step := int64(0); step <= 4; step++ {
			out = append(out, mlflow.Metric{Step: step, Value: base - float64(step)*0.1})
		}
		return map[string][]mlflow.Metric{"loss": out}
	}
	runs := []overlayRun{
		{ID: "base", Label: "base", Histories: mk(2.0)},
		{ID: "run-b", Label: "gtx 1650", Histories: mk(1.6)},
	}
	chart := buildOverlayChart("Loss comparison", []string{"loss", "accuracy"}, runs)
	if len(chart.Series) != 2 {
		t.Fatalf("series = %+v", chart.Series)
	}
	if chart.Series[0].Name != "loss" || chart.Series[1].Name != "gtx 1650 · loss" {
		t.Fatalf("series names = %q, %q", chart.Series[0].Name, chart.Series[1].Name)
	}
	if chart.Series[1].Dots[0].Label != "gtx 1650 · loss · step 0 · 1.60" {
		t.Fatalf("overlay tooltip = %q", chart.Series[1].Dots[0].Label)
	}
	// Both runs share the axes, so equal steps must line up vertically.
	if chart.Series[0].Dots[0].X != chart.Series[1].Dots[0].X {
		t.Fatalf("steps are not aligned: %+v %+v", chart.Series[0].Dots[0], chart.Series[1].Dots[0])
	}
}

func TestLoadMetricHistoriesFetchesPresentKeys(t *testing.T) {
	var mu sync.Mutex

	requested := map[string]bool{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("metric_key")

		mu.Lock()
		requested[key] = true
		mu.Unlock()

		fmt.Fprintf(w, `{"metrics":[{"key":%q,"value":0.5,"step":1}]}`, key)
	}))
	defer srv.Close()

	run := mlflow.Run{Metrics: []mlflow.Metric{{Key: "loss"}, {Key: "accuracy"}}}

	histories, err := loadMetricHistories(
		context.Background(),
		mlflow.New(srv.URL),
		"run-1",
		run,
		[]string{"loss", "loss_test", "accuracy"},
	)
	if err != nil {
		t.Fatalf("loadMetricHistories: %v", err)
	}

	if len(histories) != 2 {
		t.Fatalf("histories = %v", histories)
	}

	for _, key := range []string{"loss", "accuracy"} {
		if len(histories[key]) != 1 {
			t.Errorf("missing history for %s", key)
		}
	}

	// A metric the run never logged must not cost a request.
	if requested["loss_test"] {
		t.Fatal("fetched a history for an absent metric")
	}
}

func TestLoadMetricHistoriesReportsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	run := mlflow.Run{Metrics: []mlflow.Metric{{Key: "loss"}}}

	_, err := loadMetricHistories(
		context.Background(),
		mlflow.New(srv.URL),
		"run-1",
		run,
		[]string{"loss"},
	)
	if err == nil || !strings.Contains(err.Error(), "loss") {
		t.Fatalf("error = %v", err)
	}
}

func TestOverlayChartRendersLegendAndPaletteClass(t *testing.T) {
	s, err := New(config.Config{DBPath: t.TempDir() + "/board.db", DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var series []chartSeriesInput
	series = append(series, chartSeriesInput{Name: "loss", Metrics: []mlflow.Metric{{Step: 0, Value: 2}, {Step: 1, Value: 1}}})
	series = append(series, chartSeriesInput{Name: "gtx · loss", Metrics: []mlflow.Metric{{Step: 0, Value: 2.1}, {Step: 1, Value: 1.1}}})
	chart := buildChart("Loss comparison", series)
	var buf bytes.Buffer
	if err := s.pages["mlflow"].ExecuteTemplate(&buf, "mlflow_chart", chart); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"Loss comparison", "gtx · loss", "mlflow-series-1", "mlflow-dot-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("overlay chart missing %q", want)
		}
	}
}
