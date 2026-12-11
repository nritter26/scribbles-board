// Package dashboard renders the service's read-only operations page. It shows
// only the metrics relevant to training runs and worker capacity.
package dashboard

import (
	"context"
	"html/template"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"scribbles-intelligence/internal/analyzer"
	"scribbles-intelligence/internal/collector"
)

// Source supplies dashboard data.
type Source interface {
	Jobs(ctx context.Context) ([]collector.Job, error)
	Workers(ctx context.Context) ([]collector.Worker, error)
	MLflowRuns(ctx context.Context) ([]collector.MLflowRun, error)
	MetricHistory(ctx context.Context, runID, key string) ([]collector.MetricPoint, error)
	ClusterHealth(ctx context.Context) analyzer.ClusterHealth
}

// Handler renders the dashboard.
type Handler struct {
	Source Source
	Now    func() time.Time
	tmpl   *template.Template
}

// New builds a dashboard handler.
func New(source Source) *Handler {
	return &Handler{Source: source, Now: time.Now, tmpl: template.Must(template.New("dashboard").Funcs(template.FuncMap{
		"pct":           func(v float64) string { return formatFloat(v, 1) + "%" },
		"num":           func(v float64) string { return formatFloat(v, 4) },
		"short":         shortTime,
		"duration":      duration,
		"spark":         sparkline,
		"lower":         strings.ToLower,
		"workersOnline": workersOnline,
		"lossValue":     func(run collector.MLflowRun) string { return metricValue(run, true) },
		"accValue":      func(run collector.MLflowRun) string { return metricValue(run, false) },
		"paramSummary":  paramSummary,
		"mb":            formatMB,
	}).Parse(page))}
}

// Data is one dashboard snapshot.
type Data struct {
	Now      time.Time
	Jobs     []collector.Job
	Workers  []collector.Worker
	Runs     []collector.MLflowRun
	Cluster  analyzer.ClusterHealth
	LossKey  string
	AccKey   string
	Loss     []collector.MetricPoint
	Accuracy []collector.MetricPoint
	LossLast string
	AccLast  string
	ChartRun string
	Warnings []string
}

// Collect loads a snapshot, keeping partial data when a source is unavailable.
func (h *Handler) Collect(ctx context.Context) Data {
	// Bound a dashboard render even when an upstream blackholes requests.
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	now := h.Now()
	data := Data{Now: now}
	if h.Source == nil {
		data.Warnings = append(data.Warnings, "no data source configured")
		return data
	}
	jobs, err := h.Source.Jobs(ctx)
	if err != nil {
		data.Warnings = append(data.Warnings, "Scribbles jobs: "+err.Error())
	}
	data.Jobs = jobs
	sort.SliceStable(data.Jobs, func(i, j int) bool { return data.Jobs[i].ID > data.Jobs[j].ID })
	if len(data.Jobs) > 12 {
		data.Jobs = data.Jobs[:12]
	}

	workers, err := h.Source.Workers(ctx)
	if err != nil {
		data.Warnings = append(data.Warnings, "Scribbles workers: "+err.Error())
	}
	data.Workers = workers
	sort.SliceStable(data.Workers, func(i, j int) bool {
		if data.Workers[i].Online != data.Workers[j].Online {
			return data.Workers[i].Online
		}
		return data.Workers[i].ID < data.Workers[j].ID
	})

	runs, err := h.Source.MLflowRuns(ctx)
	if err != nil {
		data.Warnings = append(data.Warnings, "MLflow: "+err.Error())
	}
	if len(runs) > 12 {
		runs = runs[:12]
	}
	data.Runs = runs
	if len(runs) > 0 {
		latest := runs[0]
		data.ChartRun = firstNonEmpty(latest.Name, latest.ID)
		data.LossKey, data.AccKey = collector.PickMetricKeys(latest)
		if data.LossKey != "" {
			data.Loss, _ = h.Source.MetricHistory(ctx, latest.ID, data.LossKey)
		}
		if data.AccKey != "" {
			data.Accuracy, _ = h.Source.MetricHistory(ctx, latest.ID, data.AccKey)
		}
		if n := len(data.Loss); n > 0 {
			data.LossLast = formatFloat(data.Loss[n-1].Value, 4)
		}
		if n := len(data.Accuracy); n > 0 {
			v := data.Accuracy[n-1].Value
			if v <= 1.01 {
				v *= 100
			}
			data.AccLast = formatFloat(v, 1) + "%"
		}
	}
	data.Cluster = h.Source.ClusterHealth(ctx)
	return data
}

// ServeHTTP renders the page.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data := h.Collect(r.Context())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := h.tmpl.Execute(w, data); err != nil {
		http.Error(w, "render dashboard: "+err.Error(), http.StatusInternalServerError)
	}
}

func formatFloat(v float64, places int) string {
	return strconv.FormatFloat(v, 'f', places, 64)
}

func strconvFormat(v float64, places int) string {
	return strconv.FormatFloat(v, 'f', places, 64)
}

func workersOnline(workers []collector.Worker) int {
	n := 0
	for _, w := range workers {
		if w.Online {
			n++
		}
	}
	return n
}

func metricValue(run collector.MLflowRun, loss bool) string {
	for _, m := range run.Metrics {
		key := strings.ToLower(m.Key)
		if loss && strings.Contains(key, "loss") {
			return formatFloat(m.Value, 4)
		}
		if !loss && (strings.Contains(key, "acc") || strings.Contains(key, "accuracy")) {
			v := m.Value
			if v <= 1.01 {
				v *= 100
			}
			return formatFloat(v, 1) + "%"
		}
	}
	return "—"
}

func paramSummary(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		if len(parts) == 3 {
			break
		}
		parts = append(parts, k+"="+params[k])
	}
	if len(parts) == 0 {
		return "no logged parameters"
	}
	return strings.Join(parts, " · ")
}

func formatMB(v int) string {
	if v >= 1024 {
		return formatFloat(float64(v)/1024, 1) + " GB"
	}
	return strconv.Itoa(v) + " MB"
}

func shortTime(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.Local().Format("02 Jan 15:04")
}

func duration(seconds float64) string {
	if seconds <= 0 {
		return "—"
	}
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	if d >= time.Hour {
		return strconvFormat(float64(int(d.Hours())), 0) + "h " + strconvFormat(float64(int(d.Minutes())%60), 0) + "m"
	}
	return strconvFormat(float64(int(d.Minutes())), 0) + "m " + strconvFormat(float64(int(d.Seconds())%60), 0) + "s"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func sparkline(points []collector.MetricPoint) template.HTML {
	if len(points) < 2 {
		return template.HTML("")
	}
	const width, height = 280.0, 60.0
	min, max := points[0].Value, points[0].Value
	for _, p := range points {
		if p.Value < min {
			min = p.Value
		}
		if p.Value > max {
			max = p.Value
		}
	}
	span := max - min
	if span == 0 {
		span = 1
	}
	var b strings.Builder
	b.WriteString(`<svg viewBox="0 0 280 60" preserveAspectRatio="none" class="spark" role="img" aria-label="metric trend">`)
	b.WriteString(`<polyline fill="none" stroke="currentColor" stroke-width="2" points="`)
	for i, p := range points {
		x := float64(i) / float64(len(points)-1) * width
		y := height - 4 - (p.Value-min)/span*(height-8)
		b.WriteString(strconvFormat(x, 1) + "," + strconvFormat(y, 1) + " ")
	}
	b.WriteString(`"/></svg>`)
	return template.HTML(b.String())
}

// CollectorSource adapts a collector to the dashboard.
type CollectorSource struct {
	Collector *collector.Collector
}

// Jobs lists recent jobs.
func (s CollectorSource) Jobs(ctx context.Context) ([]collector.Job, error) {
	return s.Collector.Scribbles.Jobs(ctx)
}

// Workers lists the fleet.
func (s CollectorSource) Workers(ctx context.Context) ([]collector.Worker, error) {
	return s.Collector.Scribbles.Workers(ctx)
}

// MLflowRuns lists recent experiment runs.
func (s CollectorSource) MLflowRuns(ctx context.Context) ([]collector.MLflowRun, error) {
	return s.Collector.MLflow.SearchRuns(ctx, "", 12)
}

// MetricHistory loads a training curve.
func (s CollectorSource) MetricHistory(ctx context.Context, runID, key string) ([]collector.MetricPoint, error) {
	return s.Collector.MLflow.MetricHistory(ctx, runID, key)
}

// ClusterHealth runs the same three host queries as the board dashboard.
func (s CollectorSource) ClusterHealth(ctx context.Context) analyzer.ClusterHealth {
	var h analyzer.ClusterHealth
	if s.Collector.Prometheus == nil || s.Collector.Prometheus.BaseURL == "" {
		return h
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if v, ok, err := s.Collector.Prometheus.Scalar(ctx, `100 * (1 - avg(rate(host_cpu_seconds_total{mode="idle"}[5m])))`); err == nil && ok {
		h.CPUPercent, h.HasCPU = v, true
	}
	if v, ok, err := s.Collector.Prometheus.Scalar(ctx, `100 * (1 - (sum(host_memory_available_bytes) / sum(host_memory_total_bytes)))`); err == nil && ok {
		h.MemoryPercent, h.HasMemory = v, true
	}
	if v, ok, err := s.Collector.Prometheus.Scalar(ctx, `max(host_filesystem_used_ratio) * 100`); err == nil && ok {
		h.DiskUsedPercent, h.HasDisk = v, true
	}
	return h
}
