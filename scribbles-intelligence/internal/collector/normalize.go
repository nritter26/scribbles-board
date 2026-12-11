package collector

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Normalize joins one job with its metric history, MLflow metadata, artifacts
// and log tail. Every source is optional.
func Normalize(job Job, points []MetricPoint, ml MLflowRun, artifacts []Artifact, logs []string) Run {
	run := Run{
		JobID:        job.ID,
		Status:       strings.ToUpper(strings.TrimSpace(job.Status)),
		Worker:       firstNonEmpty(job.WorkerID, ml.Tags["worker"], ml.Tags["worker_id"], stringConfig(job.Config, "worker")),
		Hardware:     firstNonEmpty(job.Hardware, stringAny(job.Requirements, "accelerator"), ml.Tags["hardware"], ml.Tags["accelerator"], stringConfig(job.Config, "device")),
		Config:       job.Config,
		Params:       map[string]string{},
		Metrics:      map[string]Series{},
		Requirements: job.Requirements,
		MLflowRunID:  firstNonEmpty(job.MLflowRunID, ml.ID),
		Artifacts:    artifacts,
		Logs:         logs,
		Error:        strings.TrimSpace(job.Error),
		GroupID:      job.GroupID,
		GroupName:    job.GroupName,
		CreatedAt:    job.CreatedAt,
	}
	if run.Config == nil {
		run.Config = map[string]any{}
	}
	run.Experiment = firstNonEmpty(
		stringConfig(job.Config, "experiment"),
		stringConfig(job.Config, "experiment_name"),
		prettyName(ml.Name),
		prettyName(job.Title),
		prettyName(job.Type),
		stringConfig(job.Config, "type"),
		"Scribbles job",
	)
	if run.Experiment == "" {
		run.Experiment = "Scribbles job"
	}

	flattenConfig("", job.Config, run.Params)
	for k, v := range ml.Params {
		if _, exists := run.Params[k]; !exists {
			run.Params[k] = v
		}
	}
	delete(run.Params, "type")
	delete(run.Params, "experiment")
	delete(run.Params, "experiment_name")

	run.StartedAt = firstTime(job.StartedAt, ml.StartTime)
	run.FinishedAt = firstTime(job.FinishedAt, ml.EndTime)
	switch {
	case job.DurationSeconds > 0:
		run.Duration = time.Duration(job.DurationSeconds * float64(time.Second))
	case !run.StartedAt.IsZero() && !run.FinishedAt.IsZero() && run.FinishedAt.After(run.StartedAt):
		run.Duration = run.FinishedAt.Sub(run.StartedAt)
	case !ml.StartTime.IsZero() && !ml.EndTime.IsZero() && ml.EndTime.After(ml.StartTime):
		run.Duration = ml.EndTime.Sub(ml.StartTime)
	}

	byKey := map[string][]Point{}
	for _, p := range points {
		if strings.TrimSpace(p.Key) == "" {
			continue
		}
		byKey[p.Key] = append(byKey[p.Key], Point{Step: p.Step, Value: p.Value, Timestamp: p.TS})
	}
	if len(byKey) == 0 {
		// MLflow search returns the latest value per metric; use it when the
		// scheduler did not keep a history.
		for _, p := range ml.Metrics {
			byKey[p.Key] = append(byKey[p.Key], Point{Step: p.Step, Value: p.Value, Timestamp: p.TS})
		}
	}
	for key, pts := range byKey {
		sort.SliceStable(pts, func(i, j int) bool { return pts[i].Step < pts[j].Step })
		run.Metrics[key] = Series{Key: key, Points: pts}
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = earliestMetricTime(run.Metrics)
	}
	return run
}

func earliestMetricTime(metrics map[string]Series) time.Time {
	var earliest time.Time
	for _, s := range metrics {
		for _, p := range s.Points {
			if p.Timestamp.IsZero() {
				continue
			}
			if earliest.IsZero() || p.Timestamp.Before(earliest) {
				earliest = p.Timestamp
			}
		}
	}
	return earliest
}

// flattenConfig turns nested scalar config into dotted keys so comparisons can
// show exactly which hyperparameter changed.
func flattenConfig(prefix string, in map[string]any, out map[string]string) {
	for k, v := range in {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		switch val := v.(type) {
		case map[string]any:
			flattenConfig(key, val, out)
		case nil:
			continue
		case string:
			out[key] = val
		case bool:
			out[key] = strconv.FormatBool(val)
		case float64:
			out[key] = strconv.FormatFloat(val, 'f', -1, 64)
		case int:
			out[key] = strconv.Itoa(val)
		case int64:
			out[key] = strconv.FormatInt(val, 10)
		default:
			out[key] = fmt.Sprint(val)
		}
	}
}

func stringConfig(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	switch v := cfg[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}

func stringAny(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func prettyName(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	parts := strings.FieldsFunc(v, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	for i, p := range parts {
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	return strings.Join(parts, " ")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func firstTime(values ...time.Time) time.Time {
	for _, t := range values {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}
