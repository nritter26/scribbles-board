package analyzer

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"scribbles-intelligence/internal/collector"
)

// Improvement compares a new run with the baseline it should beat.
type Improvement struct {
	Current         RunSummary `json:"current"`
	Baseline        RunSummary `json:"baseline"`
	BaselineKind    string     `json:"baseline_kind"`
	Verdict         string     `json:"verdict"`
	AccuracyDeltaPP float64    `json:"accuracy_delta_pp"`
	LossDeltaPct    float64    `json:"loss_delta_pct"`
	EffectSize      float64    `json:"effect_size,omitempty"`
	HasEffectSize   bool       `json:"has_effect_size"`
	ChangedParams   []string   `json:"changed_params,omitempty"`
	Reasons         []string   `json:"reasons"`
	Warnings        []string   `json:"warnings,omitempty"`
}

// AnalyzeImprovement selects a previous successful run of the same experiment
// and decides whether the new one improved. Thresholds are explicit so a small
// noisy change is not called an improvement.
func AnalyzeImprovement(current collector.Run, previous []collector.Run) Improvement {
	imp := Improvement{
		Current:      SummarizeRun(current),
		BaselineKind: "previous successful run",
		Verdict:      "inconclusive",
	}
	if current.Experiment == "" {
		imp.Warnings = append(imp.Warnings, "the current run has no experiment name")
	}

	var candidates []collector.Run
	for _, run := range previous {
		if run.JobID == current.JobID {
			continue
		}
		if !strings.EqualFold(run.Status, "SUCCEEDED") {
			continue
		}
		if current.Experiment != "" && !strings.EqualFold(run.Experiment, current.Experiment) {
			continue
		}
		if !run.StartedAt.IsZero() && !current.StartedAt.IsZero() && run.StartedAt.After(current.StartedAt) {
			continue
		}
		candidates = append(candidates, run)
	}
	if len(candidates) == 0 {
		imp.Verdict = "first-run"
		imp.Reasons = append(imp.Reasons, "no earlier successful run of this experiment exists, so there is no baseline yet")
		return imp
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return runTime(candidates[i]).After(runTime(candidates[j]))
	})
	baseline := candidates[0]
	imp.Baseline = SummarizeRun(baseline)

	accCurrent, accBase := imp.Current.Accuracy, imp.Baseline.Accuracy
	lossCurrent, lossBase := imp.Current.Loss, imp.Baseline.Loss
	haveAcc := accCurrent.Available && accBase.Available
	haveLoss := lossCurrent.Available && lossBase.Available
	if !haveAcc && !haveLoss {
		imp.Reasons = append(imp.Reasons, "neither accuracy nor loss is comparable between the two runs")
		return imp
	}

	accUp := haveAcc && accCurrent.Final-accBase.Final >= 0.5
	accDown := haveAcc && accBase.Final-accCurrent.Final >= 0.5
	imp.AccuracyDeltaPP = accCurrent.Final - accBase.Final
	lossUp := haveLoss && lossCurrent.Final < lossBase.Final*(1-0.02)
	lossDown := haveLoss && lossCurrent.Final > lossBase.Final*(1+0.02)
	imp.LossDeltaPct = 0
	if haveLoss && lossBase.Final != 0 {
		imp.LossDeltaPct = (lossCurrent.Final - lossBase.Final) / math.Abs(lossBase.Final) * 100
	}

	switch {
	case (accUp && !accDown && (!haveLoss || !lossDown)) || (!haveAcc && lossUp):
		imp.Verdict = "improved"
	case (accDown && !accUp && (!haveLoss || !lossUp)) || (!haveAcc && lossDown):
		imp.Verdict = "regressed"
	case haveAcc && haveLoss && ((accUp && lossDown) || (accDown && lossUp)):
		imp.Verdict = "mixed"
	case haveAcc && !accUp && !accDown:
		imp.Verdict = "inconclusive"
		imp.Reasons = append(imp.Reasons, fmt.Sprintf("accuracy changed by %.1f pp, inside the ±0.5 pp noise band", imp.AccuracyDeltaPP))
	case haveLoss && !lossUp && !lossDown:
		imp.Verdict = "inconclusive"
		imp.Reasons = append(imp.Reasons, fmt.Sprintf("loss changed by %.1f%%, inside the ±2%% noise band", imp.LossDeltaPct))
	}

	if haveAcc {
		imp.Reasons = append(imp.Reasons, fmt.Sprintf("final accuracy moved %+.1f pp (%.1f%% → %.1f%%)", imp.AccuracyDeltaPP, accBase.Final, accCurrent.Final))
	}
	if haveLoss {
		direction := "decreased"
		if imp.LossDeltaPct > 0 {
			direction = "increased"
		}
		imp.Reasons = append(imp.Reasons, fmt.Sprintf("final loss %s by %.1f%% (%.4f → %.4f)", direction, math.Abs(imp.LossDeltaPct), lossBase.Final, lossCurrent.Final))
	}
	if imp.Current.Stability == "diverging" || imp.Current.Stability == "noisy" {
		imp.Reasons = append(imp.Reasons, "the current loss curve is "+imp.Current.Stability+", so the gain may not hold")
		if imp.Verdict == "improved" {
			imp.Verdict = "mixed"
		}
	}

	// Effect size against all earlier successes, once there is enough history.
	var prior []float64
	for _, run := range candidates {
		s := SummarizeRun(run)
		if s.Accuracy.Available {
			prior = append(prior, s.Accuracy.Final)
		}
	}
	if accCurrent.Available && len(prior) >= 3 {
		mean, std := meanStd(prior)
		if std > 0 {
			imp.EffectSize = (accCurrent.Final - mean) / std
			imp.HasEffectSize = true
		}
	}
	imp.ChangedParams = changedParams(current, baseline)
	if len(imp.Reasons) == 0 {
		imp.Reasons = append(imp.Reasons, "not enough comparable history to reach a verdict")
	}
	return imp
}

func runTime(r collector.Run) time.Time {
	if !r.FinishedAt.IsZero() {
		return r.FinishedAt
	}
	return r.StartedAt
}

func meanStd(values []float64) (float64, float64) {
	if len(values) == 0 {
		return 0, 0
	}
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	mean := sum / float64(len(values))
	var variance float64
	for _, v := range values {
		variance += (v - mean) * (v - mean)
	}
	return mean, math.Sqrt(variance / float64(len(values)))
}

func changedParams(current, baseline collector.Run) []string {
	keys := map[string]bool{}
	for k := range current.Params {
		keys[k] = true
	}
	for k := range baseline.Params {
		keys[k] = true
	}
	var changed []string
	for k := range keys {
		av, aok := current.Params[k]
		bv, bok := baseline.Params[k]
		if !aok || !bok || av != bv {
			changed = append(changed, k)
		}
	}
	sort.Strings(changed)
	return changed
}
