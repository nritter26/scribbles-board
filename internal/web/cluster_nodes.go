package web

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"scribbles/internal/prometheus"
	"scribbles/internal/store"
)

// Gauge is one dashboard bar. Percent drives the bar width; Tone drives its
// colour and is derived from the same thresholds as the cluster checks.
type Gauge struct {
	Label    string
	Value    float64
	HasValue bool
	Display  string
	Percent  float64
	Tone     string
	Scaled   bool
}

// NodeGPU is one accelerator attached to a node card.
type NodeGPU struct {
	Name    string
	UUID    string
	Arch    string
	CUDA    string
	Util    Gauge
	VRAM    Gauge
	Temp    Gauge
	Power   string
	HasData bool
}

// ClusterNode is a collapsible per-node dashboard card.
type ClusterNode struct {
	Name        string
	Job         string
	Status      string
	StatusLabel string
	Open        bool
	HasMetrics  bool
	KubeKnown   bool
	KubeReady   bool
	CPU         Gauge
	RAM         Gauge
	Disk        Gauge
	Load        string
	NetRX       string
	NetTX       string
	GPUs        []NodeGPU
	Jobs        []store.JobRow
}

type nodeKey struct {
	node string
	job  string
}

func (k nodeKey) name() string {
	if k.node != "" {
		return k.node
	}
	return k.job
}

// seriesNode derives a node name from common exporter labels.
func seriesNode(labels map[string]string) nodeKey {
	for _, key := range []string{"node", "hostname", "host", "instance"} {
		if v := strings.TrimSpace(labels[key]); v != "" {
			return nodeKey{node: v, job: labels["job"]}
		}
	}
	return nodeKey{job: strings.TrimSpace(labels["job"])}
}

// collectNodes gathers the host and accelerator metrics used by the Cluster
// and GPU pages. Prometheus errors are returned alongside whatever partial
// data was collected so the caller can decide how to report them.
func collectNodes(ctx context.Context, client *prometheus.Client, workers []store.Worker, running []store.JobRow) ([]ClusterNode, error) {
	type query struct {
		expr string
		key  string
	}
	queries := []query{
		{`100 * (1 - avg by (job, node) (rate(host_cpu_seconds_total{mode="idle"}[5m])))`, "cpu"},
		{`100 * (1 - (sum by (job, node) (host_memory_available_bytes) / sum by (job, node) (host_memory_total_bytes)))`, "ram"},
		{`max by (job, node) (host_filesystem_used_ratio) * 100`, "disk"},
		{`max by (job, node) (host_load1)`, "load"},
		{`sum by (job, node) (rate(host_network_receive_bytes_total[5m]))`, "rx"},
		{`sum by (job, node) (rate(host_network_transmit_bytes_total[5m]))`, "tx"},
		{`nvidia_smi_utilization_gpu_ratio * 100`, "gpu_util"},
		{`nvidia_smi_memory_used_bytes`, "gpu_used"},
		{`nvidia_smi_memory_total_bytes`, "gpu_total"},
		{`nvidia_smi_temperature_gpu`, "gpu_temp"},
		{`nvidia_smi_power_draw_watts`, "gpu_power"},
		{`nvidia_smi_info`, "gpu_info"},
	}

	values := make(map[string][]prometheus.Sample, len(queries))
	var mu sync.Mutex
	var firstErr error
	var wg sync.WaitGroup
	for _, q := range queries {
		q := q
		wg.Add(1)
		go func() {
			defer wg.Done()
			qctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			samples, err := client.Query(qctx, q.expr)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && firstErr == nil {
				firstErr = err
			}
			if len(samples) > 0 {
				values[q.key] = samples
			}
		}()
	}
	wg.Wait()

	nodes := map[string]*ClusterNode{}
	byName := func(name string) *ClusterNode {
		key := strings.TrimSpace(name)
		if key == "" {
			return nil
		}
		if n, ok := nodes[key]; ok {
			return n
		}
		n := &ClusterNode{Name: key}
		nodes[key] = n
		return n
	}

	// Host metrics create the primary node list.
	for _, s := range values["cpu"] {
		k := seriesNode(s.Labels)
		if n := byName(k.name()); n != nil {
			n.Job = k.job
			n.HasMetrics = true
			n.CPU = percentGauge("CPU", s.Value, 75, 90)
		}
	}
	for _, s := range values["ram"] {
		if n := byName(seriesNode(s.Labels).name()); n != nil {
			n.RAM = percentGauge("RAM", s.Value, 80, 92)
		}
	}
	for _, s := range values["disk"] {
		if n := byName(seriesNode(s.Labels).name()); n != nil {
			n.Disk = percentGauge("Filesystem", s.Value, 80, 92)
		}
	}
	for _, s := range values["load"] {
		if n := byName(seriesNode(s.Labels).name()); n != nil {
			n.Load = formatCheckValue(s.Value, "none")
		}
	}
	for _, s := range values["rx"] {
		if n := byName(seriesNode(s.Labels).name()); n != nil {
			n.NetRX = formatBytes(s.Value) + "/s"
		}
	}
	for _, s := range values["tx"] {
		if n := byName(seriesNode(s.Labels).name()); n != nil {
			n.NetTX = formatBytes(s.Value) + "/s"
		}
	}

	// GPUs attach to their host when the exporter carries a node label.
	gpuIndex := map[string]*NodeGPU{}
	gpuNode := map[string]*ClusterNode{}
	lookupGPU := func(uuid, model string) (*NodeGPU, *ClusterNode) {
		if g, ok := gpuIndex[uuid]; ok {
			return g, gpuNode[uuid]
		}
		g := &NodeGPU{UUID: uuid, Name: model}
		if g.Name == "" {
			g.Name = uuid
		}
		g.Arch, g.CUDA = gpuProfile(g.Name)
		return g, nil
	}
	for _, s := range values["gpu_info"] {
		uuid := s.Labels["uuid"]
		model := firstLabel(s.Labels, "modelName", "model", "name")
		g, _ := lookupGPU(uuid, model)
		gpuIndex[uuid] = g
	}
	for _, s := range values["gpu_util"] {
		uuid := s.Labels["uuid"]
		g, _ := lookupGPU(uuid, firstLabel(s.Labels, "modelName", "model", "name"))
		gpuIndex[uuid] = g
		g.Util = percentGauge("Utilisation", s.Value, 80, 95)
		g.HasData = true
	}
	total := map[string]float64{}
	for _, s := range values["gpu_total"] {
		total[s.Labels["uuid"]] = s.Value
	}
	for _, s := range values["gpu_used"] {
		uuid := s.Labels["uuid"]
		g, _ := lookupGPU(uuid, firstLabel(s.Labels, "modelName", "model", "name"))
		gpuIndex[uuid] = g
		g.HasData = true
		pct := 0.0
		if total[uuid] > 0 {
			pct = s.Value / total[uuid] * 100
		}
		g.VRAM = percentGauge("VRAM", pct, 85, 95)
		g.VRAM.Display = fmt.Sprintf("%s / %s", formatBytes(s.Value), formatBytes(total[uuid]))
	}
	for _, s := range values["gpu_temp"] {
		uuid := s.Labels["uuid"]
		g, _ := lookupGPU(uuid, firstLabel(s.Labels, "modelName", "model", "name"))
		gpuIndex[uuid] = g
		g.Temp = percentGauge("Temperature", s.Value, 80, 90)
		g.Temp.Display = fmt.Sprintf("%.0f °C", s.Value)
	}
	for _, s := range values["gpu_power"] {
		uuid := s.Labels["uuid"]
		g, _ := lookupGPU(uuid, firstLabel(s.Labels, "modelName", "model", "name"))
		gpuIndex[uuid] = g
		g.Power = fmt.Sprintf("%.0f W", s.Value)
	}
	nodeByJob := func(job string) *ClusterNode {
		if job == "" {
			return nil
		}
		for _, n := range nodes {
			if n.Job == job {
				return n
			}
		}
		return nil
	}
	for uuid, g := range gpuIndex {
		key := nodeKey{}
		// Prefer the info sample's node label, then any accelerator sample.
		for _, s := range values["gpu_info"] {
			if s.Labels["uuid"] == uuid {
				key = seriesNode(s.Labels)
				break
			}
		}
		if key.node == "" && key.job == "" {
			for _, s := range values["gpu_util"] {
				if s.Labels["uuid"] == uuid {
					key = seriesNode(s.Labels)
					break
				}
			}
		}
		n := byName(key.node)
		if n == nil || key.node == "" {
			if host := nodeByJob(key.job); host != nil {
				n = host
			} else {
				n = byName(key.name())
			}
		}
		if n == nil {
			continue
		}
		gpuNode[uuid] = n
		n.GPUs = append(n.GPUs, *g)
	}

	// Kubernetes readiness supplies nodes that do not run the host exporter
	// and tells us when a host should be shown offline.
	kubeReady := map[string]bool{}
	readySamples, _ := client.Query(ctx, `kube_node_status_condition{condition="Ready"}`)
	for _, s := range readySamples {
		name := strings.TrimSpace(s.Labels["node"])
		if name == "" {
			continue
		}
		n := byName(name)
		n.KubeKnown = true
		if s.Labels["status"] == "true" && s.Value == 1 {
			n.KubeReady = true
			kubeReady[name] = true
		}
	}

	// Workers from Scribbles fill in nodes Prometheus cannot see.
	for _, w := range workers {
		if n := byName(w.ID); n != nil {
			if !w.Online {
				n.KubeKnown = true
				n.KubeReady = false
			}
		}
	}

	for _, job := range running {
		for _, n := range nodes {
			if workerMatchesNode(job.Job.WorkerID, n.Name) {
				n.Jobs = append(n.Jobs, job)
			}
		}
	}

	out := make([]ClusterNode, 0, len(nodes))
	for _, n := range nodes {
		switch {
		case n.KubeKnown && !n.KubeReady:
			n.Status = "offline"
		case !n.HasMetrics && n.KubeKnown:
			n.Status = "offline"
		case !n.HasMetrics && len(n.GPUs) == 0:
			n.Status = "unknown"
		case n.busy():
			n.Status = "busy"
		default:
			n.Status = "available"
		}
		n.StatusLabel = map[string]string{
			"offline":   "Offline",
			"busy":      "Busy",
			"available": "Available",
			"unknown":   "No metrics",
		}[n.Status]
		n.Open = n.Status == "busy" || n.Status == "offline"
		out = append(out, *n)
	}
	sortNodes(out)
	return out, firstErr
}

func (n *ClusterNode) busy() bool {
	if n.CPU.HasValue && n.CPU.Value >= 50 {
		return true
	}
	if len(n.Jobs) > 0 {
		return true
	}
	for _, g := range n.GPUs {
		if g.Util.HasValue && g.Util.Value >= 10 {
			return true
		}
	}
	return false
}

// workerMatchesNode compares a Scribbles worker id with an exporter node name.
func workerMatchesNode(worker, node string) bool {
	w := normalizeNodeName(worker)
	n := normalizeNodeName(node)
	if w == "" || n == "" {
		return false
	}
	return w == n || strings.Contains(w, n) || strings.Contains(n, w)
}

func normalizeNodeName(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.NewReplacer("_", "-", ".", "-", " ", "-").Replace(v)
	return v
}

func percentGauge(label string, value, warn, danger float64) Gauge {
	g := Gauge{Label: label, Value: value, HasValue: value == value, Percent: clampPercent(value)}
	g.Display = fmt.Sprintf("%.1f%%", value)
	switch {
	case value >= danger:
		g.Tone = "danger"
	case value >= warn:
		g.Tone = "warn"
	default:
		g.Tone = "ok"
	}
	return g
}

func clampPercent(v float64) float64 {
	if v != v {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func sortNodes(nodes []ClusterNode) {
	rank := map[string]int{"offline": 0, "busy": 1, "available": 2, "unknown": 3}
	for i := 1; i < len(nodes); i++ {
		for j := i; j > 0; j-- {
			a, b := nodes[j-1], nodes[j]
			if rank[a.Status] < rank[b.Status] || (rank[a.Status] == rank[b.Status] && strings.ToLower(a.Name) <= strings.ToLower(b.Name)) {
				break
			}
			nodes[j-1], nodes[j] = b, a
		}
	}
}

// gpuProfile returns a capability profile for a known accelerator. The VRAM
// figure is informational; live totals come from the exporter.
func gpuProfile(model string) (arch, cuda string) {
	m := strings.ToUpper(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "GTX 750"):
		return "Maxwell", "legacy runtime constraints"
	case strings.Contains(m, "GTX 10") || strings.Contains(m, "GTX 1060"):
		return "Pascal", "runtime dependent"
	case strings.Contains(m, "GTX 16"):
		return "Turing", "supported"
	case strings.Contains(m, "RTX 20"):
		return "Turing", "supported"
	case strings.Contains(m, "RTX 30"):
		return "Ampere", "supported"
	case strings.Contains(m, "RTX 40"):
		return "Ada Lovelace", "supported"
	case strings.Contains(m, "TESLA") || strings.Contains(m, "QUADRO"):
		return "Datacenter", "supported"
	}
	return "Unknown", ""
}

// gpuProfileVRAM is the nominal memory for known cards when the exporter does
// not report a total.
func gpuProfileVRAM(model string) int {
	m := strings.ToUpper(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "GTX 750 TI"):
		return 2048
	case strings.Contains(m, "GTX 1060"):
		return 3072
	case strings.Contains(m, "GTX 1650 SUPER"):
		return 4096
	case strings.Contains(m, "GTX 1650"):
		return 4096
	case strings.Contains(m, "GTX 1080 TI"):
		return 11264
	}
	return 0
}

func firstLabel(labels map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(labels[k]); v != "" {
			return v
		}
	}
	return ""
}
