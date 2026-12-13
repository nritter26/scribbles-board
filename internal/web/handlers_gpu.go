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

// GPUDevice is one accelerator card on the GPU page.
type GPUDevice struct {
	UUID       string
	Name       string
	Arch       string
	CUDA       string
	Node       string
	Driver     string
	Util       Gauge
	VRAM       Gauge
	Temp       Gauge
	Power      string
	PowerLimit string
	History    []float64
	Spark      string
	Jobs       []store.JobRow
}

// GPUSView is the dedicated GPU page payload.
type GPUSView struct {
	Devices    []GPUDevice
	Profiles   []GPUProfile
	NodeNames  []string
	TotalVRAM  string
	UsedVRAM   string
	AvgUtil    string
	TotalPower string
	Error      string
	GrafanaURL string
	AIEnabled  bool
}

// GPUProfile documents why a workload can run on one card but not another.
type GPUProfile struct {
	Name string
	Arch string
	VRAM string
	CUDA string
}

func gpuProfiles() []GPUProfile {
	return []GPUProfile{
		{Name: "GTX 750 Ti", Arch: "Maxwell", VRAM: "2048 MB", CUDA: "legacy runtime constraints"},
		{Name: "GTX 1060", Arch: "Pascal", VRAM: "3072 MB", CUDA: "runtime dependent"},
		{Name: "GTX 1650 SUPER", Arch: "Turing", VRAM: "4096 MB", CUDA: "supported"},
	}
}

func (s *Server) handleGPUs(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	view := GPUSView{Profiles: gpuProfiles(), GrafanaURL: s.cfg.LinkGrafana, AIEnabled: s.cfg.AI()}
	client := prometheus.New(s.cfg.PrometheusURL)

	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	_, probeOK, probeErr := client.Scalar(probeCtx, `vector(1)`)
	cancel()
	if probeErr != nil || !probeOK {
		view.Error = "Prometheus is not reachable at " + s.cfg.PrometheusURL
		if probeErr != nil {
			view.Error += ": " + probeErr.Error()
		}
		s.render(w, r, "gpus", "GPUs", view)
		return
	}

	query := func(expr string) []prometheus.Sample {
		qctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		samples, _ := client.Query(qctx, expr)
		return samples
	}
	info := query(`nvidia_smi_info`)
	util := query(`nvidia_smi_utilization_gpu_ratio * 100`)
	used := query(`nvidia_smi_memory_used_bytes`)
	total := query(`nvidia_smi_memory_total_bytes`)
	temp := query(`nvidia_smi_temperature_gpu`)
	power := query(`nvidia_smi_power_draw_watts`)
	limit := query(`nvidia_smi_power_limit_watts`)

	devices := map[string]*GPUDevice{}
	order := []string{}
	ensure := func(uuid, model string) *GPUDevice {
		uuid = strings.TrimSpace(uuid)
		if uuid == "" {
			uuid = "gpu-" + strings.ToLower(strings.ReplaceAll(model, " ", "-"))
		}
		if d, ok := devices[uuid]; ok {
			if d.Name == "" {
				d.Name = model
			}
			return d
		}
		name := strings.TrimSpace(model)
		if name == "" {
			name = uuid
		}
		arch, cuda := gpuProfile(name)
		d := &GPUDevice{UUID: uuid, Name: name, Arch: arch, CUDA: cuda}
		devices[uuid] = d
		order = append(order, uuid)
		return d
	}
	for _, sample := range info {
		uuid := sample.Labels["uuid"]
		d := ensure(uuid, firstLabel(sample.Labels, "modelName", "model", "name"))
		d.Node = seriesNode(sample.Labels).name()
		d.Driver = firstLabel(sample.Labels, "driver_version", "driver")
	}
	usedByUUID := map[string]float64{}
	totalByUUID := map[string]float64{}
	for _, sample := range total {
		totalByUUID[sample.Labels["uuid"]] = sample.Value
	}
	for _, sample := range used {
		usedByUUID[sample.Labels["uuid"]] = sample.Value
	}
	for _, sample := range util {
		d := ensure(sample.Labels["uuid"], firstLabel(sample.Labels, "modelName", "model", "name"))
		d.Util = percentGauge("Utilisation", sample.Value, 80, 95)
	}
	for _, sample := range temp {
		d := ensure(sample.Labels["uuid"], firstLabel(sample.Labels, "modelName", "model", "name"))
		d.Temp = percentGauge("Temperature", sample.Value, 80, 90)
	}
	for _, sample := range power {
		d := ensure(sample.Labels["uuid"], firstLabel(sample.Labels, "modelName", "model", "name"))
		d.Power = fmt.Sprintf("%.0f W", sample.Value)
	}
	for _, sample := range limit {
		d := ensure(sample.Labels["uuid"], firstLabel(sample.Labels, "modelName", "model", "name"))
		d.PowerLimit = fmt.Sprintf("%.0f W", sample.Value)
	}

	running, _ := s.store.ListJobs(ctx, store.JobFilter{Status: "RUNNING", Limit: 100})

	var totalVRAM, usedVRAM, powerSum, utilSum float64
	var utilCount int
	nodeSet := map[string]bool{}
	for uuid, d := range devices {
		if d.VRAM.Label == "" {
			d.VRAM = percentGauge("VRAM", 0, 85, 95)
			d.VRAM.Display = "no data"
		}
		if t := totalByUUID[uuid]; t > 0 {
			d.VRAM.Display = fmt.Sprintf("%s / %s", formatBytes(usedByUUID[uuid]), formatBytes(t))
			d.VRAM.Percent = clampPercent(usedByUUID[uuid] / t * 100)
			if d.VRAM.Percent >= 95 {
				d.VRAM.Tone = "danger"
			} else if d.VRAM.Percent >= 85 {
				d.VRAM.Tone = "warn"
			} else {
				d.VRAM.Tone = "ok"
			}
			totalVRAM += t
			usedVRAM += usedByUUID[uuid]
		} else if mb := gpuProfileVRAM(d.Name); mb > 0 {
			d.VRAM.Display = fmt.Sprintf("%s / %d MB (nominal)", formatBytes(usedByUUID[uuid]), mb)
		}
		if d.Node != "" {
			nodeSet[d.Node] = true
			for _, job := range running {
				if workerMatchesNode(job.Job.WorkerID, d.Node) {
					d.Jobs = append(d.Jobs, job)
				}
			}
		}
		if d.Util.HasValue {
			utilSum += d.Util.Value
			utilCount++
		}
		if d.Power != "" {
			var watts float64
			if _, err := fmt.Sscanf(d.Power, "%f", &watts); err == nil {
				powerSum += watts
			}
		}
		d.History = gpuHistory(ctx, client, uuid)
		d.Spark = sparkline(d.History)
	}

	for _, uuid := range order {
		view.Devices = append(view.Devices, *devices[uuid])
	}
	sort.SliceStable(view.Devices, func(i, j int) bool {
		return strings.ToLower(view.Devices[i].Node) < strings.ToLower(view.Devices[j].Node)
	})
	for node := range nodeSet {
		view.NodeNames = append(view.NodeNames, node)
	}
	sort.Strings(view.NodeNames)
	view.TotalVRAM = formatBytes(totalVRAM)
	view.UsedVRAM = formatBytes(usedVRAM)
	if utilCount > 0 {
		view.AvgUtil = fmt.Sprintf("%.1f%%", utilSum/float64(utilCount))
	}
	if powerSum > 0 {
		view.TotalPower = fmt.Sprintf("%.0f W", powerSum)
	}
	s.render(w, r, "gpus", "GPUs", view)
}

// gpuHistory returns the last hour of utilisation for one UUID in time order.
func gpuHistory(ctx context.Context, client *prometheus.Client, uuid string) []float64 {
	if uuid == "" {
		return nil
	}
	end := time.Now()
	start := end.Add(-time.Hour)
	qctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	samples, err := client.RangeQuery(qctx, fmt.Sprintf(`nvidia_smi_utilization_gpu_ratio{uuid=%q} * 100`, uuid), start, end, time.Minute)
	if err != nil {
		return nil
	}
	values := make([]float64, 0, len(samples))
	for _, s := range samples {
		values = append(values, clampPercent(s.Value))
	}
	return values
}

// sparkline builds a 100x28 SVG polyline for a value series.
func sparkline(values []float64) string {
	if len(values) < 2 {
		return ""
	}
	var b strings.Builder
	for i, v := range values {
		x := float64(i) / float64(len(values)-1) * 100
		y := 26 - v/100*24
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%.1f,%.1f", x, y)
	}
	return b.String()
}
