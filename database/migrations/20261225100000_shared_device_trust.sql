-- How much a shared device can be trusted: 100 is nothing against it, 0 is a
-- device where every sign points at one person with several accounts. The scan
-- computes it from trust_signals, the list of what added or took points, so
-- the queue can show only the devices worth an operator's time.
ALTER TABLE shared_devices
  ADD COLUMN trust_score integer NOT NULL DEFAULT 100,
  ADD COLUMN trust_signals jsonb NOT NULL DEFAULT '[]'::jsonb,
  ADD CONSTRAINT shared_devices_trust_check CHECK (trust_score BETWEEN 0 AND 100);

-- Until the next scan computes the real score, three accounts are the sign
-- that needs a look.
UPDATE shared_devices SET trust_score = 40 WHERE accounts >= 3;

DROP INDEX shared_devices_queue;
CREATE INDEX shared_devices_queue ON shared_devices (status, trust_score, last_seen_at DESC, device_handle DESC);
