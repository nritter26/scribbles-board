-- Sweep group cards and job configs for duplicate/edit actions.

-- The submitted config is kept so a finished job can be duplicated with a
-- changed parameter instead of retyping it.
ALTER TABLE job_links ADD COLUMN config TEXT NOT NULL DEFAULT '{}';

-- A group owns one board card; job cards are its children and are collapsed
-- under it on the board.
ALTER TABLE groups ADD COLUMN item_id INTEGER REFERENCES items(id) ON DELETE SET NULL;
ALTER TABLE groups ADD COLUMN notes_doc_id INTEGER REFERENCES docs(id) ON DELETE SET NULL;

CREATE INDEX idx_items_parent_page ON items(parent_id);
