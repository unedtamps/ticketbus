DROP INDEX IF EXISTS idx_payout_evidence_event;
DROP TABLE IF EXISTS payout_evidence_submissions;

DROP INDEX IF EXISTS idx_event_complaints_event_status;
DROP TABLE IF EXISTS event_complaints;

DROP INDEX IF EXISTS idx_event_payout_attempts_org_status;

ALTER TABLE event_payout_attempts
    DROP COLUMN IF EXISTS review_reasons,
    DROP COLUMN IF EXISTS review_note,
    DROP COLUMN IF EXISTS reviewed_by,
    DROP COLUMN IF EXISTS reviewed_at;

-- Attempts left in a review state cannot satisfy the pre-014 constraint, so
-- they are parked as failed — the gateway never saw them, and no money moved.
UPDATE event_payout_attempts
SET status = 'failed'
WHERE status IN ('needs_proof', 'under_review', 'rejected');

ALTER TABLE event_payout_attempts
    DROP CONSTRAINT IF EXISTS event_payout_attempts_status_check;

ALTER TABLE event_payout_attempts
    ADD CONSTRAINT event_payout_attempts_status_check
    CHECK (status IN ('pending', 'paid_out', 'failed'));
