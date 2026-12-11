-- Per-project presentation: icon, accent color, banner image, external links
-- and a manual dashboard order. All optional; existing projects keep defaults.
ALTER TABLE projects ADD COLUMN icon TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN color TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN banner_url TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN links TEXT NOT NULL DEFAULT '[]';
ALTER TABLE projects ADD COLUMN position REAL NOT NULL DEFAULT 0;

UPDATE projects SET position = id * 1000 WHERE position = 0;
