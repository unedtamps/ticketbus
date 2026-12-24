ALTER TABLE event_payout_attempts
    DROP CONSTRAINT IF EXISTS event_payout_attempts_status_check;

ALTER TABLE event_payout_attempts
    ADD CONSTRAINT event_payout_attempts_status_check
    CHECK (status IN ('needs_proof', 'under_review', 'pending', 'paid_out', 'failed', 'rejected'));

ALTER TABLE event_payout_attempts
    ADD COLUMN IF NOT EXISTS review_reasons TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS review_note TEXT,
    ADD COLUMN IF NOT EXISTS reviewed_by UUID,
    ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_event_payout_attempts_org_status
    ON event_payout_attempts (organizer_id, status);

CREATE TABLE IF NOT EXISTS event_complaints (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id    UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    booking_id  UUID NOT NULL,
    user_id     UUID NOT NULL,
    reason      TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'open'
        CHECK (status IN ('open', 'dismissed', 'upheld')),
    resolved_by UUID,
    resolved_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (event_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_event_complaints_event_status
    ON event_complaints (event_id, status);

CREATE TABLE IF NOT EXISTS payout_evidence_submissions (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    attempt_id    UUID NOT NULL REFERENCES event_payout_attempts(id) ON DELETE CASCADE,
    event_id      UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    organizer_id  UUID NOT NULL,
    round         INTEGER NOT NULL,
    clarification TEXT NOT NULL,
    image_keys    TEXT[] NOT NULL DEFAULT '{}',
    admin_note    TEXT,
    submitted_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (attempt_id, round)
);

CREATE INDEX IF NOT EXISTS idx_payout_evidence_event
    ON payout_evidence_submissions (event_id, submitted_at DESC);
