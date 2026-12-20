DROP INDEX IF EXISTS bookings_user_idempotency_key_uniq;

ALTER TABLE bookings DROP CONSTRAINT IF EXISTS bookings_idempotency_key_len;

ALTER TABLE bookings
    DROP COLUMN IF EXISTS request_fingerprint,
    DROP COLUMN IF EXISTS idempotency_key;
