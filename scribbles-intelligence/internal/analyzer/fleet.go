package analyzer

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"scribbles-intelligence/internal/collector"
)

// ClusterHealth is the optional Prometheus context for a fleet report.
type ClusterHealth struct {
	CPUPercent      float64 `json:"cpu_percent,omitempty"`
	MemoryPercent   float64 `json:"memory_percent,omitempty"`
	DiskUsedPercent float64 `json:"disk_used_percent,omitempty"`
	HasCPU          bool    `json:"has_cpu"`
	HasMemory       bool    `json:"has_memory"`
	HasDisk         bool    `json:"has_disk"`
}

// WorkerStat is one worker's contribution in the report window.
type WorkerStat struct {
	ID                  string  `json:"id"`
	Status              string  `json:"status"`
	Online              bool    `json:"online"`
	Slots               int     `json:"slots"`
	GPU                 string  `json:"gpu,omitempty"`
	GPUMemoryMB         int     `json:"gpu_memory_mb,omitempty"`
	FreeRAMMB           int     `json:"free_ram_mb,omitempty"`
	FreeVRAMMB          int     `json:"free_vram_mb,omitempty"`
	Jobs                int     `json:"jobs"`
	Succeeded           int     `json:"succeeded"`
	Failed              int     `json:"failed"`
	Cancelled           int     `json:"cancelled"`
	SuccessRate         float64 `json:"success_rate"`
	DurationSeconds     float64 `json:"duration_seconds"`
	UtilisationEstimate float64 `json:"utilisation_percent"`
}

// Fleet is the fact sheet for fleet and daily reports.
type Fleet struct {
	Window               string        `json:"window"`
	Workers              []WorkerStat  `json:"workers"`
	ActiveWorkers        int           `json:"active_workers"`
	IdleWorkers          int           `json:"idle_workers"`
	TotalJobs            int           `json:"total_jobs"`
	Succeeded            int           `json:"succeeded"`
	Failed               int           `json:"failed"`
	Cancelled            int           `json:"cancelled"`
	Running              int           `json:"running"`
	UnattributedJobs     int           `json:"unattributed_jobs"`
	SuccessRate          float64       `json:"success_rate"`
	TotalDurationSeconds float64       `json:"total_duration_seconds"`
	MeanDurationSeconds  float64       `json:"mean_duration_seconds"`
	Cluster              ClusterHealth `json:"cluster"`
	Warnings             []string      `json:"warnings,omitempty"`
}

// BuildFleet aggregates jobs and worker heartbeats for one window.
func BuildFleet(workers []collector.Worker, jobs []collector.Job, since, now time.Time, cluster ClusterHealth) Fleet {
	window := now.Sub(since)
	if window <= 0 {
		window = 24 * time.Hour
	}
	f := Fleet{Window: window.Round(time.Minute).String(), Cluster: cluster}
	byWorker := map[string]*WorkerStat{}
	for _, w := range workers {
		stat := &WorkerStat{
			ID: w.ID, Status: w.Status, Online: w.Online, Slots: w.Slots,
			GPU: w.GPU, GPUMemoryMB: w.GPUMemoryMB, FreeRAMMB: w.FreeRAMMB,
			FreeVRAMMB: w.FreeVRAMMB,
		}
		if stat.Slots <= 0 {
			stat.Slots = 1
		}
		if stat.Online {
			f.ActiveWorkers++
		}
		byWorker[w.ID] = stat
	}

	var durationSum float64
	var completed int
	filtered := jobsInWindow(jobs, since, now)
	for _, job := range filtered {
		f.TotalJobs++
		switch strings.ToUpper(job.Status) {
		case "SUCCEEDED":
			f.Succeeded++
			completed++
		case "FAILED":
			f.Failed++
			completed++
		case "CANCELLED":
			f.Cancelled++
			completed++
		case "RUNNING", "SUBMITTING":
			f.Running++
		}
		d := jobDuration(job)
		f.TotalDurationSeconds += d
		durationSum += d
		stat := byWorker[job.WorkerID]
		if stat == nil {
			f.UnattributedJobs++
			continue
		}
		stat.Jobs++
		stat.DurationSeconds += d
		switch strings.ToUpper(job.Status) {
		case "SUCCEEDED":
			stat.Succeeded++
		case "FAILED":
			stat.Failed++
		case "CANCELLED":
			stat.Cancelled++
		}
	}
	if completed > 0 {
		f.SuccessRate = float64(f.Succeeded) / float64(completed) * 100
	}
	if f.TotalJobs > 0 {
		f.MeanDurationSeconds = durationSum / float64(f.TotalJobs)
	}

	ids := make([]string, 0, len(byWorker))
	for id := range byWorker {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := byWorker[ids[i]], byWorker[ids[j]]
		if a.Jobs != b.Jobs {
			return a.Jobs > b.Jobs
		}
		return a.ID < b.ID
	})
	for _, id := range ids {
		stat := byWorker[id]
		decided := stat.Succeeded + stat.Failed + stat.Cancelled
		if decided > 0 {
			stat.SuccessRate = float64(stat.Succeeded) / float64(decided) * 100
		}
		capacity := window.Seconds() * float64(stat.Slots)
		if capacity > 0 {
			stat.UtilisationEstimate = stat.DurationSeconds / capacity * 100
			if stat.UtilisationEstimate > 100 {
				stat.UtilisationEstimate = 100
			}
		}
		if stat.Online && stat.Jobs == 0 {
			f.IdleWorkers++
		}
		f.Workers = append(f.Workers, *stat)
	}
	if len(workers) == 0 {
		f.Warnings = append(f.Warnings, "the scheduler reported no workers")
	}
	if f.UnattributedJobs > 0 {
		f.Warnings = append(f.Warnings, fmt.Sprintf("%d job(s) were not attributed to a worker by the API", f.UnattributedJobs))
	}
	if !cluster.HasCPU && !cluster.HasMemory && !cluster.HasDisk {
		f.Warnings = append(f.Warnings, "Prometheus returned no cluster metrics")
	}
	return f
}

func jobsInWindow(jobs []collector.Job, from, to time.Time) []collector.Job {
	var out []collector.Job
	for _, job := range jobs {
		if job.CreatedAt.IsZero() && job.StartedAt.IsZero() && job.FinishedAt.IsZero() {
			out = append(out, job)
			continue
		}
		for _, at := range []time.Time{job.CreatedAt, job.StartedAt, job.FinishedAt} {
			if !at.IsZero() && !at.Before(from) && !at.After(to) {
				out = append(out, job)
				break
			}
		}
	}
	return out
}

func jobDuration(job collector.Job) float64 {
	if job.DurationSeconds > 0 {
		return job.DurationSeconds
	}
	if !job.StartedAt.IsZero() && !job.FinishedAt.IsZero() && job.FinishedAt.After(job.StartedAt) {
		return job.FinishedAt.Sub(job.StartedAt).Seconds()
	}
	return 0
}

// Daily summarises one calendar day of platform activity.
type Daily struct {
	Day       string         `json:"day"`
	From      time.Time      `json:"from"`
	To        time.Time      `json:"to"`
	Fleet     Fleet          `json:"fleet"`
	ByType    map[string]int `json:"by_type"`
	TopRuns   []RunSummary   `json:"top_runs,omitempty"`
	Anomalies []string       `json:"anomalies,omitempty"`
}

// BuildDaily filters jobs to the window and adds experiment breakdowns.
func BuildDaily(workers []collector.Worker, jobs []collector.Job, runs []collector.Run, from, to time.Time, cluster ClusterHealth) Daily {
	inWindow := jobsInWindow(jobs, from, to)
	fleet := BuildFleet(workers, inWindow, from, to, cluster)
	d := Daily{
		Day:    from.Format("2006-01-02"),
		From:   from,
		To:     to,
		Fleet:  fleet,
		ByType: map[string]int{},
	}
	for _, job := range inWindow {
		name := job.Type
		if name == "" {
			name = "unknown"
		}
		d.ByType[name]++
	}
	// Top successful runs by final accuracy, then lower loss.
	var succeeded []collector.Run
	for _, run := range runs {
		at := run.FinishedAt
		if at.IsZero() {
			at = run.StartedAt
		}
		if !at.IsZero() && (at.Before(from) || at.After(to)) {
			continue
		}
		if strings.EqualFold(run.Status, "SUCCEEDED") {
			succeeded = append(succeeded, run)
		}
	}
	sort.SliceStable(succeeded, func(i, j int) bool {
		a, b := SummarizeRun(succeeded[i]), SummarizeRun(succeeded[j])
		return better(a, b)
	})
	for i, run := range succeeded {
		if i >= 5 {
			break
		}
		d.TopRuns = append(d.TopRuns, SummarizeRun(run))
	}
	if fleet.Failed > 0 {
		rate := float64(fleet.Failed) / float64(maxInt(1, fleet.Failed+fleet.Succeeded)) * 100
		if rate >= 25 {
			d.Anomalies = append(d.Anomalies, fmt.Sprintf("%.0f%% of completed jobs failed", rate))
		}
	}
	if fleet.IdleWorkers > 0 && fleet.ActiveWorkers > 0 {
		d.Anomalies = append(d.Anomalies, fmt.Sprintf("%d of %d online workers handled no jobs", fleet.IdleWorkers, fleet.ActiveWorkers))
	}
	return d
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
