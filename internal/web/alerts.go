package web

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"scribbles/internal/prometheus"
	"scribbles/internal/store"
)

// infraAlertInterval is how often threshold checks run. Crossings are
// edge-triggered, so the interval only delays detection, never repeats.
const infraAlertInterval = time.Minute

// StartInfraAlerts watches GPU temperature, edge battery charge, Kubernetes
// node readiness and artifact failures. Alerts go through the same ntfy and
// Telegram channels as job events and honour their per-kind subscriptions.
func (s *Server) StartInfraAlerts(ctx context.Context) {
	if s.notifier == nil {
		return
	}
	go func() {
		s.checkInfraAlerts(ctx)
		ticker := time.NewTicker(infraAlertInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.checkInfraAlerts(ctx)
			}
		}
	}()
}

func (s *Server) checkInfraAlerts(ctx context.Context) {
	settings := s.notifier.Settings(ctx)
	if !settings.NtfyEnabled && !settings.TelegramEnabled {
		return
	}
	if strings.TrimSpace(s.cfg.PrometheusURL) != "" {
		s.checkGPUTemperature(ctx)
		s.checkBattery(ctx)
		s.checkNodeReady(ctx)
	}
	s.checkArtifactFailures(ctx)
}

// alertEdge fires when a condition becomes true and re-arms when it clears.
func (s *Server) alertEdge(ctx context.Context, key string, firing bool, kind, title, body, tags string) {
	state, _ := s.store.GetSetting(ctx, key, "ok")
	if firing {
		if state != "fired" {
			s.notifier.Send(ctx, kind, title, body, tags)
			_ = s.store.SetSetting(ctx, key, "fired")
		}
		return
	}
	if state == "fired" {
		_ = s.store.SetSetting(ctx, key, "ok")
	}
}

// sensorAlert is one monitored entity over its threshold.
type sensorAlert struct {
	Key   string
	Label string
	Value float64
}

func sampleName(s prometheus.Sample, labels ...string) string {
	for _, key := range labels {
		if v := strings.TrimSpace(s.Labels[key]); v != "" {
			return v
		}
	}
	return "unknown"
}

// hotGPUs returns the cards above the temperature threshold.
func hotGPUs(samples []prometheus.Sample, threshold float64) []sensorAlert {
	var out []sensorAlert
	for _, s := range samples {
		if s.Value < threshold {
			continue
		}
		label := sampleName(s, "gpu", "model", "name", "instance")
		node := sampleName(s, "node", "instance")
		out = append(out, sensorAlert{Key: "gpu_temp_" + node + "_" + label, Label: label, Value: s.Value})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Value > out[j].Value })
	return out
}

// lowBatteries returns the edge devices under the charge threshold.
func lowBatteries(samples []prometheus.Sample, threshold float64) []sensorAlert {
	var out []sensorAlert
	for _, s := range samples {
		if s.Value <= 0 || s.Value >= threshold {
			continue
		}
		node := sampleName(s, "node", "instance", "device")
		out = append(out, sensorAlert{Key: "battery_" + node, Label: node, Value: s.Value})
	}
	return out
}

// unreadyNodes returns the nodes whose Ready condition is false.
func unreadyNodes(samples []prometheus.Sample) []string {
	var out []string
	for _, s := range samples {
		if s.Value == 0 {
			continue
		}
		out = append(out, sampleName(s, "node", "instance"))
	}
	sort.Strings(out)
	return out
}

func (s *Server) checkGPUTemperature(ctx context.Context) {
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	samples, err := prometheus.New(s.cfg.PrometheusURL).Query(qctx, `nvidia_smi_temperature_gpu`)
	if err != nil {
		return
	}
	threshold := s.cfg.GPUTempAlertC
	if threshold <= 0 {
		threshold = 85
	}
	for _, hot := range hotGPUs(samples, threshold) {
		s.alertEdge(ctx, "alert_"+hot.Key, true, "gpu.temperature",
			"GPU temperature over threshold",
			fmt.Sprintf("%s is at %.0f°C (threshold %.0f°C)", hot.Label, hot.Value, threshold),
			"thermometer")
	}
}

func (s *Server) checkBattery(ctx context.Context) {
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	samples, err := prometheus.New(s.cfg.PrometheusURL).Query(qctx, `mallard_android_battery_percent`)
	if err != nil || len(samples) == 0 {
		return
	}
	threshold := s.cfg.BatteryAlertPercent
	if threshold <= 0 {
		threshold = 20
	}
	low := lowBatteries(samples, threshold)
	firing := map[string]bool{}
	for _, b := range low {
		firing[b.Key] = true
		s.alertEdge(ctx, "alert_"+b.Key, true, "battery.low",
			"Edge battery is low",
			fmt.Sprintf("%s battery is at %.0f%% (threshold %.0f%%)", b.Label, b.Value, threshold),
			"battery")
	}
	// Re-arm devices that are back above the threshold.
	for _, sample := range samples {
		key := "battery_" + sampleName(sample, "node", "instance", "device")
		if !firing[key] {
			s.alertEdge(ctx, "alert_"+key, false, "battery.low", "", "", "")
		}
	}
}

func (s *Server) checkNodeReady(ctx context.Context) {
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	samples, err := prometheus.New(s.cfg.PrometheusURL).Query(qctx,
		`kube_node_status_condition{condition="Ready",status="true"} == 0`)
	if err != nil {
		return
	}
	unready := unreadyNodes(samples)
	firing := map[string]bool{}
	for _, node := range unready {
		firing[node] = true
		s.alertEdge(ctx, "alert_node_notready_"+node, true, "node.notready",
			"Kubernetes node NotReady",
			node+" has been reporting NotReady", "warning")
	}
	for _, node := range knownNodes(samples) {
		if !firing[node] {
			s.alertEdge(ctx, "alert_node_notready_"+node, false, "node.notready", "", "", "")
		}
	}
}

// knownNodes lists every node the readiness query returned, ready or not.
func knownNodes(samples []prometheus.Sample) []string {
	var out []string
	for _, s := range samples {
		out = append(out, sampleName(s, "node", "instance"))
	}
	sort.Strings(out)
	return out
}

// checkArtifactFailures reports failed jobs whose error mentions artifact or
// upload. It only looks at recent failures so a fresh install does not replay
// the whole history.
func (s *Server) checkArtifactFailures(ctx context.Context) {
	jobs, err := s.store.ListJobs(ctx, store.JobFilter{Status: "FAILED", Limit: 200})
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-6 * time.Hour)
	for _, row := range jobs {
		msg := strings.ToLower(row.Job.LastError)
		if !strings.Contains(msg, "artifact") && !strings.Contains(msg, "upload") {
			continue
		}
		marker := fmt.Sprintf("alert_artifact_%d", row.Job.ScribblesJobID)
		if state, _ := s.store.GetSetting(ctx, marker, ""); state == "sent" {
			continue
		}
		if row.Job.FinishedAt != nil {
			if at, err := time.Parse(time.RFC3339, *row.Job.FinishedAt); err == nil && at.Before(cutoff) {
				continue
			}
		}
		s.notifier.Send(ctx, "artifact.failed", "Artifact upload failed",
			fmt.Sprintf("Job #%d %s failed while handling an artifact", row.Job.ScribblesJobID, row.Title),
			"warning")
		_ = s.store.SetSetting(ctx, marker, "sent")
	}
}
