-- NULL means the knowledge event of this version is still owed. It is the
-- default on purpose: a version written by a process that does not know the
-- column, and every version from before it, is owed until alt-data-hub's relay
-- has seen it through.
ALTER TABLE summary_versions
  ADD COLUMN event_settled_at TIMESTAMPTZ;

-- The relay reads this every few seconds. Once the past is settled the index
-- holds only what is really waiting.
CREATE INDEX idx_summary_versions_event_owed
  ON summary_versions (generated_at DESC, summary_version_id DESC)
  WHERE event_settled_at IS NULL AND superseded_by IS NULL;

COMMENT ON COLUMN summary_versions.event_settled_at IS
  'When the relay confirmed that this version''s knowledge event is in the event log, or that none may be sent. NULL means still owed.';
COMMENT ON TABLE summary_versions IS
  'Versioned summary artifacts (immutable except superseded_by and event_settled_at)';
