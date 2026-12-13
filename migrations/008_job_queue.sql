-- Board-side queue metadata. The Scribbles API has no job priority or
-- template fields, so the Board keeps the operator intent next to the job
-- card and the saved template.
ALTER TABLE job_templates ADD COLUMN priority INTEGER NOT NULL DEFAULT 0;
ALTER TABLE job_templates ADD COLUMN target TEXT NOT NULL DEFAULT '';
ALTER TABLE job_templates ADD COLUMN requirements TEXT NOT NULL DEFAULT '{}';

ALTER TABLE job_links ADD COLUMN priority INTEGER NOT NULL DEFAULT 0;
