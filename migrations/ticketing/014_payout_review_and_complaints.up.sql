-- Risk-tiered payout review + buyer complaint window.
--
-- A payout request now either auto-withdraws (status 'pending', the payout
-- request goes to the gateway) or stops for proof/admin review. The review
-- states extend the attempt status machine, and the evidence + complaint
-- tables give the admin queue the material it needs to decide.

-- The old constraint only knew about the gateway states.
ALTER TABLE event_payout_attempts
    DROP CONSTRAINT IF EXISTS event_payout_attempts_status_check;

ALTER TABLE event_payout_attempts
    ADD CONSTRAINT event_payout_attempts_status_check
    CHECK (status IN ('needs_proof', 'under_review', 'pending', 'paid_out', 'failed', 'rejected'));

-- Why the attempt was held for review ('complaint', 'first_payout',
-- 'high_amount'), plus the admin's note and who reviewed it.
ALTER TABLE event_payout_attempts
    ADD COLUMN IF NOT EXISTS review_reasons TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS review_note TEXT,
    ADD COLUMN IF NOT EXISTS reviewed_by UUID,
    ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ;

-- The first-payout trigger counts an organizer's prior paid_out attempts across
-- every event, so the queue lookup is (organizer_id, status).
CREATE INDEX IF NOT EXISTS idx_event_payout_attempts_org_status
    ON event_payout_attempts (organizer_id, status);

-- One buyer complaint per event per user. Only a confirmed booker may file one,
-- and only inside the post-event hold window.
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

-- Proof uploaded by the organizer for a held payout. Each round is one
-- submission; the admin note lives on the submission it was written for.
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
