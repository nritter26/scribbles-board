package web

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"scribbles/internal/prometheus"
	"scribbles/internal/store"
)

// ClusterCheck is one dashboard check derived from cluster-dashboard.md.
type ClusterCheck struct {
	Group       string
	Name        string
	Description string
	Expr        string
	Origin      string
	Unit        string
	Warn        float64
	Danger      float64
	// LowIsBad flips the thresholds for things like battery charge.
	LowIsBad bool

	Value    float64
	HasValue bool
	Display  string
	State    string
	Error    string
}

// ClusterGroup is a named set of checks.
type ClusterGroup struct {
	Name   string
	Checks []ClusterCheck
}

// ClusterView is the minimal cluster dashboard payload.
type ClusterView struct {
	Checks        []ClusterCheck
	Groups        []ClusterGroup
	NodeCards     []ClusterNode
	GPUs          []prometheus.Sample
	AndroidBatt   float64
	AndroidBattOK bool
	BaseURL       string
	GrafanaURL    string
	Error         string
	PanelSource   int
}

// clusterChecks is the minimal set of checks: fleet reachability, the MPC host,
// GPUs, Kubernetes workload health and the Android edge device. Expressions and
// panel references come from cluster-dashboard.md.
func clusterChecks() []ClusterCheck {
	return []ClusterCheck{
		{Group: "Fleet", Name: "k3s nodes ready", Origin: "panel 1 · Workers Online", Unit: "count",
			Description: "Nodes reporting Ready.",
			Expr:        `sum(kube_node_status_condition{condition="Ready",status="true"})`},
		{Group: "Fleet", Name: "MPC exporters", Origin: "panel 1 · Workers Online", Unit: "none",
			Description: "1 when both Vector and Docker exporters on the MPC i7 answer, 0 otherwise.",
			Expr:        `min(up{job=~"mpc-i7-vector|mpc-i7-docker"})`, Danger: 0.5},
		{Group: "Fleet", Name: "Android exporter", Origin: "panel 50 · Exporter", Unit: "none",
			Description: "Edge worker exporter availability.",
			Expr:        `max(mallard_android_up{node="mallard-android-01"})`, Danger: 0.5},

		{Group: "MPC i7 host", Name: "CPU", Origin: "panel 100 · CPU", Unit: "percent", Warn: 80, Danger: 92,
			Description: "Host CPU utilisation.",
			Expr:        `100 * (1 - avg(rate(host_cpu_seconds_total{mode="idle",job="mpc-i7-vector",node="i7g10"}[5m])))`},
		{Group: "MPC i7 host", Name: "Memory", Origin: "panel 101 · Memory", Unit: "percent", Warn: 85, Danger: 93,
			Description: "Host memory used.",
			Expr:        `100 * (1 - (sum(host_memory_available_bytes{job="mpc-i7-vector",node="i7g10"}) / sum(host_memory_total_bytes{job="mpc-i7-vector",node="i7g10"})))`},
		{Group: "MPC i7 host", Name: "Filesystem", Origin: "panel 102 · Filesystem (max)", Unit: "percent", Warn: 80, Danger: 92,
			Description: "Fullest filesystem.",
			Expr:        `max(host_filesystem_used_ratio{job="mpc-i7-vector",node="i7g10"}) * 100`},
		{Group: "MPC i7 host", Name: "Load (1m)", Origin: "panel 43 · Load Average", Unit: "none",
			Description: "One-minute load average.",
			Expr:        `max(host_load1{job="mpc-i7-vector",node="i7g10"})`},

		{Group: "GPU", Name: "Utilisation", Origin: "panel 24 · GPU Utilisation", Unit: "percent",
			Description: "Busiest GPU utilisation.",
			Expr:        `max(nvidia_smi_utilization_gpu_ratio) * 100`},
		{Group: "GPU", Name: "VRAM used", Origin: "panel 25 · VRAM Used", Unit: "percent", Warn: 90, Danger: 97,
			Description: "Busiest GPU VRAM usage.",
			Expr:        `max(nvidia_smi_memory_used_bytes / nvidia_smi_memory_total_bytes) * 100`},
		{Group: "GPU", Name: "Hottest GPU", Origin: "panel 23 · Hottest GPU", Unit: "celsius", Warn: 80, Danger: 90,
			Description: "Highest GPU temperature.",
			Expr:        `max(nvidia_smi_temperature_gpu)`},

		{Group: "Kubernetes", Name: "Pods running", Origin: "panel 4 · Pods Running", Unit: "count",
			Description: "Running pods.",
			Expr:        `sum(kube_pod_status_phase{phase="Running"}) or vector(0)`},
		{Group: "Kubernetes", Name: "Pods pending", Origin: "panel 5 · Pods Pending", Unit: "count", Warn: 1,
			Description: "Pods waiting to be scheduled.",
			Expr:        `sum(kube_pod_status_phase{phase="Pending"}) or vector(0)`},
		{Group: "Kubernetes", Name: "Pods failed", Origin: "panel 6 · Pods Failed", Unit: "count", Danger: 1,
			Description: "Failed pods.",
			Expr:        `sum(kube_pod_status_phase{phase="Failed"}) or vector(0)`},
		{Group: "Kubernetes", Name: "Restarts · 1h", Origin: "panel 7 · Restarts", Unit: "count", Warn: 1,
			Description: "Container restarts in the last hour.",
			Expr:        `sum(increase(kube_pod_container_status_restarts_total[1h])) or vector(0)`},
		{Group: "Kubernetes", Name: "Jobs active", Origin: "panel 80 · Jobs Active", Unit: "count",
			Description: "Active Kubernetes jobs.",
			Expr:        `sum(kube_job_status_active) or vector(0)`},
		{Group: "Kubernetes", Name: "Jobs failed", Origin: "panel 81 · Jobs Failed", Unit: "count", Danger: 1,
			Description: "Failed Kubernetes jobs.",
			Expr:        `sum(kube_job_status_failed) or vector(0)`},

		{Group: "Android edge", Name: "Battery", Origin: "panel 51 · Battery Charge", Unit: "percent", Warn: 25, Danger: 10, LowIsBad: true,
			Description: "Edge device charge.",
			Expr:        `mallard_android_battery_percent{node="mallard-android-01"}`},
		{Group: "Android edge", Name: "Battery temperature", Origin: "panel 53 · Battery Temp", Unit: "celsius", Warn: 40, Danger: 45,
			Description: "Edge device battery temperature.",
			Expr:        `mallard_android_battery_temperature_celsius{node="mallard-android-01"}`},
		{Group: "Android edge", Name: "Uptime", Origin: "panel 56 · Uptime", Unit: "seconds",
			Description: "Edge device uptime.",
			Expr:        `mallard_android_uptime_seconds{node="mallard-android-01"}`},
	}
}

// handleCluster renders the node dashboards and the minimal cluster checks.
func (s *Server) handleCluster(w http.ResponseWriter, r *http.Request) {
	if !s.aiReady(w, r) {
		return
	}
	ctx := r.Context()
	checks := clusterChecks()
	view := ClusterView{Checks: checks, BaseURL: s.cfg.PrometheusURL, GrafanaURL: s.cfg.LinkGrafana, PanelSource: 109}

	client := prometheus.New(s.cfg.PrometheusURL)
	// One probe tells us whether to bother with the rest; an unreachable
	// Prometheus should render quickly with every check marked unknown.
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	_, probeOK, probeErr := client.Scalar(probeCtx, `vector(1)`)
	cancel()
	if probeErr != nil || !probeOK {
		view.Error = "Prometheus is not reachable at " + s.cfg.PrometheusURL
		if probeErr != nil {
			view.Error += ": " + probeErr.Error()
		}
		for i := range view.Checks {
			view.Checks[i].State = "unknown"
		}
		s.render(w, r, "cluster", "Cluster", view)
		return
	}

	workers, _ := s.store.ListWorkers(ctx)
	running, _ := s.store.ListJobs(ctx, store.JobFilter{Status: "RUNNING", Limit: 100})
	nodeCards, nodeErr := collectNodes(ctx, client, workers, running)
	view.NodeCards = nodeCards
	if nodeErr != nil {
		view.Error = "Some node metrics are unavailable: " + nodeErr.Error()
	}

	var wg sync.WaitGroup
	for i := range view.Checks {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			check := &view.Checks[i]
			queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			value, ok, err := client.Scalar(queryCtx, check.Expr)
			cancel()
			if err != nil {
				check.State = "unknown"
				check.Error = err.Error()
				return
			}
			if !ok {
				check.State = "unknown"
				check.Display = "no data"
				return
			}
			check.Value, check.HasValue = value, true
			check.Display = formatCheckValue(value, check.Unit)
			check.State = checkState(*check)
		}()
	}
	wg.Wait()

	gpuCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	view.GPUs, _ = client.Query(gpuCtx, `nvidia_smi_utilization_gpu_ratio * 100`)
	cancel()
	battCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	view.AndroidBatt, view.AndroidBattOK, _ = client.Scalar(battCtx, `mallard_android_battery_percent{node="mallard-android-01"}`)
	cancel()

	for _, group := range clusterGroups(view.Checks) {
		cg := ClusterGroup{Name: group}
		for _, check := range view.Checks {
			if check.Group == group {
				cg.Checks = append(cg.Checks, check)
			}
		}
		view.Groups = append(view.Groups, cg)
	}
	s.render(w, r, "cluster", "Cluster", view)
}

// checkState applies thresholds. A check with no thresholds is informational.
func checkState(c ClusterCheck) string {
	if c.Warn == 0 && c.Danger == 0 {
		return "ok"
	}
	if c.LowIsBad {
		switch {
		case c.Danger > 0 && c.Value <= c.Danger:
			return "danger"
		case c.Warn > 0 && c.Value <= c.Warn:
			return "warn"
		default:
			return "ok"
		}
	}
	switch {
	case c.Danger > 0 && c.Value >= c.Danger:
		return "danger"
	case c.Warn > 0 && c.Value >= c.Warn:
		return "warn"
	default:
		return "ok"
	}
}

// formatCheckValue renders a check value for its unit.
func formatCheckValue(v float64, unit string) string {
	switch unit {
	case "percent":
		return fmt.Sprintf("%.1f%%", v)
	case "celsius":
		return fmt.Sprintf("%.0f °C", v)
	case "seconds":
		if v >= 86400 {
			return fmt.Sprintf("%.1f d", v/86400)
		}
		if v >= 3600 {
			return fmt.Sprintf("%.1f h", v/3600)
		}
		return fmt.Sprintf("%.0f s", v)
	case "bytes":
		return formatBytes(v)
	case "cores":
		return fmt.Sprintf("%.2f", v)
	case "count":
		return fmt.Sprintf("%.0f", v)
	default:
		return strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.3f", v), "0"), ".")
	}
}

func formatBytes(v float64) string {
	const unit = 1024.0
	if v < unit {
		return fmt.Sprintf("%.0f B", v)
	}
	div, exp := unit, 0
	for n := v / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", v/div, "KMGTPE"[exp])
}

// clusterGroups returns the check groups in display order.
func clusterGroups(checks []ClusterCheck) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range checks {
		if !seen[c.Group] {
			seen[c.Group] = true
			out = append(out, c.Group)
		}
	}
	return out
}
