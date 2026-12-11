package scribbles

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// trainingKeys lists the metric names the report understands, in priority
// order. Workers and MLflow exports use different conventions.
var (
	lossKeys = []string{"train_loss", "training_loss", "loss"}
	accKeys  = []string{"val_acc", "validation_accuracy", "val_accuracy", "test_acc", "test_accuracy", "train_acc", "accuracy"}
	gpuKeys  = []string{"peak_gpu_memory_mb", "gpu_memory_mb", "gpu_mem_mb", "peak_gpu_mem_mb"}
	cpuKeys  = []string{"avg_cpu_percent", "cpu_percent", "cpu_utilization"}
	ramKeys  = []string{"peak_ram_mb", "ram_mb", "peak_memory_mb"}
)

type series struct {
	key    string
	points []MetricPoint
}

// BuildTrainingReport summarizes one finished job from its metric history. It
// is deliberately plain text: Telegram renders it without Markdown escaping,
// and a missing metric is omitted instead of being invented.
func BuildTrainingReport(job Job) string {
	lines := []string{"Scribbles Cloud — Training Report"}
	if strings.EqualFold(job.Status, "FAILED") {
		lines[0] = "Scribbles Cloud — Training Report (failed)"
	}
	lines = append(lines,
		"Experiment: "+experimentName(job),
		fmt.Sprintf("Job: #%d", job.ID),
		"Worker: "+workerLine(job),
		"Duration: "+durationLine(job),
	)

	loss := pickSeries(job.History, lossKeys)
	acc := pickSeries(job.History, accKeys)
	if loss != nil || acc != nil || len(job.Metrics) > 0 {
		lines = append(lines, "", "📊 Training Results")
		if loss != nil {
			first, last := firstLast(loss)
			lines = append(lines,
				"• Initial loss: "+formatNumber(first.Value),
				"• Final loss: "+formatNumber(last.Value))
		}
		if acc != nil {
			first, last := firstLast(acc)
			lines = append(lines,
				"• Initial accuracy: "+formatPercent(first.Value),
				"• Final accuracy: "+formatPercent(last.Value))
		}
		if epochs := reportEpochs(job, loss, acc); epochs > 0 {
			lines = append(lines, fmt.Sprintf("• Epochs: %d", epochs))
		}
	}

	improvements := improvementLines(loss, acc)
	if len(improvements) > 0 {
		lines = append(lines, "", "📈 Improvements")
		lines = append(lines, improvements...)
	}

	resources := resourceLines(job)
	if len(resources) > 0 {
		lines = append(lines, "", "🖥️ Resource Usage")
		lines = append(lines, resources...)
	}

	lines = append(lines, "", "🧠 Analysis")
	lines = append(lines, analysisLines(job, loss, acc)...)
	return strings.Join(lines, "\n")
}

func experimentName(job Job) string {
	name := strings.TrimSpace(job.Type)
	if name == "" {
		if v, ok := job.Config["type"].(string); ok {
			name = v
		}
	}
	if name == "" {
		return "Scribbles job"
	}
	parts := strings.FieldsFunc(name, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	for i, p := range parts {
		parts[i] = strings.ToUpper(p)
	}
	return strings.Join(parts, " ")
}

func workerLine(job Job) string {
	worker := strings.TrimSpace(job.WorkerID)
	hardware := strings.TrimSpace(job.Hardware)
	switch {
	case worker != "" && hardware != "":
		return worker + " (" + hardware + ")"
	case worker != "":
		return worker
	case hardware != "":
		return hardware
	default:
		return "not reported by the API"
	}
}

func durationLine(job Job) string {
	seconds := job.DurationSeconds
	if seconds <= 0 && job.StartedAt != "" && job.FinishedAt != "" {
		start, err1 := time.Parse(time.RFC3339, job.StartedAt)
		end, err2 := time.Parse(time.RFC3339, job.FinishedAt)
		if err1 == nil && err2 == nil && end.After(start) {
			seconds = end.Sub(start).Seconds()
		}
	}
	if seconds <= 0 {
		return "not reported"
	}
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	if d >= time.Hour {
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
}

// pickSeries resolves the first known key with at least one point, returning
// points sorted by step.
func pickSeries(points []MetricPoint, keys []string) *series {
	byKey := map[string][]MetricPoint{}
	for _, p := range points {
		byKey[p.Key] = append(byKey[p.Key], p)
	}
	for _, key := range keys {
		pts := byKey[key]
		if len(pts) == 0 {
			continue
		}
		sort.SliceStable(pts, func(i, j int) bool { return pts[i].Step < pts[j].Step })
		return &series{key: key, points: pts}
	}
	return nil
}

func (s *series) value() float64 {
	switch {
	case s == nil || len(s.points) == 0:
		return 0
	default:
		return s.points[len(s.points)-1].Value
	}
}

func firstLast(s *series) (MetricPoint, MetricPoint) {
	return s.points[0], s.points[len(s.points)-1]
}

func reportEpochs(job Job, loss, acc *series) int {
	maxStep := 0
	for _, s := range []*series{loss, acc} {
		if s != nil && len(s.points) > 0 && s.points[len(s.points)-1].Step > maxStep {
			maxStep = s.points[len(s.points)-1].Step
		}
	}
	if maxStep > 0 {
		return maxStep
	}
	if cfgEpochs, ok := job.Config["epochs"].(float64); ok && cfgEpochs > 0 {
		return int(cfgEpochs)
	}
	return 0
}

func improvementLines(loss, acc *series) []string {
	var out []string
	if loss != nil && len(loss.points) > 1 {
		first, last := firstLast(loss)
		if first.Value > 0 {
			change := (first.Value - last.Value) / first.Value * 100
			if change > 0.5 {
				out = append(out, fmt.Sprintf("• Loss decreased by %.0f%%", change))
			} else if change < -0.5 {
				out = append(out, fmt.Sprintf("• Loss increased by %.0f%%", -change))
			}
		}
	}
	if acc != nil && len(acc.points) > 1 {
		first, last := firstLast(acc)
		delta := accuracyPoints(last.Value) - accuracyPoints(first.Value)
		if math.Abs(delta) >= 0.05 {
			if delta > 0 {
				out = append(out, fmt.Sprintf("• Accuracy improved by %.1f percentage points.", delta))
			} else {
				out = append(out, fmt.Sprintf("• Accuracy dropped by %.1f percentage points.", -delta))
			}
		}
	}
	if len(out) > 0 {
		out = append(out, "• Training completed successfully.")
	}
	return out
}

// accuracyPoints converts a fraction (0.946) or a percentage (94.6) to points.
func accuracyPoints(v float64) float64 {
	if math.Abs(v) <= 1.01 {
		return v * 100
	}
	return v
}

func formatPercent(v float64) string {
	return strconv.FormatFloat(accuracyPoints(v), 'f', 1, 64) + "%"
}

func formatNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', 3, 64)
}

func resourceLines(job Job) []string {
	var out []string
	if gpu := pickSeries(job.History, gpuKeys); gpu != nil {
		peak := seriesMax(gpu)
		if peak >= 1024 {
			out = append(out, fmt.Sprintf("• Peak GPU memory: %.1f GB", peak/1024))
		} else if peak > 0 {
			out = append(out, fmt.Sprintf("• Peak GPU memory: %.0f MB", peak))
		}
	}
	if cpu := pickSeries(job.History, cpuKeys); cpu != nil {
		if avg := seriesAvg(cpu); avg > 0 {
			out = append(out, fmt.Sprintf("• Average CPU utilization: %.0f%%", avg))
		}
	}
	if ram := pickSeries(job.History, ramKeys); ram != nil {
		peak := seriesMax(ram)
		if peak >= 1024 {
			out = append(out, fmt.Sprintf("• Peak RAM: %.1f GB", peak/1024))
		} else if peak > 0 {
			out = append(out, fmt.Sprintf("• Peak RAM: %.0f MB", peak))
		}
	}
	return out
}

func seriesMax(s *series) float64 {
	max := 0.0
	for _, p := range s.points {
		if p.Value > max {
			max = p.Value
		}
	}
	return max
}

func seriesAvg(s *series) float64 {
	if len(s.points) == 0 {
		return 0
	}
	sum := 0.0
	for _, p := range s.points {
		sum += p.Value
	}
	return sum / float64(len(s.points))
}

func analysisLines(job Job, loss, acc *series) []string {
	if strings.EqualFold(job.Status, "FAILED") {
		errText := strings.TrimSpace(job.Error)
		if errText == "" {
			errText = "the scheduler did not report an error message"
		}
		return []string{
			"The run failed before completing: " + errText,
			"Recommendation: inspect the Loki logs for the failing stage and retry once the cause is fixed.",
		}
	}
	var lines []string
	if loss != nil && len(loss.points) > 1 {
		if spikes := lossSpikes(loss); spikes > 1 {
			lines = append(lines, fmt.Sprintf("The loss curve showed %d upward spikes, which points to training instability.", spikes))
		} else if firstLastValue(loss, true) > firstLastValue(loss, false) {
			lines = append(lines, "The model showed consistent convergence with no major instability.")
		}
	}
	if acc != nil && len(acc.points) > 1 {
		first, last := firstLast(acc)
		if accuracyPoints(last.Value) >= 90 {
			lines = append(lines, "Validation accuracy reached a strong level for this architecture.")
		}
		if accuracyPoints(last.Value) > accuracyPoints(first.Value) {
			lines = append(lines, "Accuracy improved across the reported epochs.")
		}
	}
	if len(lines) == 0 {
		lines = append(lines, "The run finished successfully; the API did not report enough metric history for a deeper analysis.")
	}
	epochs := reportEpochs(job, loss, acc)
	improving := acc != nil && len(acc.points) > 1 && seriesImproving(acc)
	switch {
	case epochs > 0 && epochs < 30 && improving:
		lines = append(lines, "Recommendation: consider testing a longer training schedule to see whether accuracy improves further.")
	case acc != nil && len(acc.points) > 1 && accuracyPoints(acc.value()) < 80:
		lines = append(lines, "Recommendation: try a larger model or more epochs before promoting this run.")
	default:
		lines = append(lines, "Recommendation: no action needed; register the artifact if this run is the best so far.")
	}
	return lines
}

func firstLastValue(s *series, first bool) float64 {
	if first {
		return s.points[0].Value
	}
	return s.points[len(s.points)-1].Value
}

// lossSpikes counts increases larger than 10% of the curve's range, which is a
// cheap way to flag unstable training without assuming a loss scale.
func lossSpikes(s *series) int {
	if len(s.points) < 3 {
		return 0
	}
	min, max := s.points[0].Value, s.points[0].Value
	for _, p := range s.points {
		min = math.Min(min, p.Value)
		max = math.Max(max, p.Value)
	}
	threshold := (max - min) * 0.1
	if threshold <= 0 {
		return 0
	}
	spikes := 0
	for i := 1; i < len(s.points); i++ {
		if s.points[i].Value-s.points[i-1].Value > threshold {
			spikes++
		}
	}
	return spikes
}

func seriesImproving(s *series) bool {
	if len(s.points) < 2 {
		return false
	}
	return s.points[len(s.points)-1].Value > s.points[0].Value
}
