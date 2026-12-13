-- Keep the scheduler's terminal error with the job card so the Board can show
-- why a run failed and correlate artifact upload failures without re-querying
-- every job.
ALTER TABLE job_links ADD COLUMN last_error TEXT NOT NULL DEFAULT '';
