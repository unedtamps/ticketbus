CREATE TABLE IF NOT EXISTS dead_letters (
    id               UUID PRIMARY KEY,
    service          TEXT NOT NULL,
    origin_topic     TEXT NOT NULL,
    origin_partition INTEGER NOT NULL,
    origin_offset    BIGINT NOT NULL,
    dlq_topic        TEXT NOT NULL,
    dlq_partition    INTEGER NOT NULL,
    dlq_offset       BIGINT NOT NULL,
    message_key      TEXT NOT NULL DEFAULT '',
    payload          BYTEA NOT NULL,
    error            TEXT NOT NULL DEFAULT '',
    attempts         INTEGER NOT NULL DEFAULT 0,
    first_failed_at  TIMESTAMPTZ,
    status           TEXT NOT NULL DEFAULT 'pending',
    replay_count     INTEGER NOT NULL DEFAULT 0,
    replayed_at      TIMESTAMPTZ,
    replayed_by      TEXT,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- One row per dead-lettered record. A redelivery of the same DLQ message
    -- resolves to the same (topic, partition, offset) and is ignored.
    UNIQUE (dlq_topic, dlq_partition, dlq_offset)
);

CREATE INDEX IF NOT EXISTS idx_dead_letters_status
    ON dead_letters (status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_dead_letters_origin
    ON dead_letters (origin_topic, created_at DESC);
