-- Takeaway revisit state and article connections read models (ADR-001048 / ADR-001049).
-- Disposable CQRS projections rebuilt exclusively from knowledge_events by reading_projector.

ALTER TABLE reading_annotations
  ADD COLUMN hidden_at       TIMESTAMPTZ,
  ADD COLUMN resolved_at     TIMESTAMPTZ,
  ADD COLUMN resolution_note TEXT NOT NULL DEFAULT '';

-- Keyset cursor for created_at DESC, annotation_id ASC listing that includes
-- hidden rows (idx_reading_annotations_user_recent_active has no annotation_id tiebreaker).
CREATE INDEX idx_reading_annotations_user_keyset_active
  ON reading_annotations (user_id, created_at DESC, annotation_id ASC)
  WHERE deleted_at IS NULL;

CREATE TABLE reading_connections (
  user_id           UUID NOT NULL,
  tenant_id         UUID NOT NULL,
  origin_article_id UUID NOT NULL,
  target_article_id UUID NOT NULL,
  threshold_version INT NOT NULL,
  similarity        DOUBLE PRECISION NOT NULL DEFAULT 0,
  representation    TEXT NOT NULL DEFAULT '',
  rank              INT NOT NULL DEFAULT 0,
  proposed          BOOLEAN NOT NULL DEFAULT FALSE,
  proposed_at       TIMESTAMPTZ,
  judgment          TEXT NOT NULL DEFAULT '',
  judged_at         TIMESTAMPTZ,
  -- Event seq of the last applied judgment (0 when never judged); proposals never touch it.
  last_event_seq    BIGINT NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, origin_article_id, target_article_id, threshold_version)
);

CREATE INDEX idx_reading_connections_user_target
  ON reading_connections (user_id, target_article_id);

COMMENT ON TABLE reading_connections IS 'Article-to-article connection proposals and user judgments (CQRS projection, rebuildable from knowledge_events)';

CREATE TABLE reading_connection_evaluations (
  user_id           UUID NOT NULL,
  tenant_id         UUID NOT NULL,
  origin_article_id UUID NOT NULL,
  threshold_version INT NOT NULL,
  representation    TEXT NOT NULL,
  min_similarity    DOUBLE PRECISION NOT NULL,
  candidate_count   INT NOT NULL,
  truncated         BOOLEAN NOT NULL,
  proposed_count    INT NOT NULL,
  candidates_without_embedding INT NOT NULL DEFAULT 0,
  target_article_ids UUID[] NOT NULL DEFAULT '{}',
  evaluated_at      TIMESTAMPTZ NOT NULL,
  last_event_seq    BIGINT NOT NULL DEFAULT 0,
  PRIMARY KEY (user_id, origin_article_id, threshold_version)
);

COMMENT ON TABLE reading_connection_evaluations IS 'Per-origin connection evaluation records (CQRS projection, rebuildable from knowledge_events)';
