-- The durable login may last for weeks. A disconnected gateway must not
-- leave a usable grant for that long, even if its DELETE could not run.
ALTER TABLE active_grants ADD COLUMN valid_until_ms INTEGER NOT NULL DEFAULT 0;
