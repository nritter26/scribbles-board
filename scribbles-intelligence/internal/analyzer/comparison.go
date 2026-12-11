package analyzer

import (
	"slices"
	"sort"
	"strings"

	"scribbles-intelligence/internal/collector"
)

// ParamDifference is one hyperparameter whose value differs between runs.
type ParamDifference struct {
	Key    string           `json:"key"`
	Values map[int64]string `json:"values"`
}

// Comparison is the fact sheet for a sweep or selected run window.
type Comparison struct {
	Experiment   string            `json:"experiment"`
	Runs         []RunSummary      `json:"runs"`
	Differences  []ParamDifference `json:"differences"`
	BestJobID    int64             `json:"best_job_id,omitempty"`
	BestReason   string            `json:"best_reason,omitempty"`
	Incomparable []string          `json:"incomparable,omitempty"`
	Warnings     []string          `json:"warnings,omitempty"`
}

// Compare builds a comparison. Runs should belong to the same experiment; the
// caller groups them. The analyzer refuses to rank runs with different data.
func Compare(runs []collector.Run) Comparison {
	sorted := append([]collector.Run(nil), runs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].StartedAt.Before(sorted[j].StartedAt)
	})
	c := Comparison{}
	for _, run := range sorted {
		if c.Experiment == "" {
			c.Experiment = run.Experiment
		}
		c.Runs = append(c.Runs, SummarizeRun(run))
	}
	if len(sorted) < 2 {
		c.Warnings = append(c.Warnings, "a comparison needs at least two runs")
		return c
	}

	params := sortedParams(sorted)
	for _, key := range params {
		values := map[int64]string{}
		distinct := map[string]bool{}
		for _, run := range sorted {
			v, ok := run.Params[key]
			if !ok {
				v = "(not set)"
			}
			values[run.JobID] = v
			distinct[v] = true
		}
		if len(distinct) > 1 {
			c.Differences = append(c.Differences, ParamDifference{Key: key, Values: values})
		}
	}

	for _, key := range datasetKeys {
		seen := map[string]bool{}
		for _, run := range sorted {
			v, ok := run.Params[key]
			if !ok {
				continue
			}
			seen[v] = true
		}
		if len(seen) > 1 {
			c.Incomparable = append(c.Incomparable, "runs use different "+prettyParam(key)+" values; ranking would be misleading")
		}
	}
	if len(c.Incomparable) > 0 {
		return c
	}

	bestIndex := -1
	for i, run := range c.Runs {
		if !run.Accuracy.Available && !run.Loss.Available {
			continue
		}
		if strings.EqualFold(run.Status, "FAILED") || strings.EqualFold(run.Status, "CANCELLED") {
			continue
		}
		if bestIndex < 0 || better(run, c.Runs[bestIndex]) {
			bestIndex = i
		}
	}
	if bestIndex >= 0 {
		best := c.Runs[bestIndex]
		c.BestJobID = best.JobID
		switch {
		case best.Accuracy.Available:
			c.BestReason = "highest final accuracy"
		case best.Loss.Available:
			c.BestReason = "lowest final loss"
		}
	} else {
		c.Warnings = append(c.Warnings, "no successful run reported a final metric; no best run selected")
	}
	if len(c.Differences) == 0 {
		c.Warnings = append(c.Warnings, "all compared hyperparameters are identical")
	}
	return c
}

var datasetKeys = []string{"dataset", "dataset_name", "data", "data_dir", "train_data", "train_dir"}

func better(a, b RunSummary) bool {
	if a.Accuracy.Available && b.Accuracy.Available && a.Accuracy.Final != b.Accuracy.Final {
		return a.Accuracy.Final > b.Accuracy.Final
	}
	if a.Loss.Available && b.Loss.Available && a.Loss.Final != b.Loss.Final {
		return a.Loss.Final < b.Loss.Final
	}
	if a.Accuracy.Available != b.Accuracy.Available {
		return a.Accuracy.Available
	}
	return a.DurationSeconds < b.DurationSeconds
}

// ParamKeys returns differing keys for rendering.
func (c Comparison) ParamKeys() []string {
	keys := make([]string, 0, len(c.Differences))
	for _, d := range c.Differences {
		keys = append(keys, d.Key)
	}
	slices.Sort(keys)
	return keys
}
