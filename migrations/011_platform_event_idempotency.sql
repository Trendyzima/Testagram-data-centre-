-- Platform event delivery is at-least-once across service boundaries.
-- A stable idempotency key prevents retries from duplicating operational events.
-- Keep this migration safe to replay in bootstrap and restore-validation workflows.
ALTER TABLE testagram_platform.events
  ADD COLUMN IF NOT EXISTS idempotency_key text,
  ADD COLUMN IF NOT EXISTS payload_hash text;

DO $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'testagram_platform.events'::regclass
      AND conname = 'platform_events_idempotency_key_length'
  ) THEN
    ALTER TABLE testagram_platform.events
      ADD CONSTRAINT platform_events_idempotency_key_length
      CHECK (idempotency_key IS NULL OR (length(idempotency_key) BETWEEN 1 AND 160));
  END IF;

  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'testagram_platform.events'::regclass
      AND conname = 'platform_events_payload_hash_format'
  ) THEN
    ALTER TABLE testagram_platform.events
      ADD CONSTRAINT platform_events_payload_hash_format
      CHECK (payload_hash IS NULL OR (length(payload_hash) = 64 AND payload_hash !~ '[^0-9a-f]'));
  END IF;

  IF NOT EXISTS (
    SELECT 1 FROM pg_constraint
    WHERE conrelid = 'testagram_platform.events'::regclass
      AND conname = 'platform_events_idempotency_pair'
  ) THEN
    ALTER TABLE testagram_platform.events
      ADD CONSTRAINT platform_events_idempotency_pair
      CHECK ((idempotency_key IS NULL) = (payload_hash IS NULL));
  END IF;
END
$$;

-- PostgreSQL unique indexes allow multiple NULL values, so no partial index is needed.
CREATE UNIQUE INDEX IF NOT EXISTS platform_events_idempotency_key_uidx
  ON testagram_platform.events(idempotency_key);
