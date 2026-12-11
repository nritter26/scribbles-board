// Package analyzer turns normalized runs into deterministic statistics. The
// LLM never computes any of these values.
package analyzer

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"scribbles-intelligence/internal/collector"
)

var (
	lossKeys = []string{"val_loss", "validation_loss", "test_loss", "train_loss", "training_loss", "loss"}
	accKeys  = []string{"val_acc", "validation_accuracy", "val_accuracy", "test_acc", "test_accuracy", "train_acc", "accuracy"}
	gpuKeys  = []string{"peak_gpu_memory_mb", "gpu_memory_mb", "gpu_mem_mb", "peak_gpu_mem_mb"}
	cpuKeys  = []string{"avg_cpu_percent", "cpu_percent", "cpu_utilization"}
	ramKeys  = []string{"peak_ram_mb", "ram_mb", "peak_memory_mb"}
)

// MetricSummary describes one metric curve in report-ready numbers.
type MetricSummary struct {
	Available bool    `json:"available"`
	Key       string  `json:"key"`
	Initial   float64 `json:"initial"`
	Final     float64 `json:"final"`
	Min       float64 `json:"min"`
	Max       float64 `json:"max"`
	Mean      float64 `json:"mean"`
	StdDev    float64 `json:"stddev"`
	DeltaPct  float64 `json:"delta_pct"`
	DeltaPP   float64 `json:"delta_pp"`
}

// ResourceSummary holds the peaks the worker reported with the run.
type ResourceSummary struct {
	GPUMemoryMB float64 `json:"gpu_memory_mb,omitempty"`
	CPUPercent  float64 `json:"cpu_percent,omitempty"`
	RAMMB       float64 `json:"ram_mb,omitempty"`
	HasGPU      bool    `json:"has_gpu"`
	HasCPU      bool    `json:"has_cpu"`
	HasRAM      bool    `json:"has_ram"`
}

// Session is the fact sheet for one run.
type Session struct {
	Experiment      string          `json:"experiment"`
	JobID           int64           `json:"job_id"`
	Status          string          `json:"status"`
	Worker          string          `json:"worker,omitempty"`
	Hardware        string          `json:"hardware,omitempty"`
	DurationSeconds float64         `json:"duration_seconds"`
	Loss            MetricSummary   `json:"loss"`
	Accuracy        MetricSummary   `json:"accuracy"`
	Epochs          int             `json:"epochs"`
	Stability       string          `json:"stability"`
	Spikes          int             `json:"spikes"`
	Resources       ResourceSummary `json:"resources"`
	Artifacts       []string        `json:"artifacts,omitempty"`
	Error           string          `json:"error,omitempty"`
	Warnings        []string        `json:"warnings,omitempty"`
}

// SessionFacts builds the session fact sheet from a normalized run.
func SessionFacts(run collector.Run) Session {
	s := Session{
		Experiment:      run.Experiment,
		JobID:           run.JobID,
		Status:          run.Status,
		Worker:          run.Worker,
		Hardware:        run.Hardware,
		DurationSeconds: run.Duration.Seconds(),
		Error:           run.Error,
	}
	if loss, ok := run.Series(lossKeys...); ok {
		s.Loss = summarize(loss, false)
		s.Spikes = spikes(loss)
		s.Stability = stability(loss, s.Spikes)
	}
	if acc, ok := run.Series(accKeys...); ok {
		s.Accuracy = normalizeAccuracy(summarize(acc, true))
	}
	s.Epochs = epochs(run, s.Loss, s.Accuracy)
	s.Resources = resources(run)
	for _, a := range run.Artifacts {
		if !a.IsDir {
			s.Artifacts = append(s.Artifacts, a.Path)
		}
	}
	if s.Stability == "" {
		s.Stability = "unknown"
	}
	if run.Worker == "" {
		s.Warnings = append(s.Warnings, "worker name not exposed by the API; check the scheduler assignment")
	}
	if !s.Loss.Available && !s.Accuracy.Available {
		s.Warnings = append(s.Warnings, "no loss or accuracy history was reported")
	}
	return s
}

func summarize(s collector.Series, accuracy bool) MetricSummary {
	m := MetricSummary{Available: true, Key: s.Key}
	if len(s.Points) == 0 {
		return MetricSummary{}
	}
	m.Initial = s.Points[0].Value
	m.Final = s.Points[len(s.Points)-1].Value
	m.Min, m.Max = m.Initial, m.Initial
	sum := 0.0
	for _, p := range s.Points {
		sum += p.Value
		m.Min = math.Min(m.Min, p.Value)
		m.Max = math.Max(m.Max, p.Value)
	}
	m.Mean = sum / float64(len(s.Points))
	for _, p := range s.Points {
		m.StdDev += (p.Value - m.Mean) * (p.Value - m.Mean)
	}
	m.StdDev = math.Sqrt(m.StdDev / float64(len(s.Points)))
	if m.Initial != 0 {
		m.DeltaPct = (m.Final - m.Initial) / math.Abs(m.Initial) * 100
	}
	if accuracy {
		m.DeltaPP = points(m.Final) - points(m.Initial)
	}
	return m
}

// normalizeAccuracy converts a 0..1 series to percentage points when every
// value looks like a fraction.
func normalizeAccuracy(m MetricSummary) MetricSummary {
	if !m.Available || m.Max > 1.01 {
		return m
	}
	m.Initial *= 100
	m.Final *= 100
	m.Min *= 100
	m.Max *= 100
	m.Mean *= 100
	m.StdDev *= 100
	m.DeltaPP = m.Final - m.Initial
	return m
}

func points(v float64) float64 {
	if math.Abs(v) <= 1.01 {
		return v * 100
	}
	return v
}

func spikes(s collector.Series) int {
	if len(s.Points) < 3 {
		return 0
	}
	span := s.Points[0].Value
	min, max := span, span
	for _, p := range s.Points {
		min = math.Min(min, p.Value)
		max = math.Max(max, p.Value)
	}
	threshold := (max - min) * 0.1
	if threshold <= 0 {
		return 0
	}
	count := 0
	for i := 1; i < len(s.Points); i++ {
		if s.Points[i].Value-s.Points[i-1].Value > threshold {
			count++
		}
	}
	return count
}

func stability(s collector.Series, spikeCount int) string {
	if len(s.Points) < 3 {
		return "unknown"
	}
	if spikeCount > 1 {
		return "noisy"
	}
	last := len(s.Points) - 1
	quarter := len(s.Points) / 4
	if quarter < 1 {
		quarter = 1
	}
	start := s.Points[last-quarter].Value
	end := s.Points[last].Value
	if end > start*1.1 && start > 0 {
		return "diverging"
	}
	if spikeCount == 1 {
		return "noisy"
	}
	return "stable"
}

func epochs(run collector.Run, loss, acc MetricSummary) int {
	maxStep := 0
	for _, key := range append(append([]string{}, lossKeys...), accKeys...) {
		if s, ok := run.Metrics[key]; ok && len(s.Points) > 0 {
			if step := s.Points[len(s.Points)-1].Step; step > maxStep {
				maxStep = step
			}
		}
	}
	if maxStep > 0 {
		return maxStep
	}
	switch v := run.Config["epochs"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return 0
}

func resources(run collector.Run) ResourceSummary {
	var r ResourceSummary
	if s, ok := run.Series(gpuKeys...); ok {
		r.HasGPU, r.GPUMemoryMB = true, maxValue(s)
	}
	if s, ok := run.Series(cpuKeys...); ok {
		r.HasCPU, r.CPUPercent = true, avgValue(s)
	}
	if s, ok := run.Series(ramKeys...); ok {
		r.HasRAM, r.RAMMB = true, maxValue(s)
	}
	return r
}

func maxValue(s collector.Series) float64 {
	max := 0.0
	for _, p := range s.Points {
		max = math.Max(max, p.Value)
	}
	return max
}

func avgValue(s collector.Series) float64 {
	if len(s.Points) == 0 {
		return 0
	}
	sum := 0.0
	for _, p := range s.Points {
		sum += p.Value
	}
	return sum / float64(len(s.Points))
}

// RunSummary is a compact run used in comparison and improvement reports.
type RunSummary struct {
	JobID           int64             `json:"job_id"`
	Experiment      string            `json:"experiment"`
	Status          string            `json:"status"`
	Worker          string            `json:"worker,omitempty"`
	Hardware        string            `json:"hardware,omitempty"`
	StartedAt       string            `json:"started_at,omitempty"`
	DurationSeconds float64           `json:"duration_seconds"`
	Loss            MetricSummary     `json:"loss"`
	Accuracy        MetricSummary     `json:"accuracy"`
	Params          map[string]string `json:"params,omitempty"`
	Stability       string            `json:"stability,omitempty"`
}

// SummarizeRun reduces a run for comparison tables.
func SummarizeRun(run collector.Run) RunSummary {
	s := SessionFacts(run)
	return RunSummary{
		JobID: run.JobID, Experiment: run.Experiment, Status: run.Status,
		Worker: run.Worker, Hardware: run.Hardware,
		StartedAt:       run.StartedAt.UTC().Format("2006-01-02T15:04:05Z"),
		DurationSeconds: run.Duration.Seconds(),
		Loss:            s.Loss, Accuracy: s.Accuracy, Params: run.Params,
		Stability: s.Stability,
	}
}

// sortedParams returns parameter names in stable order.
func sortedParams(runs []collector.Run) []string {
	seen := map[string]bool{}
	for _, r := range runs {
		for k := range r.Params {
			seen[k] = true
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func prettyParam(key string) string {
	key = strings.ReplaceAll(key, "_", " ")
	key = strings.ReplaceAll(key, ".", " · ")
	return strings.TrimSpace(key)
}
