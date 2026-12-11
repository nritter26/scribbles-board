package collector

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// FetchRun collects everything required for a session report. Optional sources
// fail soft and become warnings; the job itself must exist.
func (c *Collector) FetchRun(ctx context.Context, jobID int64) (Run, []string, error) {
	job, err := c.Scribbles.Job(ctx, jobID)
	if err != nil {
		return Run{}, nil, err
	}
	var warnings []string

	points, err := c.Scribbles.Metrics(ctx, jobID)
	if err != nil {
		warnings = append(warnings, "metric history unavailable: "+err.Error())
	}

	var runML MLflowRun
	runID := strings.TrimSpace(job.MLflowRunID)
	if runID != "" && c.MLflow != nil && c.MLflow.BaseURL != "" {
		if ml, err := c.MLflow.GetRun(ctx, runID); err == nil {
			runML = ml
		} else {
			warnings = append(warnings, "MLflow run unavailable: "+err.Error())
		}
	}

	var artifacts []Artifact
	if runML.ID != "" {
		if a, err := c.MLflow.Artifacts(ctx, runML.ID); err == nil {
			artifacts = a
		} else {
			warnings = append(warnings, "MLflow artifacts unavailable: "+err.Error())
		}
	}

	var logs []string
	if c.Loki != nil && c.Loki.BaseURL != "" {
		if lines, err := c.Loki.QueryRange(ctx, QueryForJob(fmt.Sprint(jobID)), c.LogTail, 24*time.Hour); err == nil {
			// Loki returns newest first; reports read chronologically.
			for i := len(lines) - 1; i >= 0; i-- {
				logs = append(logs, lines[i])
			}
		} else {
			warnings = append(warnings, "Loki logs unavailable: "+err.Error())
		}
	}

	run := Normalize(job, points, runML, artifacts, logs)
	return run, warnings, nil
}
