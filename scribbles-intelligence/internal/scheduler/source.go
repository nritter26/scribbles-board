package scheduler

import (
	"context"
	"time"

	"scribbles-intelligence/internal/analyzer"
	"scribbles-intelligence/internal/collector"
)

// CollectorSource adapts the HTTP collectors to the scheduler.
type CollectorSource struct {
	Collector *collector.Collector
}

// NewCollectorSource builds the production source.
func NewCollectorSource(c *collector.Collector) *CollectorSource {
	return &CollectorSource{Collector: c}
}

// Jobs lists recent jobs.
func (s *CollectorSource) Jobs(ctx context.Context) ([]collector.Job, error) {
	return s.Collector.Scribbles.Jobs(ctx)
}

// Workers lists the fleet.
func (s *CollectorSource) Workers(ctx context.Context) ([]collector.Worker, error) {
	return s.Collector.Scribbles.Workers(ctx)
}

// FetchRun collects a normalized run.
func (s *CollectorSource) FetchRun(ctx context.Context, jobID int64) (collector.Run, []string, error) {
	return s.Collector.FetchRun(ctx, jobID)
}

// ClusterHealth runs the three cluster queries used by the board's dashboard.
// A missing exporter is recorded as unavailable, not zero.
func (s *CollectorSource) ClusterHealth(ctx context.Context) analyzer.ClusterHealth {
	var h analyzer.ClusterHealth
	if s.Collector.Prometheus == nil || s.Collector.Prometheus.BaseURL == "" {
		return h
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	queries := []struct {
		expr string
		set  func(float64)
	}{
		{"100 * (1 - avg(rate(host_cpu_seconds_total{mode=\"idle\"}[5m])))", func(v float64) { h.CPUPercent, h.HasCPU = v, true }},
		{"100 * (1 - (sum(host_memory_available_bytes) / sum(host_memory_total_bytes)))", func(v float64) { h.MemoryPercent, h.HasMemory = v, true }},
		{"max(host_filesystem_used_ratio) * 100", func(v float64) { h.DiskUsedPercent, h.HasDisk = v, true }},
	}
	for _, q := range queries {
		if v, ok, err := s.Collector.Prometheus.Scalar(ctx, q.expr); err == nil && ok {
			q.set(v)
		}
	}
	return h
}
