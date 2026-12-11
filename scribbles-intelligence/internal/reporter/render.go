package reporter

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"scribbles-intelligence/internal/analyzer"
)

func (r Report) sessionLines() []string {
	s := r.Session
	if s == nil {
		return []string{"No session data was available."}
	}
	lines := []string{
		"Experiment: " + nonEmpty(s.Experiment, "Scribbles job"),
		fmt.Sprintf("Job: #%d", s.JobID),
		"Worker: " + workerLine(s.Worker, s.Hardware),
		"Duration: " + durationLine(s.DurationSeconds),
		"Status: " + nonEmpty(s.Status, "unknown"),
	}
	if s.Status == "FAILED" || s.Status == "CANCELLED" {
		lines = append(lines, "Error: "+nonEmpty(s.Error, "the scheduler did not report an error message"))
	}

	if s.Loss.Available || s.Accuracy.Available {
		lines = append(lines, "", "📊 Training Results")
		if s.Loss.Available {
			lines = append(lines,
				"• Initial loss: "+number(s.Loss.Initial),
				"• Final loss: "+number(s.Loss.Final))
		}
		if s.Accuracy.Available {
			lines = append(lines,
				"• Initial accuracy: "+pct(s.Accuracy.Initial),
				"• Final accuracy: "+pct(s.Accuracy.Final))
		}
		if s.Epochs > 0 {
			lines = append(lines, fmt.Sprintf("• Epochs: %d", s.Epochs))
		}
		if s.Stability != "" && s.Stability != "unknown" {
			lines = append(lines, "• Stability: "+s.Stability)
		}
	}

	improvements := improvementLines(s)
	if len(improvements) > 0 {
		lines = append(lines, "", "📈 Improvements")
		lines = append(lines, improvements...)
	}

	resource := resourceLines(s.Resources)
	if len(resource) > 0 {
		lines = append(lines, "", "🖥️ Resource Usage")
		lines = append(lines, resource...)
	}
	if len(s.Artifacts) > 0 {
		lines = append(lines, "", "📦 Artifacts")
		for i, path := range s.Artifacts {
			if i >= 5 {
				lines = append(lines, fmt.Sprintf("• …and %d more", len(s.Artifacts)-5))
				break
			}
			lines = append(lines, "• "+path)
		}
	}
	lines = appendWarnings(lines, r.Warnings)
	lines = appendWarnings(lines, s.Warnings)
	return lines
}

func (r Report) comparisonLines() []string {
	c := r.Comparison
	if c == nil {
		return []string{"No comparison data was available."}
	}
	lines := []string{"Experiment: " + nonEmpty(c.Experiment, "unknown")}
	counts := map[string]int{}
	for _, run := range c.Runs {
		counts[strings.ToUpper(run.Status)]++
	}
	lines = append(lines, fmt.Sprintf("Runs: %d (%d succeeded, %d failed, %d cancelled)",
		len(c.Runs), counts["SUCCEEDED"], counts["FAILED"], counts["CANCELLED"]))
	lines = append(lines, "", "Runs")
	for _, run := range c.Runs {
		parts := []string{fmt.Sprintf("#%d", run.JobID), nonEmpty(run.Status, "unknown")}
		if run.Hardware != "" {
			parts = append(parts, run.Hardware)
		}
		if run.Worker != "" {
			parts = append(parts, run.Worker)
		}
		if run.Accuracy.Available {
			parts = append(parts, "acc "+pct(run.Accuracy.Final))
		}
		if run.Loss.Available {
			parts = append(parts, "loss "+number(run.Loss.Final))
		}
		if run.DurationSeconds > 0 {
			parts = append(parts, durationLine(run.DurationSeconds))
		}
		lines = append(lines, "• "+strings.Join(parts, " · "))
	}
	if len(c.Differences) > 0 {
		lines = append(lines, "", "⚙️ Hyperparameters that differ")
		for _, diff := range c.Differences {
			values := make([]string, 0, len(c.Runs))
			for _, run := range c.Runs {
				if v, ok := diff.Values[run.JobID]; ok {
					values = append(values, fmt.Sprintf("#%d=%s", run.JobID, v))
				}
			}
			lines = append(lines, "• "+prettyKey(diff.Key)+": "+strings.Join(values, " · "))
		}
	}
	if c.BestJobID != 0 {
		lines = append(lines, "", fmt.Sprintf("🏆 Best run: #%d (%s)", c.BestJobID, c.BestReason))
	}
	for _, reason := range c.Incomparable {
		lines = append(lines, "", "⚠️ Not ranked: "+reason)
	}
	lines = appendWarnings(lines, r.Warnings)
	return lines
}

func (r Report) improvementLines() []string {
	imp := r.Improvement
	if imp == nil {
		return []string{"No improvement data was available."}
	}
	lines := []string{
		"Experiment: " + nonEmpty(imp.Current.Experiment, "unknown"),
		fmt.Sprintf("Current: #%d (%s)", imp.Current.JobID, nonEmpty(imp.Current.Status, "unknown")),
	}
	if imp.Verdict == "first-run" || imp.Baseline.JobID == 0 {
		lines = append(lines, "Baseline: none yet")
	} else {
		lines = append(lines, fmt.Sprintf("Baseline: #%d (%s)", imp.Baseline.JobID, nonEmpty(imp.BaselineKind, "previous successful run")))
	}
	lines = append(lines, "Verdict: "+strings.ToUpper(imp.Verdict))
	if imp.Current.Accuracy.Available && imp.Baseline.Accuracy.Available {
		lines = append(lines, fmt.Sprintf("Accuracy: %s → %s (%+.1f pp)",
			pct(imp.Baseline.Accuracy.Final), pct(imp.Current.Accuracy.Final), imp.AccuracyDeltaPP))
	}
	if imp.Current.Loss.Available && imp.Baseline.Loss.Available {
		lines = append(lines, fmt.Sprintf("Loss: %s → %s (%+.1f%%)",
			number(imp.Baseline.Loss.Final), number(imp.Current.Loss.Final), imp.LossDeltaPct))
	}
	if imp.HasEffectSize {
		lines = append(lines, fmt.Sprintf("Effect size: %+.1fσ versus earlier successful runs", imp.EffectSize))
	}
	if len(imp.ChangedParams) > 0 {
		lines = append(lines, "Changed: "+strings.Join(imp.ChangedParams, ", "))
	}
	if len(imp.Reasons) > 0 {
		lines = append(lines, "", "Why")
		for _, reason := range imp.Reasons {
			lines = append(lines, "• "+reason)
		}
	}
	lines = appendWarnings(lines, r.Warnings)
	return lines
}

func (r Report) fleetLines() []string {
	f := r.Fleet
	if f == nil {
		return []string{"No fleet data was available."}
	}
	lines := []string{
		"Window: " + nonEmpty(f.Window, "current"),
		fmt.Sprintf("Workers: %d online · %d idle", f.ActiveWorkers, f.IdleWorkers),
		fmt.Sprintf("Jobs: %d (✓ %d, ✗ %d, cancelled %d, running %d)",
			f.TotalJobs, f.Succeeded, f.Failed, f.Cancelled, f.Running),
	}
	if f.TotalJobs > 0 {
		lines = append(lines,
			fmt.Sprintf("Success rate: %.1f%%", f.SuccessRate),
			"Training time: total "+durationLine(f.TotalDurationSeconds)+" · mean "+durationLine(f.MeanDurationSeconds))
	}
	if f.Cluster.HasCPU || f.Cluster.HasMemory || f.Cluster.HasDisk {
		var parts []string
		if f.Cluster.HasCPU {
			parts = append(parts, fmt.Sprintf("CPU %.0f%%", f.Cluster.CPUPercent))
		}
		if f.Cluster.HasMemory {
			parts = append(parts, fmt.Sprintf("memory %.0f%%", f.Cluster.MemoryPercent))
		}
		if f.Cluster.HasDisk {
			parts = append(parts, fmt.Sprintf("disk %.0f%%", f.Cluster.DiskUsedPercent))
		}
		lines = append(lines, "Cluster: "+strings.Join(parts, " · "))
	}
	if len(f.Workers) > 0 {
		lines = append(lines, "", "👷 Worker contribution")
		for _, w := range f.Workers {
			parts := []string{w.ID, fmt.Sprintf("%d jobs", w.Jobs)}
			if w.Jobs > 0 {
				parts = append(parts, fmt.Sprintf("%.0f%% success", w.SuccessRate))
			}
			if w.DurationSeconds > 0 {
				parts = append(parts, durationLine(w.DurationSeconds))
			}
			if w.Slots > 0 {
				parts = append(parts, fmt.Sprintf("%.0f%% utilisation", w.UtilisationEstimate))
			}
			if w.GPU != "" {
				parts = append(parts, w.GPU)
			}
			if w.Online {
				parts = append(parts, "online")
			} else {
				parts = append(parts, "offline")
			}
			lines = append(lines, "• "+strings.Join(parts, " · "))
		}
	}
	lines = appendWarnings(lines, r.Warnings)
	return lines
}

func (r Report) dailyLines() []string {
	d := r.Daily
	if d == nil {
		return []string{"No daily data was available."}
	}
	label := "Day"
	if r.Type == Weekly {
		label = "Week ending"
	}
	lines := []string{
		label + ": " + nonEmpty(d.Day, "unknown"),
		fmt.Sprintf("Jobs: %d (✓ %d, ✗ %d, cancelled %d, running %d)",
			d.Fleet.TotalJobs, d.Fleet.Succeeded, d.Fleet.Failed, d.Fleet.Cancelled, d.Fleet.Running),
	}
	if d.Fleet.TotalJobs > 0 {
		lines = append(lines,
			fmt.Sprintf("Success rate: %.1f%%", d.Fleet.SuccessRate),
			"Training time: "+durationLine(d.Fleet.TotalDurationSeconds))
	}
	if len(d.ByType) > 0 {
		names := make([]string, 0, len(d.ByType))
		for name := range d.ByType {
			names = append(names, name)
		}
		sort.Slice(names, func(i, j int) bool {
			if d.ByType[names[i]] != d.ByType[names[j]] {
				return d.ByType[names[i]] > d.ByType[names[j]]
			}
			return names[i] < names[j]
		})
		var parts []string
		for i, name := range names {
			if i >= 6 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s %d", name, d.ByType[name]))
		}
		lines = append(lines, "Experiments: "+strings.Join(parts, " · "))
	}
	if len(d.TopRuns) > 0 {
		lines = append(lines, "", "🏆 Top runs")
		for _, run := range d.TopRuns {
			parts := []string{fmt.Sprintf("#%d", run.JobID), run.Experiment}
			if run.Accuracy.Available {
				parts = append(parts, "acc "+pct(run.Accuracy.Final))
			}
			if run.Loss.Available {
				parts = append(parts, "loss "+number(run.Loss.Final))
			}
			lines = append(lines, "• "+strings.Join(parts, " · "))
		}
	}
	if d.Fleet.ActiveWorkers > 0 {
		lines = append(lines, fmt.Sprintf("Workers: %d online · %d idle · %d unattributed jobs",
			d.Fleet.ActiveWorkers, d.Fleet.IdleWorkers, d.Fleet.UnattributedJobs))
	}
	if len(d.Anomalies) > 0 {
		lines = append(lines, "", "⚠️ Anomalies")
		for _, a := range d.Anomalies {
			lines = append(lines, "• "+a)
		}
	}
	lines = appendWarnings(lines, r.Warnings)
	return lines
}

func sessionAnalysis(s *analyzer.Session) string {
	if s == nil {
		return "No session data was available."
	}
	if strings.EqualFold(s.Status, "FAILED") || strings.EqualFold(s.Status, "CANCELLED") {
		reason := nonEmpty(s.Error, "the scheduler did not report an error message")
		return "The run did not complete: " + reason + "\nRecommendation: inspect the Loki tail for the failing stage, fix the cause, then retry."
	}
	var lines []string
	switch s.Stability {
	case "stable":
		lines = append(lines, "The loss curve was stable with no sustained divergence.")
	case "noisy":
		lines = append(lines, "The loss curve was noisy, so the final value may vary between seeds.")
	case "diverging":
		lines = append(lines, "The loss curve was still rising near the end; the run had not converged.")
	}
	if s.Accuracy.Available {
		lines = append(lines, fmt.Sprintf("Accuracy finished at %s.", pct(s.Accuracy.Final)))
	}
	recommendation := "Recommendation: no action needed; register the artifact if this is the best run so far."
	switch {
	case s.Stability == "diverging":
		recommendation = "Recommendation: lower the learning rate or add gradient clipping before another run."
	case s.Accuracy.Available && s.Accuracy.Final < 80:
		recommendation = "Recommendation: try a larger model or a longer schedule before promoting this run."
	case s.Epochs > 0 && s.Epochs < 30 && s.Accuracy.Available:
		recommendation = "Recommendation: test a longer schedule to see whether accuracy still improves."
	case !s.Accuracy.Available && !s.Loss.Available:
		recommendation = "Recommendation: make the worker log per-epoch loss and accuracy so future reports can analyze the run."
	}
	lines = append(lines, recommendation)
	return strings.Join(lines, "\n")
}

func comparisonAnalysis(c *analyzer.Comparison) string {
	if c == nil || len(c.Runs) == 0 {
		return "No comparison data was available."
	}
	if len(c.Incomparable) > 0 {
		return "The runs are not directly comparable: " + strings.Join(c.Incomparable, "; ") + "."
	}
	var lines []string
	if c.BestJobID != 0 {
		lines = append(lines, fmt.Sprintf("Run #%d ranked first on %s.", c.BestJobID, c.BestReason))
	}
	if len(c.Differences) > 0 {
		lines = append(lines, "The sweep varied "+strings.Join(c.ParamKeys(), ", ")+".")
	} else {
		lines = append(lines, "The runs used identical hyperparameters, so differences are likely noise or hardware variance.")
	}
	if len(c.Warnings) > 0 {
		lines = append(lines, c.Warnings[0])
	}
	return strings.Join(lines, "\n")
}

func improvementAnalysis(i *analyzer.Improvement) string {
	if i == nil {
		return "No improvement data was available."
	}
	switch i.Verdict {
	case "first-run":
		return "This is the first successful run of the experiment, so there is no baseline to beat yet."
	case "improved":
		return fmt.Sprintf("The new run beat #%d on the measured metrics. Confirm the change with one repeat before promoting it.", i.Baseline.JobID)
	case "regressed":
		return fmt.Sprintf("The new run did not beat #%d. Re-check the changed hyperparameters or data before replacing the current best.", i.Baseline.JobID)
	case "mixed":
		return "One metric improved while another regressed, or the curve was unstable; treat the comparison as inconclusive."
	default:
		return fmt.Sprintf("The difference from #%d is inside the noise band, so this is not a clear improvement.", i.Baseline.JobID)
	}
}

func fleetAnalysis(f *analyzer.Fleet) string {
	if f == nil {
		return "No fleet data was available."
	}
	var lines []string
	if len(f.Workers) > 0 {
		top := f.Workers[0]
		lines = append(lines, fmt.Sprintf("%s contributed the most jobs (%d).", top.ID, top.Jobs))
	}
	if f.IdleWorkers > 0 {
		lines = append(lines, fmt.Sprintf("%d online worker(s) handled no jobs in this window.", f.IdleWorkers))
	}
	if f.Failed > 0 {
		lines = append(lines, fmt.Sprintf("%d job(s) failed; inspect their Loki tails and worker memory pressure before retrying.", f.Failed))
	}
	if len(lines) == 0 {
		lines = append(lines, "No worker activity was recorded in this window.")
	}
	return strings.Join(lines, "\n")
}

func dailyAnalysis(d *analyzer.Daily) string {
	if d == nil {
		return "No daily data was available."
	}
	lines := []string{fmt.Sprintf("The platform completed %d job(s) with a %.1f%% success rate.", d.Fleet.TotalJobs, d.Fleet.SuccessRate)}
	if len(d.ByType) > 0 {
		var names []string
		top := 0
		name := ""
		for n, count := range d.ByType {
			names = append(names, n)
			if count > top {
				top, name = count, n
			}
		}
		sort.Strings(names)
		if name != "" {
			lines = append(lines, fmt.Sprintf("%s was the busiest experiment (%d job(s)).", name, top))
		}
	}
	if len(d.Anomalies) > 0 {
		lines = append(lines, "Investigate: "+strings.Join(d.Anomalies, "; ")+".")
	} else {
		lines = append(lines, "No platform-wide anomalies were detected in this window.")
	}
	return strings.Join(lines, "\n")
}

func improvementLines(s *analyzer.Session) []string {
	var out []string
	if s.Loss.Available && s.Loss.Initial != 0 {
		if s.Loss.DeltaPct < -0.5 {
			out = append(out, fmt.Sprintf("• Loss decreased by %.0f%%", -s.Loss.DeltaPct))
		} else if s.Loss.DeltaPct > 0.5 {
			out = append(out, fmt.Sprintf("• Loss increased by %.0f%%", s.Loss.DeltaPct))
		}
	}
	if s.Accuracy.Available && math.Abs(s.Accuracy.DeltaPP) >= 0.05 {
		if s.Accuracy.DeltaPP > 0 {
			out = append(out, fmt.Sprintf("• Accuracy improved by %.1f percentage points.", s.Accuracy.DeltaPP))
		} else {
			out = append(out, fmt.Sprintf("• Accuracy dropped by %.1f percentage points.", -s.Accuracy.DeltaPP))
		}
	}
	if len(out) > 0 && strings.EqualFold(s.Status, "SUCCEEDED") {
		out = append(out, "• Training completed successfully.")
	}
	return out
}

func resourceLines(r analyzer.ResourceSummary) []string {
	var out []string
	if r.HasGPU && r.GPUMemoryMB > 0 {
		out = append(out, "• Peak GPU memory: "+memoryLine(r.GPUMemoryMB))
	}
	if r.HasCPU && r.CPUPercent > 0 {
		out = append(out, fmt.Sprintf("• Average CPU utilization: %.0f%%", r.CPUPercent))
	}
	if r.HasRAM && r.RAMMB > 0 {
		out = append(out, "• Peak RAM: "+memoryLine(r.RAMMB))
	}
	return out
}

func workerLine(worker, hardware string) string {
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

func durationLine(seconds float64) string {
	if seconds <= 0 {
		return "not reported"
	}
	d := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	switch {
	case d >= time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	case d >= time.Minute:
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
}

func memoryLine(mb float64) string {
	if mb >= 1024 {
		return fmt.Sprintf("%.1f GB", mb/1024)
	}
	return fmt.Sprintf("%.0f MB", mb)
}

func pct(v float64) string {
	return strconv.FormatFloat(v, 'f', 1, 64) + "%"
}

func number(v float64) string {
	return strconv.FormatFloat(v, 'f', 4, 64)
}

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}

func prettyKey(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "_", " "), ".", " · ")
}

func appendWarnings(lines []string, warnings []string) []string {
	seen := map[string]bool{}
	var unique []string
	for _, w := range warnings {
		w = strings.TrimSpace(w)
		if w == "" || seen[w] {
			continue
		}
		seen[w] = true
		unique = append(unique, w)
	}
	if len(unique) == 0 {
		return lines
	}
	lines = append(lines, "", "⚠️ Notes")
	for _, w := range unique {
		lines = append(lines, "• "+w)
	}
	return lines
}

// SplitMessage breaks a message into Telegram-sized chunks at line boundaries.
func SplitMessage(message string, limit int) []string {
	if limit <= 0 {
		limit = 4000
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return nil
	}
	if len([]rune(message)) <= limit {
		return []string{message}
	}
	var chunks []string
	var current strings.Builder
	currentLen := 0
	for _, line := range strings.Split(message, "\n") {
		runeLen := len([]rune(line))
		if currentLen > 0 && currentLen+runeLen+1 > limit {
			chunks = append(chunks, strings.TrimSpace(current.String()))
			current.Reset()
			currentLen = 0
		}
		if runeLen > limit {
			line = string([]rune(line)[:limit])
			runeLen = len([]rune(line))
		}
		if currentLen > 0 {
			current.WriteString("\n")
			currentLen++
		}
		current.WriteString(line)
		currentLen += runeLen
	}
	if strings.TrimSpace(current.String()) != "" {
		chunks = append(chunks, strings.TrimSpace(current.String()))
	}
	return chunks
}
