// Package scheduler watches jobs and fires reports on job transitions, group
// completion, and daily/weekly/fleet clocks. It owns no training state.
package scheduler

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"scribbles-intelligence/config"
	"scribbles-intelligence/internal/analyzer"
	"scribbles-intelligence/internal/collector"
	"scribbles-intelligence/internal/llm"
	"scribbles-intelligence/internal/reporter"
	"scribbles-intelligence/internal/state"
)

// Source reads the platform. It is an interface so tests can drive the
// scheduler without HTTP.
type Source interface {
	Jobs(ctx context.Context) ([]collector.Job, error)
	Workers(ctx context.Context) ([]collector.Worker, error)
	FetchRun(ctx context.Context, jobID int64) (collector.Run, []string, error)
	ClusterHealth(ctx context.Context) analyzer.ClusterHealth
}

// Narrator optionally rewrites the analysis paragraph.
type Narrator interface {
	Analyze(ctx context.Context, report reporter.Report) (string, error)
}

// Sender delivers a rendered report.
type Sender interface {
	Enabled() bool
	Send(ctx context.Context, text string) (int64, error)
}

// Stats are exposed on /metrics.
type Stats struct {
	Reports  atomic.Int64
	Errors   atomic.Int64
	LastSent atomic.Int64
}

// Scheduler coordinates collection, analysis and delivery.
type Scheduler struct {
	cfg    config.Config
	store  *state.Store
	source Source
	llm    Narrator
	tg     Sender
	logger *log.Logger
	stats  *Stats
	now    func() time.Time

	mu              sync.Mutex
	lastFleetBucket string
}

// New builds a scheduler.
func New(cfg config.Config, store *state.Store, source Source, narrator Narrator, sender Sender, logger *log.Logger) *Scheduler {
	if logger == nil {
		logger = log.Default()
	}
	return &Scheduler{
		cfg: cfg, store: store, source: source, llm: narrator, tg: sender,
		logger: logger, stats: &Stats{}, now: time.Now,
	}
}

// Stats returns delivery counters.
func (s *Scheduler) Stats() *Stats { return s.stats }

// Run polls until the context is cancelled.
func (s *Scheduler) Run(ctx context.Context) error {
	if err := s.bootstrap(ctx); err != nil {
		s.logger.Printf("intelligence bootstrap: %v", err)
	}
	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()
	if err := s.SyncOnce(ctx); err != nil {
		s.logger.Printf("intelligence sync: %v", err)
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := s.SyncOnce(ctx); err != nil {
				s.stats.Errors.Add(1)
				s.logger.Printf("intelligence sync: %v", err)
			}
		}
	}
}

// bootstrap records every job visible at first start so a new deployment does
// not flood Telegram with history.
func (s *Scheduler) bootstrap(ctx context.Context) error {
	ok, err := s.store.Bootstrapped()
	if err != nil || ok {
		return err
	}
	jobs, err := s.source.Jobs(ctx)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := s.store.MarkSeen(job.ID, job.Status, false); err != nil {
			return err
		}
	}
	if err := s.store.MarkBootstrapped(); err != nil {
		return err
	}
	s.logger.Printf("intelligence bootstrapped with %d existing jobs; no historical reports", len(jobs))
	return nil
}

// SyncOnce runs one poll and any due clock reports.
func (s *Scheduler) SyncOnce(ctx context.Context) error {
	now := s.now()
	jobs, err := s.source.Jobs(ctx)
	if err != nil {
		return fmt.Errorf("list jobs: %w", err)
	}

	s.mu.Lock()
	if s.lastFleetBucket == "" {
		s.lastFleetBucket = fleetBucket(now, s.cfg.FleetInterval)
	}
	dueFleet := fleetDue(now, s.cfg.FleetInterval) && fleetBucket(now, s.cfg.FleetInterval) != s.lastFleetBucket
	if dueFleet {
		s.lastFleetBucket = fleetBucket(now, s.cfg.FleetInterval)
	}
	s.mu.Unlock()

	var firstErr error
	terminal := map[int64]collector.Job{}
	for _, job := range jobs {
		if job.ID == 0 {
			continue
		}
		last, seen, err := s.store.Seen(job.ID)
		if err != nil {
			s.logger.Printf("state: %v", err)
			continue
		}
		if !job.Terminal() {
			if !seen || !strings.EqualFold(last, job.Status) {
				_ = s.store.MarkSeen(job.ID, job.Status, false)
			}
			continue
		}
		terminal[job.ID] = job
		if seen && strings.EqualFold(last, job.Status) {
			continue
		}
		if !s.tg.Enabled() {
			_ = s.store.MarkSeen(job.ID, job.Status, false)
			continue
		}
		if err := s.reportSession(ctx, job, last); err != nil {
			firstErr = err
			s.logger.Printf("session report #%d: %v", job.ID, err)
		}
	}

	if s.tg.Enabled() {
		if err := s.reportGroups(ctx, jobs, terminal); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if dueFleet {
		if err := s.reportFleet(ctx, jobs, now); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if dailyDue(now, s.cfg) {
		if err := s.reportDaily(ctx, jobs, now); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if weeklyDue(now, s.cfg) {
		if err := s.reportWeekly(ctx, jobs, now); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Scheduler) reportSession(ctx context.Context, job collector.Job, previousStatus string) error {
	claim := fmt.Sprintf("session:%d:%s", job.ID, job.Status)
	ok, err := s.store.ClaimReport(claim, "session")
	if err != nil || !ok {
		return err
	}
	run, warnings, err := s.source.FetchRun(ctx, job.ID)
	if err != nil {
		s.store.ReleaseReport(claim)
		return err
	}
	facts := analyzer.SessionFacts(run)
	facts.Warnings = append(facts.Warnings, warnings...)
	report := reporter.NewSession(facts, warnings).WithLogs(run.Logs)
	text, analysisErr := s.narrate(ctx, report)
	if analysisErr != nil {
		s.logger.Printf("session #%d using deterministic analysis: %v", job.ID, analysisErr)
	}
	if _, err := s.tg.Send(ctx, report.Render(text)); err != nil {
		s.store.ReleaseReport(claim)
		return err
	}
	if err := s.store.ReportSent(claim, 0); err != nil {
		return err
	}
	if err := s.store.MarkSeen(job.ID, job.Status, true); err != nil {
		return err
	}
	s.recordSend()
	s.logger.Printf("session report sent for job #%d (%s → %s)", job.ID, previousStatus, job.Status)
	return nil
}

func (s *Scheduler) narrate(ctx context.Context, report reporter.Report) (string, error) {
	if s.llm == nil {
		return "", llm.ErrDisabled
	}
	return s.llm.Analyze(ctx, report)
}

func (s *Scheduler) recordSend() {
	s.stats.Reports.Add(1)
	s.stats.LastSent.Store(s.now().Unix())
}

func (s *Scheduler) reportGroups(ctx context.Context, jobs []collector.Job, terminal map[int64]collector.Job) error {
	groups := map[string][]collector.Job{}
	for _, job := range jobs {
		if job.GroupID == "" {
			continue
		}
		if _, ok := terminal[job.ID]; !ok {
			continue
		}
		groups[job.GroupID] = append(groups[job.GroupID], job)
	}
	var firstErr error
	for groupID, groupJobs := range groups {
		if len(groupJobs) < 2 {
			continue
		}
		complete := true
		for _, job := range jobs {
			if job.GroupID == groupID && !job.Terminal() {
				complete = false
				break
			}
		}
		if !complete {
			continue
		}
		marker := "group:" + groupID
		ok, err := s.store.ClaimMarker(marker)
		if err != nil || !ok {
			continue
		}
		if err := s.sendGroupReports(ctx, groupID, groupJobs); err != nil {
			s.store.ReleaseMarker(marker)
			if firstErr == nil {
				firstErr = err
			}
			s.logger.Printf("group report %s: %v", groupID, err)
		}
	}
	return firstErr
}

func (s *Scheduler) sendGroupReports(ctx context.Context, groupID string, groupJobs []collector.Job) error {
	var runs []collector.Run
	for _, job := range groupJobs {
		run, _, err := s.source.FetchRun(ctx, job.ID)
		if err != nil {
			return err
		}
		runs = append(runs, run)
	}
	comparison := analyzer.Compare(runs)
	report := reporter.NewComparison(comparison)
	text, err := s.narrate(ctx, report)
	if err != nil {
		s.logger.Printf("comparison %s using deterministic analysis: %v", groupID, err)
	}
	claim := "comparison:" + groupID
	if ok, err := s.store.ClaimReport(claim, "comparison"); err != nil || !ok {
		return err
	}
	if _, err := s.tg.Send(ctx, report.Render(text)); err != nil {
		s.store.ReleaseReport(claim)
		return err
	}
	s.store.ReportSent(claim, 0)
	s.recordSend()

	newest := newestRun(runs)
	if newest.JobID == 0 {
		return nil
	}
	previous, err := s.previousRuns(ctx, newest, 20)
	if err != nil {
		s.logger.Printf("improvement history %s: %v", groupID, err)
	}
	imp := analyzer.AnalyzeImprovement(newest, previous)
	impReport := reporter.NewImprovement(imp)
	text, err = s.narrate(ctx, impReport)
	if err != nil {
		s.logger.Printf("improvement %s using deterministic analysis: %v", groupID, err)
	}
	impClaim := fmt.Sprintf("improvement:%d", newest.JobID)
	if ok, err := s.store.ClaimReport(impClaim, "improvement"); err != nil || !ok {
		return err
	}
	if _, err := s.tg.Send(ctx, impReport.Render(text)); err != nil {
		s.store.ReleaseReport(impClaim)
		return err
	}
	s.store.ReportSent(impClaim, 0)
	s.recordSend()
	return nil
}

func newestRun(runs []collector.Run) collector.Run {
	var newest collector.Run
	for _, run := range runs {
		if newest.JobID == 0 || run.StartedAt.After(newest.StartedAt) {
			newest = run
		}
	}
	return newest
}

func (s *Scheduler) previousRuns(ctx context.Context, current collector.Run, limit int) ([]collector.Run, error) {
	jobs, err := s.source.Jobs(ctx)
	if err != nil {
		return nil, err
	}
	var runs []collector.Run
	for _, job := range jobs {
		if job.ID == current.JobID || !job.Terminal() || !strings.EqualFold(job.Status, "SUCCEEDED") {
			continue
		}
		if !current.StartedAt.IsZero() && !job.StartedAt.IsZero() && job.StartedAt.After(current.StartedAt) {
			continue
		}
		run, _, err := s.source.FetchRun(ctx, job.ID)
		if err != nil {
			continue
		}
		runs = append(runs, run)
		if len(runs) >= limit {
			break
		}
	}
	return runs, nil
}
