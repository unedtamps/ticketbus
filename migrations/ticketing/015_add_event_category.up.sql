ALTER TABLE events ADD COLUMN IF NOT EXISTS category TEXT NOT NULL DEFAULT 'other';
CREATE INDEX IF NOT EXISTS idx_events_category ON events (category);
