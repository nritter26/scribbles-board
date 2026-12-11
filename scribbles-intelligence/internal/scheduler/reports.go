package scheduler

import (
	"context"
	"fmt"
	"sort"
	"time"

	"scribbles-intelligence/config"
	"scribbles-intelligence/internal/analyzer"
	"scribbles-intelligence/internal/collector"
	"scribbles-intelligence/internal/reporter"
)

func (s *Scheduler) reportFleet(ctx context.Context, jobs []collector.Job, now time.Time) error {
	if !s.tg.Enabled() {
		return nil
	}
	since := now.Add(-s.cfg.FleetInterval)
	key := "fleet:" + fleetBucket(now, s.cfg.FleetInterval)
	ok, err := s.store.ClaimReport(key, "fleet")
	if err != nil || !ok {
		return err
	}
	workers, err := s.source.Workers(ctx)
	if err != nil {
		s.store.ReleaseReport(key)
		return fmt.Errorf("list workers: %w", err)
	}
	filtered := jobsSince(jobs, since)
	fleet := analyzer.BuildFleet(workers, filtered, since, now, s.source.ClusterHealth(ctx))
	report := reporter.NewFleet(fleet)
	text, err := s.narrate(ctx, report)
	if err != nil {
		s.logger.Printf("fleet using deterministic analysis: %v", err)
	}
	if _, err := s.tg.Send(ctx, report.Render(text)); err != nil {
		s.store.ReleaseReport(key)
		return err
	}
	s.store.ReportSent(key, 0)
	s.recordSend()
	return nil
}

func (s *Scheduler) reportDaily(ctx context.Context, jobs []collector.Job, now time.Time) error {
	if !s.tg.Enabled() {
		return nil
	}
	loc := s.cfg.Location()
	local := now.In(loc)
	from := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	to := local
	key := "daily:" + local.Format("2006-01-02")
	ok, err := s.store.ClaimMarker(key)
	if err != nil || !ok {
		return err
	}
	workers, err := s.source.Workers(ctx)
	if err != nil {
		s.store.ReleaseMarker(key)
		return fmt.Errorf("list workers: %w", err)
	}
	runs := s.runsForWindow(ctx, jobs, from, to, 25)
	daily := analyzer.BuildDaily(workers, jobs, runs, from, to, s.source.ClusterHealth(ctx))
	report := reporter.NewDaily(daily, reporter.Daily)
	text, err := s.narrate(ctx, report)
	if err != nil {
		s.logger.Printf("daily using deterministic analysis: %v", err)
	}
	if _, err := s.tg.Send(ctx, report.Render(text)); err != nil {
		s.store.ReleaseMarker(key)
		return err
	}
	s.recordSend()
	return nil
}

func (s *Scheduler) reportWeekly(ctx context.Context, jobs []collector.Job, now time.Time) error {
	if !s.tg.Enabled() {
		return nil
	}
	loc := s.cfg.Location()
	local := now.In(loc)
	from := local.AddDate(0, 0, -7)
	key := "weekly:" + isoWeek(local)
	ok, err := s.store.ClaimMarker(key)
	if err != nil || !ok {
		return err
	}
	workers, err := s.source.Workers(ctx)
	if err != nil {
		s.store.ReleaseMarker(key)
		return fmt.Errorf("list workers: %w", err)
	}
	runs := s.runsForWindow(ctx, jobs, from, local, 25)
	daily := analyzer.BuildDaily(workers, jobs, runs, from, local, s.source.ClusterHealth(ctx))
	daily.Day = local.Format("2006-01-02")
	report := reporter.NewDaily(daily, reporter.Weekly)
	text, err := s.narrate(ctx, report)
	if err != nil {
		s.logger.Printf("weekly using deterministic analysis: %v", err)
	}
	if _, err := s.tg.Send(ctx, report.Render(text)); err != nil {
		s.store.ReleaseMarker(key)
		return err
	}
	s.recordSend()
	return nil
}

// runsForWindow fetches normalized runs for recent terminal jobs, newest
// first, capped so a daily report cannot stall on a huge fleet.
func (s *Scheduler) runsForWindow(ctx context.Context, jobs []collector.Job, from, to time.Time, limit int) []collector.Run {
	candidates := make([]collector.Job, 0, len(jobs))
	for _, job := range jobs {
		if !job.Terminal() {
			continue
		}
		at := job.CreatedAt
		if at.IsZero() {
			at = job.StartedAt
		}
		if !at.IsZero() && (at.Before(from) || at.After(to)) {
			continue
		}
		candidates = append(candidates, job)
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return jobTime(candidates[i]).After(jobTime(candidates[j]))
	})
	var runs []collector.Run
	for _, job := range candidates {
		if len(runs) >= limit {
			break
		}
		run, _, err := s.source.FetchRun(ctx, job.ID)
		if err != nil {
			s.logger.Printf("report data for job #%d: %v", job.ID, err)
			continue
		}
		runs = append(runs, run)
	}
	return runs
}

func jobsSince(jobs []collector.Job, since time.Time) []collector.Job {
	var out []collector.Job
	for _, job := range jobs {
		at := job.CreatedAt
		if at.IsZero() {
			at = job.StartedAt
		}
		if at.IsZero() || !at.Before(since) {
			out = append(out, job)
		}
	}
	return out
}

func jobTime(job collector.Job) time.Time {
	if !job.FinishedAt.IsZero() {
		return job.FinishedAt
	}
	if !job.StartedAt.IsZero() {
		return job.StartedAt
	}
	return job.CreatedAt
}

func (s *Scheduler) clusterHealth(ctx context.Context) analyzer.ClusterHealth {
	return s.source.ClusterHealth(ctx)
}

// dailyDue reports whether the configured daily time has passed today.
func dailyDue(now time.Time, cfg config.Config) bool {
	loc := cfg.Location()
	local := now.In(loc)
	hour, minute, err := config.ParseClock(cfg.DailyAt)
	if err != nil {
		return false
	}
	scheduled := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, loc)
	return !local.Before(scheduled)
}

// weeklyDue reports whether the configured weekday/time has passed today.
func weeklyDue(now time.Time, cfg config.Config) bool {
	loc := cfg.Location()
	local := now.In(loc)
	day, clock, err := config.ParseWeekly(cfg.WeeklyAt)
	if err != nil {
		return false
	}
	if local.Weekday() != day {
		return false
	}
	scheduled := time.Date(local.Year(), local.Month(), local.Day(), clock[0], clock[1], 0, 0, loc)
	return !local.Before(scheduled)
}

func fleetBucket(now time.Time, interval time.Duration) string {
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	return now.UTC().Truncate(interval).Format("20060102T1504")
}

func fleetDue(now time.Time, interval time.Duration) bool {
	return interval > 0
}

func isoWeek(t time.Time) string {
	year, week := t.ISOWeek()
	return fmt.Sprintf("%04d-W%02d", year, week)
}
