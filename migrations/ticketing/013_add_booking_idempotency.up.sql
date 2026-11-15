ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS idempotency_key TEXT,
    ADD COLUMN IF NOT EXISTS request_fingerprint TEXT;

ALTER TABLE bookings
    ADD CONSTRAINT bookings_idempotency_key_len
    CHECK (idempotency_key IS NULL OR length(idempotency_key) BETWEEN 8 AND 255);

CREATE UNIQUE INDEX IF NOT EXISTS bookings_user_idempotency_key_uniq
    ON bookings (user_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
