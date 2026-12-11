// Package dashboard renders the service's read-only operations page. It shows
// only the metrics relevant to training runs and worker capacity.
package dashboard

import (
	"context"
	"html/template"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	PrometheusWorkers(ctx context.Context) (PrometheusWorkers, error)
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
		"chartSVG":      chartSVG,
		"lower":         strings.ToLower,
		"workersOnline": workersOnline,
		"lossValue":     func(run collector.MLflowRun) string { return metricValue(run, true) },
		"accValue":      func(run collector.MLflowRun) string { return metricValue(run, false) },
		"paramSummary":  paramSummary,
		"mb":            formatMB,
		"bar":           bar,
	}).Parse(page))}
}

// Data is one dashboard snapshot.
type Data struct {
	Now          time.Time
	Jobs         []collector.Job
	Workers      []collector.Worker
	Runs         []collector.MLflowRun
	Cluster      analyzer.ClusterHealth
	Charts       []Chart
	ChartRun     string
	ChartRunName string
	WorkerLoad   []WorkerLoad
	GPUs         []GPUDevice
	Warnings     []string
}

// Chart is one rendered training metric group.
type Chart struct {
	Title  string
	Series []ChartSeries
	Steps  string
	Empty  string
}

// ChartSeries is one normalized training curve with display statistics.
type ChartSeries struct {
	Key    string
	Color  string
	Points []collector.MetricPoint
	Last   string
	Min    string
	Max    string
}

// WorkerLoad is one worker's current Prometheus usage.
type WorkerLoad struct {
	Worker        string
	Type          string
	CPUPercent    float64
	MemoryPercent float64
	Pods          int
	GPUs          int
	HasCPU        bool
	HasMemory     bool
	HasPods       bool
	HasGPUs       bool
}

// GPUDevice is one NVIDIA exporter's current state.
type GPUDevice struct {
	Name        string
	UtilPercent float64
	VRAMPercent float64
	TempC       float64
	HasUtil     bool
	HasVRAM     bool
	HasTemp     bool
}

// PrometheusWorkers is the per-worker and per-GPU Prometheus snapshot.
type PrometheusWorkers struct {
	Workers []WorkerLoad
	GPUs    []GPUDevice
}

var chartColors = []string{"#7aa2ff", "#43d19e", "#ffc857", "#c27bff", "#3ddcff"}

// Collect loads a snapshot, keeping partial data when a source is unavailable.
// runID optionally selects which MLflow run to chart; empty means the newest.
func (h *Handler) Collect(ctx context.Context, runID string) Data {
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

	prom, err := h.Source.PrometheusWorkers(ctx)
	if err != nil {
		data.Warnings = append(data.Warnings, "Prometheus workers: "+err.Error())
	}
	data.WorkerLoad = prom.Workers
	data.GPUs = prom.GPUs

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
		for _, run := range runs {
			if runID != "" && run.ID == runID {
				latest = run
				break
			}
		}
		data.ChartRun = latest.ID
		data.ChartRunName = firstNonEmpty(latest.Name, latest.ID)
		data.Charts = h.trainingCharts(ctx, latest, &data)
	}
	data.Cluster = h.Source.ClusterHealth(ctx)
	return data
}

// trainingCharts loads the curves that fit the training story: loss, accuracy
// and the remaining scalar metrics the run logged. Fetches run in parallel so a
// slow metric does not serialise the whole render.
func (h *Handler) trainingCharts(ctx context.Context, run collector.MLflowRun, data *Data) []Chart {
	groups := map[string][]string{}
	for _, m := range run.Metrics {
		switch {
		case isLossKey(m.Key):
			groups["loss"] = append(groups["loss"], m.Key)
		case isAccuracyKey(m.Key):
			groups["acc"] = append(groups["acc"], m.Key)
		case isOtherKey(m.Key):
			groups["other"] = append(groups["other"], m.Key)
		}
	}
	for key := range groups {
		sort.Strings(groups[key])
	}
	if len(groups["loss"]) > 3 {
		groups["loss"] = groups["loss"][:3]
	}
	if len(groups["acc"]) > 3 {
		groups["acc"] = groups["acc"][:3]
	}
	if len(groups["other"]) > 4 {
		groups["other"] = groups["other"][:4]
	}

	var results []dashboardResult
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	for _, group := range []string{"loss", "acc", "other"} {
		for _, key := range groups[group] {
			wg.Add(1)
			go func(group, key string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				points, err := h.Source.MetricHistory(ctx, run.ID, key)
				if err != nil || len(points) == 0 {
					return
				}
				mu.Lock()
				results = append(results, dashboardResult{group: group, key: key, value: points})
				mu.Unlock()
			}(group, key)
		}
	}
	wg.Wait()

	byGroup := map[string][]dashboardResult{}
	for _, r := range results {
		byGroup[r.group] = append(byGroup[r.group], r)
	}
	for group := range byGroup {
		sort.Slice(byGroup[group], func(i, j int) bool { return byGroup[group][i].key < byGroup[group][j].key })
	}

	var charts []Chart
	if series := makeSeries(byGroup["loss"], ""); len(series) > 0 {
		charts = append(charts, Chart{Title: "Loss", Series: series, Steps: stepRange(series), Empty: "MLflow returned no loss history for this run."})
	}
	if series := makeSeries(byGroup["acc"], "%"); len(series) > 0 {
		charts = append(charts, Chart{Title: "Accuracy", Series: series, Steps: stepRange(series), Empty: "MLflow returned no accuracy history for this run."})
	}
	for i, r := range byGroup["other"] {
		series := makeSeries([]dashboardResult{r}, "")
		if len(series) == 0 {
			continue
		}
		series[0].Color = chartColors[(i+2)%len(chartColors)]
		charts = append(charts, Chart{Title: r.key, Series: series, Steps: stepRange(series), Empty: "MLflow returned no history for this metric."})
	}
	if len(charts) == 0 {
		data.Warnings = append(data.Warnings, "MLflow returned no metric history for "+data.ChartRunName)
	}
	return charts
}

func makeSeries(results []dashboardResult, unit string) []ChartSeries {
	var series []ChartSeries
	for i, r := range results {
		points := normalizePoints(r.value, unit)
		last := formatFloat(points[len(points)-1].Value, 4)
		min, max := points[0].Value, points[0].Value
		for _, p := range points {
			min = math.Min(min, p.Value)
			max = math.Max(max, p.Value)
		}
		s := ChartSeries{
			Key:    r.key,
			Color:  chartColors[i%len(chartColors)],
			Points: points,
			Last:   last,
			Min:    formatFloat(min, 4),
			Max:    formatFloat(max, 4),
		}
		if unit == "%" {
			s.Last, s.Min, s.Max = last+"%", formatFloat(min, 1)+"%", formatFloat(max, 1)+"%"
		}
		series = append(series, s)
	}
	return series
}

// dashboardResult is one fetched training curve.
type dashboardResult struct {
	group string
	key   string
	value []collector.MetricPoint
}

// normalizePoints converts 0..1 accuracy curves to percentage points.
func normalizePoints(points []collector.MetricPoint, unit string) []collector.MetricPoint {
	if unit != "%" {
		return points
	}
	max := points[0].Value
	for _, p := range points {
		max = math.Max(max, p.Value)
	}
	if max > 1.01 {
		return points
	}
	out := make([]collector.MetricPoint, len(points))
	for i, p := range points {
		p.Value *= 100
		out[i] = p
	}
	return out
}

func stepRange(series []ChartSeries) string {
	minStep, maxStep := 0, 0
	set := false
	for _, s := range series {
		for _, p := range s.Points {
			if !set {
				minStep, maxStep, set = p.Step, p.Step, true
				continue
			}
			if p.Step < minStep {
				minStep = p.Step
			}
			if p.Step > maxStep {
				maxStep = p.Step
			}
		}
	}
	return "steps " + strconv.Itoa(minStep) + "–" + strconv.Itoa(maxStep)
}

func isLossKey(key string) bool {
	k := strings.ToLower(key)
	return strings.Contains(k, "loss")
}

func isAccuracyKey(key string) bool {
	k := strings.ToLower(key)
	return strings.Contains(k, "acc") || strings.Contains(k, "accuracy")
}

// isOtherKey keeps scalar training metrics and drops resource and timing
// metrics, which the worker section already covers.
func isOtherKey(key string) bool {
	k := strings.ToLower(key)
	for _, skip := range []string{"cpu", "gpu", "ram", "mem", "time", "second", "duration", "epoch"} {
		if strings.Contains(k, skip) {
			return false
		}
	}
	return true
}

// ServeHTTP renders the page.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data := h.Collect(r.Context(), strings.TrimSpace(r.URL.Query().Get("run")))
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

// bar renders a small inline meter for a percentage.
func bar(percent float64) template.HTML {
	if math.IsNaN(percent) || math.IsInf(percent, 0) {
		percent = 0
	}
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	return template.HTML(`<div class="bar"><span style="width:` + formatFloat(percent, 1) + `%"></span></div>`)
}

// chartSVG draws every series on one shared scale with axis labels.
func chartSVG(c Chart) template.HTML {
	if len(c.Series) == 0 {
		return template.HTML("")
	}
	min, max := math.Inf(1), math.Inf(-1)
	minStep, maxStep := 0, 0
	set := false
	for _, s := range c.Series {
		for _, p := range s.Points {
			min = math.Min(min, p.Value)
			max = math.Max(max, p.Value)
			if !set {
				minStep, maxStep, set = p.Step, p.Step, true
				continue
			}
			if p.Step < minStep {
				minStep = p.Step
			}
			if p.Step > maxStep {
				maxStep = p.Step
			}
		}
	}
	if math.IsInf(min, 1) || math.IsInf(max, -1) {
		return template.HTML("")
	}
	span := max - min
	if span == 0 {
		span = 1
	}
	const width, height = 320.0, 132.0
	const padL, padR, padT, padB = 42.0, 10.0, 10.0, 20.0
	plotW, plotH := width-padL-padR, height-padT-padB
	x := func(step int) float64 {
		if maxStep == minStep {
			return padL + plotW/2
		}
		return padL + float64(step-minStep)/float64(maxStep-minStep)*plotW
	}
	y := func(v float64) float64 {
		return padT + (1-(v-min)/span)*plotH
	}

	var b strings.Builder
	b.WriteString(`<svg viewBox="0 0 320 132" preserveAspectRatio="none" class="chart-svg" role="img" aria-label="` + template.HTMLEscapeString(c.Title) + ` chart">`)
	for i := 0; i <= 3; i++ {
		gy := padT + plotH*float64(i)/3
		val := max - span*float64(i)/3
		b.WriteString(`<line x1="` + formatFloat(padL, 1) + `" y1="` + formatFloat(gy, 1) +
			`" x2="` + formatFloat(width-padR, 1) + `" y2="` + formatFloat(gy, 1) + `" class="grid"/>`)
		b.WriteString(`<text x="` + formatFloat(padL-6, 1) + `" y="` + formatFloat(gy+3, 1) +
			`" class="axis" text-anchor="end">` + formatFloat(val, 3) + `</text>`)
	}
	b.WriteString(`<text x="` + formatFloat(padL, 1) + `" y="` + formatFloat(height-6, 1) +
		`" class="axis" text-anchor="start">` + strconv.Itoa(minStep) + `</text>`)
	b.WriteString(`<text x="` + formatFloat(width-padR, 1) + `" y="` + formatFloat(height-6, 1) +
		`" class="axis" text-anchor="end">` + strconv.Itoa(maxStep) + `</text>`)
	for _, s := range c.Series {
		if len(s.Points) == 0 {
			continue
		}
		if len(c.Series) == 1 && len(s.Points) > 1 {
			b.WriteString(`<polygon fill="` + s.Color + `" fill-opacity="0.12" points="`)
			b.WriteString(formatFloat(x(s.Points[0].Step), 1) + `,` + formatFloat(padT+plotH, 1) + ` `)
			for _, p := range s.Points {
				b.WriteString(formatFloat(x(p.Step), 1) + `,` + formatFloat(y(p.Value), 1) + ` `)
			}
			b.WriteString(formatFloat(x(s.Points[len(s.Points)-1].Step), 1) + `,` + formatFloat(padT+plotH, 1) + `"/>`)
		}
		b.WriteString(`<polyline fill="none" stroke="` + s.Color + `" stroke-width="2" points="`)
		for _, p := range s.Points {
			b.WriteString(formatFloat(x(p.Step), 1) + `,` + formatFloat(y(p.Value), 1) + ` `)
		}
		b.WriteString(`"/>`)
		last := s.Points[len(s.Points)-1]
		b.WriteString(`<circle cx="` + formatFloat(x(last.Step), 1) + `" cy="` + formatFloat(y(last.Value), 1) +
			`" r="2.6" fill="` + s.Color + `"/>`)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

// Prometheus queries, kept in the same shape as the board's cluster dashboard.
const (
	queryWorkerCPU  = `sum by (worker, type) (label_replace(label_replace(100 * sum by (node) (rate(container_cpu_usage_seconds_total{container!="",node!=""}[5m])) / sum by (node) (kube_node_status_allocatable{resource="cpu",node!=""}), "worker", "$1", "node", "(.+)"), "type", "k3s node", "", "")) or sum by (worker, type) (label_replace(label_replace(100 * (1 - avg(rate(host_cpu_seconds_total{mode="idle",job="mpc-i7-vector",node="i7g10"}[5m]))), "worker", "mpc-i7-g10", "", ""), "type", "docker · cpu-only", "", ""))`
	queryWorkerMem  = `sum by (worker, type) (label_replace(label_replace(100 * sum by (node) (container_memory_working_set_bytes{container!="",node!=""}) / sum by (node) (kube_node_status_allocatable{resource="memory",node!=""}), "worker", "$1", "node", "(.+)"), "type", "k3s node", "", "")) or sum by (worker, type) (label_replace(label_replace(100 * (1 - (sum(host_memory_available_bytes{job="mpc-i7-vector",node="i7g10"}) / sum(host_memory_total_bytes{job="mpc-i7-vector",node="i7g10"}))), "worker", "mpc-i7-g10", "", ""), "type", "docker · cpu-only", "", "")) or sum by (worker, type) (label_replace(label_replace(100 * (1 - mallard_android_memory_available_bytes{node="mallard-android-01"} / mallard_android_memory_total_bytes{node="mallard-android-01"}), "worker", "android-01", "", ""), "type", "android · edge", "", ""))`
	queryWorkerPods = `sum by (worker, type) (label_replace(label_replace(sum by (node) (kube_pod_info{node!=""}), "worker", "$1", "node", "(.+)"), "type", "k3s node", "", ""))`
	queryWorkerGPUs = `sum by (worker, type) (label_replace(label_replace(kube_node_status_allocatable{resource="nvidia_com_gpu",node!=""}, "worker", "$1", "node", "(.+)"), "type", "k3s node", "", ""))`

	queryGPUUtil  = `nvidia_smi_utilization_gpu_ratio`
	queryGPUVRAM  = `nvidia_smi_memory_used_bytes / nvidia_smi_memory_total_bytes`
	queryGPUTemps = `nvidia_smi_temperature_gpu`
)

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

// PrometheusWorkers reads per-worker CPU, memory, pods, GPUs and the NVIDIA
// exporters. A single failing query degrades only its own column.
func (s CollectorSource) PrometheusWorkers(ctx context.Context) (PrometheusWorkers, error) {
	var out PrometheusWorkers
	if s.Collector == nil || s.Collector.Prometheus == nil || s.Collector.Prometheus.BaseURL == "" {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows := map[string]*WorkerLoad{}
	row := func(labels map[string]string) *WorkerLoad {
		name := firstNonEmpty(labels["worker"], labels["node"], labels["instance"])
		if name == "" {
			return nil
		}
		if existing, ok := rows[name]; ok {
			return existing
		}
		w := &WorkerLoad{Worker: name, Type: labels["type"]}
		rows[name] = w
		return w
	}
	if samples, err := s.Collector.Prometheus.Query(ctx, queryWorkerCPU); err == nil {
		for _, sample := range samples {
			if w := row(sample.Labels); w != nil {
				w.CPUPercent, w.HasCPU = sample.Value, true
			}
		}
	}
	if samples, err := s.Collector.Prometheus.Query(ctx, queryWorkerMem); err == nil {
		for _, sample := range samples {
			if w := row(sample.Labels); w != nil {
				w.MemoryPercent, w.HasMemory = sample.Value, true
			}
		}
	}
	if samples, err := s.Collector.Prometheus.Query(ctx, queryWorkerPods); err == nil {
		for _, sample := range samples {
			if w := row(sample.Labels); w != nil {
				w.Pods, w.HasPods = int(sample.Value), true
			}
		}
	}
	if samples, err := s.Collector.Prometheus.Query(ctx, queryWorkerGPUs); err == nil {
		for _, sample := range samples {
			if w := row(sample.Labels); w != nil {
				w.GPUs, w.HasGPUs = int(sample.Value), true
			}
		}
	}
	for _, w := range rows {
		out.Workers = append(out.Workers, *w)
	}
	sort.SliceStable(out.Workers, func(i, j int) bool { return out.Workers[i].Worker < out.Workers[j].Worker })

	gpus := map[string]*GPUDevice{}
	device := func(labels map[string]string) *GPUDevice {
		name := firstNonEmpty(labels["job"], labels["node"], labels["gpu"], labels["name"], labels["instance"])
		if name == "" {
			return nil
		}
		if existing, ok := gpus[name]; ok {
			return existing
		}
		g := &GPUDevice{Name: name}
		gpus[name] = g
		return g
	}
	if samples, err := s.Collector.Prometheus.Query(ctx, queryGPUUtil); err == nil {
		for _, sample := range samples {
			if g := device(sample.Labels); g != nil {
				v := sample.Value
				if v <= 1.01 {
					v *= 100
				}
				g.UtilPercent, g.HasUtil = v, true
			}
		}
	}
	if samples, err := s.Collector.Prometheus.Query(ctx, queryGPUVRAM); err == nil {
		for _, sample := range samples {
			if g := device(sample.Labels); g != nil {
				v := sample.Value
				if v <= 1.01 {
					v *= 100
				}
				g.VRAMPercent, g.HasVRAM = v, true
			}
		}
	}
	if samples, err := s.Collector.Prometheus.Query(ctx, queryGPUTemps); err == nil {
		for _, sample := range samples {
			if g := device(sample.Labels); g != nil {
				if !g.HasTemp || sample.Value > g.TempC {
					g.TempC, g.HasTemp = sample.Value, true
				}
			}
		}
	}
	for _, g := range gpus {
		out.GPUs = append(out.GPUs, *g)
	}
	sort.SliceStable(out.GPUs, func(i, j int) bool { return out.GPUs[i].Name < out.GPUs[j].Name })
	return out, nil
}
