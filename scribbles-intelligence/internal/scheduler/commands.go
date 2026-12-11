package scheduler

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"scribbles-intelligence/internal/analyzer"
	"scribbles-intelligence/internal/collector"
	"scribbles-intelligence/internal/reporter"
)

// HandleCommand answers a Telegram command. It builds a report on demand and
// returns the text; the bot sends it back to the configured chat.
func (s *Scheduler) HandleCommand(ctx context.Context, command string, args []string) (string, error) {
	switch command {
	case "status":
		return s.statusText(), nil
	case "help", "start":
		return "Scribbles Intelligence commands:\n" +
			"/status — service and delivery state\n" +
			"/session <job_id> — regenerate a run summary\n" +
			"/compare <job_a> <job_b> — compare two runs\n" +
			"/fleet — fleet summary for the last 6 hours\n" +
			"/daily — today's platform report", nil
	case "session":
		id, err := singleID(args)
		if err != nil {
			return "", err
		}
		run, warnings, err := s.source.FetchRun(ctx, id)
		if err != nil {
			return "", err
		}
		facts := analyzer.SessionFacts(run)
		facts.Warnings = append(facts.Warnings, warnings...)
		report := reporter.NewSession(facts, warnings).WithLogs(run.Logs)
		text, _ := s.narrate(ctx, report)
		return report.Render(text), nil
	case "compare":
		if len(args) != 2 {
			return "", fmt.Errorf("usage: /compare <job_a> <job_b>")
		}
		a, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			return "", fmt.Errorf("job_a must be a number")
		}
		b, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return "", fmt.Errorf("job_b must be a number")
		}
		runA, _, err := s.source.FetchRun(ctx, a)
		if err != nil {
			return "", err
		}
		runB, _, err := s.source.FetchRun(ctx, b)
		if err != nil {
			return "", err
		}
		report := reporter.NewComparison(analyzer.Compare([]collector.Run{runA, runB}))
		text, _ := s.narrate(ctx, report)
		return report.Render(text), nil
	case "fleet":
		jobs, err := s.source.Jobs(ctx)
		if err != nil {
			return "", err
		}
		workers, err := s.source.Workers(ctx)
		if err != nil {
			return "", err
		}
		now := s.now()
		since := now.Add(-s.cfg.FleetInterval)
		fleet := analyzer.BuildFleet(workers, jobsSince(jobs, since), since, now, s.source.ClusterHealth(ctx))
		report := reporter.NewFleet(fleet)
		text, _ := s.narrate(ctx, report)
		return report.Render(text), nil
	case "daily":
		jobs, err := s.source.Jobs(ctx)
		if err != nil {
			return "", err
		}
		workers, err := s.source.Workers(ctx)
		if err != nil {
			return "", err
		}
		now := s.now()
		loc := s.cfg.Location()
		local := now.In(loc)
		from := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
		runs := s.runsForWindow(ctx, jobs, from, local, 25)
		daily := analyzer.BuildDaily(workers, jobs, runs, from, local, s.source.ClusterHealth(ctx))
		report := reporter.NewDaily(daily, reporter.Daily)
		text, _ := s.narrate(ctx, report)
		return report.Render(text), nil
	default:
		return "", fmt.Errorf("unknown command %q; try /help", command)
	}
}

func (s *Scheduler) statusText() string {
	last := "never"
	if t, err := s.store.LastReportAt(); err == nil && !t.IsZero() {
		last = t.UTC().Format(time.RFC3339)
	}
	llmState := "disabled"
	if n, ok := s.llm.(interface{ Available() bool }); ok {
		if n.Available() {
			llmState = "ready"
		} else {
			llmState = "open/disabled"
		}
	}
	return fmt.Sprintf("Scribbles Intelligence\nTelegram: configured\nLLM: %s\nReports sent: %d\nScheduler errors: %d\nLast report: %s\nTimezone: %s",
		llmState, s.stats.Reports.Load(), s.stats.Errors.Load(), last, s.cfg.Timezone)
}

func singleID(args []string) (int64, error) {
	if len(args) != 1 {
		return 0, fmt.Errorf("usage: /session <job_id>")
	}
	id, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("job_id must be a positive number")
	}
	return id, nil
}
