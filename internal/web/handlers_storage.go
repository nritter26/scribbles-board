package web

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"scribbles/internal/prometheus"
	"scribbles/internal/store"
)

// StorageNode is one host row on the storage page.
type StorageNode struct {
	Name    string
	Used    Gauge
	Read    string
	Written string
	Workers []string
}

// StorageView is the storage page payload.
type StorageView struct {
	Nodes      []StorageNode
	Kind       string
	Models     int
	Datasets   int
	ModelBytes int64
	Error      string
	AIEnabled  bool
}

// NetworkNode is one host row on the network page.
type NetworkNode struct {
	Name      string
	RX        string
	TX        string
	RXErrors  string
	TXErrors  string
	HasErrors bool
	Workers   []string
}

// NetworkView is the network page payload.
type NetworkView struct {
	Nodes     []NetworkNode
	Error     string
	AIEnabled bool
}

func (s *Server) hostClient() *prometheus.Client { return prometheus.New(s.cfg.PrometheusURL) }

func (s *Server) probePrometheus(ctx context.Context) string {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, ok, err := s.hostClient().Scalar(probeCtx, `vector(1)`)
	if err != nil {
		return "Prometheus is not reachable at " + s.cfg.PrometheusURL + ": " + err.Error()
	}
	if !ok {
		return "Prometheus answered without data at " + s.cfg.PrometheusURL
	}
	return ""
}

// queryHost runs one instant query, returning nil on error.
func (s *Server) queryHost(ctx context.Context, expr string) []prometheus.Sample {
	qctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	samples, _ := s.hostClient().Query(qctx, expr)
	return samples
}

// workerNamesByNode maps host names to the pull workers reporting there.
func workerNamesByNode(workers []store.Worker) map[string][]string {
	out := map[string][]string{}
	for _, w := range workers {
		name := strings.TrimSpace(w.ID)
		if name == "" {
			continue
		}
		out[name] = append(out[name], w.ID)
	}
	return out
}

// handleStorage renders filesystem and object-storage state.
func (s *Server) handleStorage(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	view := StorageView{Kind: s.storage.Kind(), AIEnabled: s.cfg.AI()}
	models, _ := s.store.ListModels(ctx)
	datasets, _ := s.store.ListDatasets(ctx)
	view.Models = len(models)
	view.Datasets = len(datasets)
	for _, d := range datasets {
		view.ModelBytes += d.SizeBytes
	}

	workers, _ := s.store.ListWorkers(ctx)
	byWorker := workerNamesByNode(workers)
	if strings.TrimSpace(s.cfg.PrometheusURL) == "" {
		view.Error = "Prometheus is not configured"
		s.render(w, r, "storage", "Storage", view)
		return
	}
	view.Error = s.probePrometheus(ctx)
	if view.Error != "" {
		s.render(w, r, "storage", "Storage", view)
		return
	}

	queries := map[string]string{
		"used":  `max by (job, node) (host_filesystem_used_ratio) * 100`,
		"read":  `sum by (job, node) (rate(host_disk_read_bytes_total[5m]))`,
		"write": `sum by (job, node) (rate(host_disk_written_bytes_total[5m]))`,
	}
	data := map[string][]prometheus.Sample{}
	for key, expr := range queries {
		data[key] = s.queryHost(ctx, expr)
	}
	nodes := map[string]*StorageNode{}
	ensure := func(name string) *StorageNode {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil
		}
		if n, ok := nodes[name]; ok {
			return n
		}
		n := &StorageNode{Name: name}
		nodes[name] = n
		return n
	}
	for _, s := range data["used"] {
		if n := ensure(seriesNode(s.Labels).name()); n != nil {
			n.Used = percentGauge("Filesystem", s.Value, 80, 92)
		}
	}
	for _, s := range data["read"] {
		if n := ensure(seriesNode(s.Labels).name()); n != nil {
			n.Read = formatBytes(s.Value) + "/s"
		}
	}
	for _, s := range data["write"] {
		if n := ensure(seriesNode(s.Labels).name()); n != nil {
			n.Written = formatBytes(s.Value) + "/s"
		}
	}
	for name, n := range nodes {
		n.Workers = byWorker[name]
	}
	for _, n := range nodes {
		view.Nodes = append(view.Nodes, *n)
	}
	sort.Slice(view.Nodes, func(i, j int) bool { return view.Nodes[i].Name < view.Nodes[j].Name })
	s.render(w, r, "storage", "Storage", view)
}

// handleNetwork renders per-host throughput and error counters.
func (s *Server) handleNetwork(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	view := NetworkView{AIEnabled: s.cfg.AI()}
	if strings.TrimSpace(s.cfg.PrometheusURL) == "" {
		view.Error = "Prometheus is not configured"
		s.render(w, r, "network", "Network", view)
		return
	}
	view.Error = s.probePrometheus(ctx)
	if view.Error != "" {
		s.render(w, r, "network", "Network", view)
		return
	}

	data := map[string][]prometheus.Sample{
		"rx":      s.queryHost(ctx, `sum by (job, node) (rate(host_network_receive_bytes_total[5m]))`),
		"tx":      s.queryHost(ctx, `sum by (job, node) (rate(host_network_transmit_bytes_total[5m]))`),
		"rx_errs": s.queryHost(ctx, `sum by (job, node) (rate(host_network_receive_errs_total[5m]))`),
		"tx_errs": s.queryHost(ctx, `sum by (job, node) (rate(host_network_transmit_errs_total[5m]))`),
	}
	workers, _ := s.store.ListWorkers(ctx)
	byWorker := workerNamesByNode(workers)
	nodes := map[string]*NetworkNode{}
	ensure := func(name string) *NetworkNode {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil
		}
		if n, ok := nodes[name]; ok {
			return n
		}
		n := &NetworkNode{Name: name}
		nodes[name] = n
		return n
	}
	for _, s := range data["rx"] {
		if n := ensure(seriesNode(s.Labels).name()); n != nil {
			n.RX = formatBytes(s.Value) + "/s"
		}
	}
	for _, s := range data["tx"] {
		if n := ensure(seriesNode(s.Labels).name()); n != nil {
			n.TX = formatBytes(s.Value) + "/s"
		}
	}
	for _, s := range data["rx_errs"] {
		if n := ensure(seriesNode(s.Labels).name()); n != nil {
			n.RXErrors = formatCheckValue(s.Value, "count") + "/s"
			if s.Value > 0 {
				n.HasErrors = true
			}
		}
	}
	for _, s := range data["tx_errs"] {
		if n := ensure(seriesNode(s.Labels).name()); n != nil {
			n.TXErrors = formatCheckValue(s.Value, "count") + "/s"
			if s.Value > 0 {
				n.HasErrors = true
			}
		}
	}
	for name, n := range nodes {
		n.Workers = byWorker[name]
	}
	for _, n := range nodes {
		view.Nodes = append(view.Nodes, *n)
	}
	sort.Slice(view.Nodes, func(i, j int) bool { return view.Nodes[i].Name < view.Nodes[j].Name })
	s.render(w, r, "network", "Network", view)
}
