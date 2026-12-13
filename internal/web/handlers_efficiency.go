package web

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"scribbles/internal/prometheus"
	"scribbles/internal/store"
)

// NodeEfficiency is one row in the per-node resource table.
type NodeEfficiency struct {
	Name  string
	CPU   Gauge
	RAM   Gauge
	GPU   Gauge
	GPUs  int
	Error string
}

// JobEfficiency is one finished run with its measured efficiency figures.
type JobEfficiency struct {
	Job        store.JobRow
	Duration   string
	Throughput string
	PerWatt    string
	GPU        string
	CPU        string
	Epochs     string
}

// EfficiencyView is the resource efficiency page payload.
type EfficiencyView struct {
	Nodes          []NodeEfficiency
	Jobs           []JobEfficiency
	AvgCPU         string
	AvgGPU         string
	AvgThroughput  string
	BestThroughput string
	Error          string
	Window         string
	AIEnabled      bool
}

func (s *Server) handleEfficiency(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	view := EfficiencyView{AIEnabled: s.cfg.AI(), Window: "last 5 minutes"}
	client := prometheus.New(s.cfg.PrometheusURL)

	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	_, probeOK, probeErr := client.Scalar(probeCtx, `vector(1)`)
	cancel()
	if probeErr != nil || !probeOK {
		view.Error = "Prometheus is not reachable at " + s.cfg.PrometheusURL
		if probeErr != nil {
			view.Error += ": " + probeErr.Error()
		}
	} else {
		view.Nodes = nodeEfficiency(ctx, client)
	}

	runs, _ := s.store.ListJobs(ctx, store.JobFilter{Limit: 100})
	var jobs []JobEfficiency
	var cpuSum, gpuSum float64
	var cpuCount, gpuCount int
	var throughputSum float64
	var throughputCount int
	for _, row := range runs {
		if row.Job.LastStatus != "SUCCEEDED" && row.Job.LastStatus != "FAILED" && row.Job.LastStatus != "CANCELLED" {
			continue
		}
		je := efficiencyFor(row)
		if je.GPU == "" || je.GPU == "—" {
			if util := jobGPUUtil(ctx, client, row); util > 0 {
				je.GPU = fmt.Sprintf("%.0f%%", util)
			}
		}
		jobs = append(jobs, je)
		if v, ok := gpuPercent(je.GPU); ok {
			gpuSum += v
			gpuCount++
		}
		if v, ok := cpuPercent(je.CPU); ok {
			cpuSum += v
			cpuCount++
		}
		if v, ok := metricNumber(row, "samples_per_sec", "samples_per_second", "throughput", "throughput_samples_per_sec"); ok && v > 0 {
			throughputSum += v
			throughputCount++
		}
	}
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].Job.Job.ScribblesJobID > jobs[j].Job.Job.ScribblesJobID })
	if len(jobs) > 30 {
		jobs = jobs[:30]
	}
	view.Jobs = jobs
	if cpuCount > 0 {
		view.AvgCPU = fmt.Sprintf("%.1f%%", cpuSum/float64(cpuCount))
	}
	if gpuCount > 0 {
		view.AvgGPU = fmt.Sprintf("%.1f%%", gpuSum/float64(gpuCount))
	}
	if throughputCount > 0 {
		view.AvgThroughput = fmt.Sprintf("%.1f samples/s", throughputSum/float64(throughputCount))
	}
	var best float64
	for _, je := range jobs {
		if v, ok := metricNumberForJob(je.Job, "samples_per_sec", "samples_per_second", "throughput", "throughput_samples_per_sec"); ok && v > best {
			best = v
		}
	}
	if best > 0 {
		view.BestThroughput = fmt.Sprintf("%.1f samples/s", best)
	}
	s.render(w, r, "efficiency", "Efficiency", view)
}

// nodeEfficiency collects per-node CPU, RAM and GPU utilisation once.
func nodeEfficiency(ctx context.Context, client *prometheus.Client) []NodeEfficiency {
	queries := map[string]string{
		"cpu": `100 * (1 - avg by (job, node) (rate(host_cpu_seconds_total{mode="idle"}[5m])))`,
		"ram": `100 * (1 - (sum by (job, node) (host_memory_available_bytes) / sum by (job, node) (host_memory_total_bytes)))`,
		"gpu": `avg by (job, node) (nvidia_smi_utilization_gpu_ratio) * 100`,
	}
	results := map[string][]prometheus.Sample{}
	for key, expr := range queries {
		qctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		samples, err := client.Query(qctx, expr)
		cancel()
		if err == nil {
			results[key] = samples
		}
	}
	nodes := map[string]*NodeEfficiency{}
	ensure := func(name string) *NodeEfficiency {
		if n, ok := nodes[name]; ok {
			return n
		}
		n := &NodeEfficiency{Name: name}
		nodes[name] = n
		return n
	}
	for _, sample := range results["cpu"] {
		n := ensure(seriesNode(sample.Labels).name())
		n.CPU = percentGauge("CPU", sample.Value, 75, 90)
	}
	for _, sample := range results["ram"] {
		n := ensure(seriesNode(sample.Labels).name())
		n.RAM = percentGauge("RAM", sample.Value, 80, 92)
	}
	for _, sample := range results["gpu"] {
		n := ensure(seriesNode(sample.Labels).name())
		n.GPU = percentGauge("GPU", sample.Value, 80, 95)
		n.GPUs++
	}
	out := make([]NodeEfficiency, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, *n)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// jobGPUUtil averages GPU utilisation over a finished job's window when the
// worker id can be matched to an exporter node.
func jobGPUUtil(ctx context.Context, client *prometheus.Client, row store.JobRow) float64 {
	worker := strings.TrimSpace(row.Job.WorkerID)
	if worker == "" || row.Job.StartedAt == nil || row.Job.FinishedAt == nil {
		return 0
	}
	start, err1 := time.Parse(time.RFC3339, *row.Job.StartedAt)
	end, err2 := time.Parse(time.RFC3339, *row.Job.FinishedAt)
	if err1 != nil || err2 != nil || !end.After(start) {
		return 0
	}
	if end.Sub(start) < time.Minute {
		return 0
	}
	window := int64(end.Sub(start).Seconds())
	expr := fmt.Sprintf(`avg_over_time(nvidia_smi_utilization_gpu_ratio{node=~%q}[%ds]) * 100`, ".*"+worker+".*", window)
	qctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	value, ok, err := client.Scalar(qctx, expr)
	if err != nil || !ok {
		return 0
	}
	return value
}

func efficiencyFor(row store.JobRow) JobEfficiency {
	je := JobEfficiency{Job: row, Duration: "—", Throughput: "—", PerWatt: "—", GPU: "—", CPU: "—", Epochs: "—"}
	if row.Snapshot != nil && row.Snapshot.DurationSeconds > 0 {
		je.Duration = formatCheckValue(row.Snapshot.DurationSeconds, "seconds")
	} else if seconds := runDuration(row); seconds > 0 {
		je.Duration = formatCheckValue(seconds, "seconds")
	}
	if v, ok := metricNumberForJob(row, "samples_per_sec", "samples_per_second", "throughput", "throughput_samples_per_sec"); ok && v > 0 {
		je.Throughput = fmt.Sprintf("%.1f samples/s", v)
	} else if total, ok := metricNumberForJob(row, "samples", "num_samples", "dataset_size", "train_samples"); ok && total > 0 {
		if seconds := runDuration(row); seconds > 0 {
			je.Throughput = fmt.Sprintf("%.1f samples/s", total/seconds)
		}
	}
	if v, ok := metricNumberForJob(row, "gpu_utilization", "gpu_util", "gpu_utilization_percent", "gpu_percent"); ok {
		je.GPU = fmt.Sprintf("%.0f%%", v)
	}
	if v, ok := metricNumberForJob(row, "cpu_percent", "cpu_utilization", "cpu_utilization_percent"); ok {
		je.CPU = fmt.Sprintf("%.0f%%", v)
	}
	if v, ok := metricNumberForJob(row, "epochs", "epoch"); ok {
		je.Epochs = fmt.Sprintf("%.0f", v)
		if je.Duration != "—" && v > 0 {
			if seconds := runDuration(row); seconds > 0 {
				je.Duration = fmt.Sprintf("%s (%.1fs/epoch)", je.Duration, seconds/v)
			}
		}
	}
	// Throughput per watt only when the workload reports energy or power.
	if watts, ok := metricNumberForJob(row, "power_watts", "gpu_power_watts"); ok && watts > 0 {
		if v, ok := metricNumberForJob(row, "samples_per_sec", "samples_per_second", "throughput"); ok {
			je.PerWatt = fmt.Sprintf("%.2f samples/s/W", v/watts)
		}
	}
	return je
}

func metricNumber(row store.JobRow, keys ...string) (float64, bool) {
	return metricNumberForJob(row, keys...)
}

func metricNumberForJob(row store.JobRow, keys ...string) (float64, bool) {
	if row.Snapshot == nil {
		return 0, false
	}
	for _, key := range keys {
		if v, ok := row.Snapshot.Metrics[key]; ok {
			return v, true
		}
	}
	return 0, false
}

func gpuPercent(display string) (float64, bool) {
	var v float64
	if _, err := fmt.Sscanf(display, "%f%%", &v); err == nil {
		return v, true
	}
	return 0, false
}

func cpuPercent(display string) (float64, bool) { return gpuPercent(display) }
