-- Operational lifecycle for registered model versions. MLflow stays the
-- source of truth for runs; this column marks which version the platform
-- treats as production.
ALTER TABLE models ADD COLUMN status TEXT NOT NULL DEFAULT 'candidate';
