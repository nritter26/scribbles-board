// Package reporter turns analyzer facts into the five report types. The
// structured payload is the LLM input; Render produces the final message and
// works without an LLM.
package reporter

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"scribbles-intelligence/internal/analyzer"
)

// Type identifies a report.
type Type string

const (
	Session     Type = "session"
	Comparison  Type = "comparison"
	Improvement Type = "improvement"
	Fleet       Type = "fleet"
	Daily       Type = "daily"
	Weekly      Type = "weekly"
)

// Report is one structured fact set plus its rendered sections.
type Report struct {
	Type        Type
	GeneratedAt time.Time
	Warnings    []string

	Session     *analyzer.Session
	Comparison  *analyzer.Comparison
	Improvement *analyzer.Improvement
	Fleet       *analyzer.Fleet
	Daily       *analyzer.Daily
	// Logs are untrusted context for the LLM only. They are never rendered
	// into the report body.
	Logs []string
}

// NewSession builds a session report.
func NewSession(s analyzer.Session, warnings []string) Report {
	return Report{Type: Session, GeneratedAt: time.Now().UTC(), Session: &s, Warnings: warnings}
}

// WithLogs attaches sanitized log lines for the LLM context.
func (r Report) WithLogs(lines []string) Report {
	r.Logs = lines
	return r
}

// NewComparison builds a comparison report, optionally with its improvement
// analysis for the newest run.
func NewComparison(c analyzer.Comparison) Report {
	return Report{Type: Comparison, GeneratedAt: time.Now().UTC(), Comparison: &c, Warnings: c.Warnings}
}

// NewImprovement builds an improvement report.
func NewImprovement(i analyzer.Improvement) Report {
	return Report{Type: Improvement, GeneratedAt: time.Now().UTC(), Improvement: &i, Warnings: i.Warnings}
}

// NewFleet builds a fleet report.
func NewFleet(f analyzer.Fleet) Report {
	return Report{Type: Fleet, GeneratedAt: time.Now().UTC(), Fleet: &f, Warnings: f.Warnings}
}

// NewDaily builds a daily or weekly report.
func NewDaily(d analyzer.Daily, typ Type) Report {
	if typ != Weekly {
		typ = Daily
	}
	return Report{Type: typ, GeneratedAt: time.Now().UTC(), Daily: &d, Warnings: d.Fleet.Warnings}
}

// Facts returns the structured payload sent to the LLM.
func (r Report) Facts() map[string]any {
	facts := map[string]any{}
	switch r.Type {
	case Session:
		facts["session"] = r.Session
	case Comparison:
		facts["comparison"] = r.Comparison
	case Improvement:
		facts["improvement"] = r.Improvement
	case Fleet:
		facts["fleet"] = r.Fleet
	case Daily, Weekly:
		facts["daily"] = r.Daily
	}
	return facts
}

// FactsJSON serializes the payload deterministically enough for prompts and
// debugging.
func (r Report) FactsJSON() ([]byte, error) {
	payload := map[string]any{
		"type":         r.Type,
		"generated_at": r.GeneratedAt.Format(time.RFC3339),
		"facts":        r.Facts(),
		"warnings":     r.Warnings,
	}
	if len(r.Logs) > 0 {
		payload["logs"] = truncateLogs(r.Logs, 6000)
	}
	return json.MarshalIndent(payload, "", "  ")
}

func truncateLogs(lines []string, maxBytes int) []string {
	var out []string
	total := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if total+len(line) > maxBytes {
			break
		}
		total += len(line)
		out = append(out, line)
		if len(out) >= 40 {
			break
		}
	}
	return out
}

// Title returns the first line of the message.
func (r Report) Title() string {
	switch r.Type {
	case Session:
		if r.Session != nil && strings.EqualFold(r.Session.Status, "FAILED") {
			return "Scribbles Cloud — Training Report (failed)"
		}
		return "Scribbles Cloud — Training Report"
	case Comparison:
		return "Scribbles Cloud — Run Comparison"
	case Improvement:
		return "Scribbles Cloud — Improvement Analysis"
	case Fleet:
		return "Scribbles Cloud — Fleet Report"
	case Weekly:
		return "Scribbles Cloud — Weekly Report"
	default:
		return "Scribbles Cloud — Daily Report"
	}
}

// Render builds the Telegram message. analysis is the LLM narration; when it
// is empty the deterministic analysis is used, so delivery never depends on
// the model.
func (r Report) Render(analysis string) string {
	lines := []string{r.Title()}
	switch r.Type {
	case Session:
		lines = append(lines, r.sessionLines()...)
	case Comparison:
		lines = append(lines, r.comparisonLines()...)
	case Improvement:
		lines = append(lines, r.improvementLines()...)
	case Fleet:
		lines = append(lines, r.fleetLines()...)
	case Daily, Weekly:
		lines = append(lines, r.dailyLines()...)
	}
	analysis = strings.TrimSpace(analysis)
	if analysis == "" {
		analysis = r.DeterministicAnalysis()
	}
	lines = append(lines, "", "🧠 Analysis", analysis)
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// DeterministicAnalysis is the fallback and the source of the recommendation.
func (r Report) DeterministicAnalysis() string {
	switch r.Type {
	case Session:
		return sessionAnalysis(r.Session)
	case Comparison:
		return comparisonAnalysis(r.Comparison)
	case Improvement:
		return improvementAnalysis(r.Improvement)
	case Fleet:
		return fleetAnalysis(r.Fleet)
	case Daily, Weekly:
		return dailyAnalysis(r.Daily)
	}
	return "No analysis available."
}

// Key is the dedupe key for delivery.
func (r Report) Key() string {
	switch r.Type {
	case Session:
		return fmt.Sprintf("session:%d", r.Session.JobID)
	case Comparison:
		return fmt.Sprintf("comparison:%s:%d", r.Comparison.Experiment, r.GeneratedAt.Unix())
	case Improvement:
		return fmt.Sprintf("improvement:%d", r.Improvement.Current.JobID)
	case Fleet:
		return fmt.Sprintf("fleet:%d", r.GeneratedAt.Unix())
	case Daily:
		return fmt.Sprintf("daily:%s", r.Daily.Day)
	case Weekly:
		return fmt.Sprintf("weekly:%s", r.Daily.Day)
	}
	return fmt.Sprintf("report:%d", r.GeneratedAt.Unix())
}
