package sovereign_db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ReadingConnection is one row of reading_connections. Proposed is false for a
// row created by a judgment that arrived before its proposal; such rows are not
// listed.
type ReadingConnection struct {
	UserID           uuid.UUID
	TenantID         uuid.UUID
	OriginArticleID  uuid.UUID
	TargetArticleID  uuid.UUID
	ThresholdVersion int
	Similarity       float64
	Representation   string
	Rank             int
	Proposed         bool
	ProposedAt       *time.Time
	Judgment         string
	JudgedAt         *time.Time
	LastEventSeq     int64
}

// ReadingConnectionEvaluation is one row of reading_connection_evaluations.
type ReadingConnectionEvaluation struct {
	UserID           uuid.UUID
	TenantID         uuid.UUID
	OriginArticleID  uuid.UUID
	ThresholdVersion int
	Representation   string
	MinSimilarity    float64
	CandidateCount   int
	Truncated        bool
	ProposedCount    int
	// CandidatesWithoutEmbedding counts candidates the similarity service could not score.
	CandidatesWithoutEmbedding int
	// TargetArticleIDs are the targets adopted by this evaluation, in rank order.
	TargetArticleIDs []uuid.UUID
	EvaluatedAt      time.Time
	LastEventSeq     int64
}

// UpsertReadingConnectionProposed folds reading.connection_proposed.v1. It
// never touches judgment, judged_at or last_event_seq, so a judgment that was
// folded earlier survives.
func (r *Repository) UpsertReadingConnectionProposed(ctx context.Context, c ReadingConnection) error {
	const q = `
INSERT INTO reading_connections (
  user_id, tenant_id, origin_article_id, target_article_id, threshold_version,
  similarity, representation, rank, proposed, proposed_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, TRUE, $9)
ON CONFLICT (user_id, origin_article_id, target_article_id, threshold_version) DO UPDATE SET
  similarity     = EXCLUDED.similarity,
  representation = EXCLUDED.representation,
  rank           = EXCLUDED.rank,
  proposed       = TRUE,
  proposed_at    = EXCLUDED.proposed_at`
	if _, err := r.pool.Exec(ctx, q,
		c.UserID, c.TenantID, c.OriginArticleID, c.TargetArticleID, c.ThresholdVersion,
		c.Similarity, c.Representation, c.Rank, c.ProposedAt,
	); err != nil {
		return fmt.Errorf("UpsertReadingConnectionProposed: %w", err)
	}
	return nil
}

// UpsertReadingConnectionJudged folds reading.connection_judged.v1. The last
// judgment by event seq wins; a judgment arriving before its proposal creates
// the row with proposed = FALSE and the proposal fold fills in the rest.
func (r *Repository) UpsertReadingConnectionJudged(ctx context.Context, c ReadingConnection) error {
	const q = `
INSERT INTO reading_connections (
  user_id, tenant_id, origin_article_id, target_article_id, threshold_version,
  judgment, judged_at, last_event_seq
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (user_id, origin_article_id, target_article_id, threshold_version) DO UPDATE SET
  judgment       = EXCLUDED.judgment,
  judged_at      = EXCLUDED.judged_at,
  last_event_seq = EXCLUDED.last_event_seq
WHERE reading_connections.last_event_seq <= EXCLUDED.last_event_seq`
	if _, err := r.pool.Exec(ctx, q,
		c.UserID, c.TenantID, c.OriginArticleID, c.TargetArticleID, c.ThresholdVersion,
		c.Judgment, c.JudgedAt, c.LastEventSeq,
	); err != nil {
		return fmt.Errorf("UpsertReadingConnectionJudged: %w", err)
	}
	return nil
}

// UpsertReadingConnectionEvaluation folds reading.connections_evaluated.v1
// idempotently (guarded by last_event_seq).
func (r *Repository) UpsertReadingConnectionEvaluation(ctx context.Context, e ReadingConnectionEvaluation) error {
	const q = `
INSERT INTO reading_connection_evaluations (
  user_id, tenant_id, origin_article_id, threshold_version, representation,
  min_similarity, candidate_count, truncated, proposed_count, evaluated_at, last_event_seq,
  candidates_without_embedding, target_article_ids
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
ON CONFLICT (user_id, origin_article_id, threshold_version) DO UPDATE SET
  representation  = EXCLUDED.representation,
  min_similarity  = EXCLUDED.min_similarity,
  candidate_count = EXCLUDED.candidate_count,
  truncated       = EXCLUDED.truncated,
  proposed_count  = EXCLUDED.proposed_count,
  evaluated_at    = EXCLUDED.evaluated_at,
  last_event_seq  = EXCLUDED.last_event_seq,
  candidates_without_embedding = EXCLUDED.candidates_without_embedding,
  target_article_ids           = EXCLUDED.target_article_ids
WHERE reading_connection_evaluations.last_event_seq <= EXCLUDED.last_event_seq`
	targets := e.TargetArticleIDs
	if targets == nil {
		targets = []uuid.UUID{}
	}
	if _, err := r.pool.Exec(ctx, q,
		e.UserID, e.TenantID, e.OriginArticleID, e.ThresholdVersion, e.Representation,
		e.MinSimilarity, e.CandidateCount, e.Truncated, e.ProposedCount, e.EvaluatedAt, e.LastEventSeq,
		e.CandidatesWithoutEmbedding, targets,
	); err != nil {
		return fmt.Errorf("UpsertReadingConnectionEvaluation: %w", err)
	}
	return nil
}

// ListReadingConnections returns proposed connections for the given origins at
// thresholdVersion (rank order per origin) and the origins that already have an
// evaluation record at that version.
func (r *Repository) ListReadingConnections(ctx context.Context, userID uuid.UUID, originIDs []uuid.UUID, thresholdVersion int) ([]ReadingConnection, []uuid.UUID, error) {
	if len(originIDs) == 0 {
		return nil, nil, nil
	}
	// An evaluated origin lists only the targets that evaluation adopted, so
	// earlier proposal attempts cannot stack duplicate ranks.
	const connQ = `
SELECT rc.user_id, rc.tenant_id, rc.origin_article_id, rc.target_article_id, rc.threshold_version,
       rc.similarity, rc.representation, rc.rank, rc.proposed, rc.proposed_at, rc.judgment, rc.judged_at, rc.last_event_seq
FROM reading_connections rc
LEFT JOIN reading_connection_evaluations e
  ON e.user_id = rc.user_id
 AND e.origin_article_id = rc.origin_article_id
 AND e.threshold_version = rc.threshold_version
WHERE rc.user_id = $1
  AND rc.origin_article_id = ANY($2::uuid[])
  AND rc.threshold_version = $3
  AND rc.proposed
  AND (e.origin_article_id IS NULL OR rc.target_article_id = ANY(e.target_article_ids))
ORDER BY rc.origin_article_id ASC, rc.rank ASC, rc.target_article_id ASC`
	rows, err := r.pool.Query(ctx, connQ, userID, originIDs, thresholdVersion)
	if err != nil {
		return nil, nil, fmt.Errorf("ListReadingConnections: %w", err)
	}
	defer rows.Close()

	var conns []ReadingConnection
	for rows.Next() {
		var c ReadingConnection
		if err := rows.Scan(
			&c.UserID, &c.TenantID, &c.OriginArticleID, &c.TargetArticleID, &c.ThresholdVersion,
			&c.Similarity, &c.Representation, &c.Rank, &c.Proposed, &c.ProposedAt,
			&c.Judgment, &c.JudgedAt, &c.LastEventSeq,
		); err != nil {
			return nil, nil, fmt.Errorf("ListReadingConnections scan: %w", err)
		}
		conns = append(conns, c)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("ListReadingConnections rows: %w", err)
	}
	rows.Close()

	const evalQ = `
SELECT origin_article_id
FROM reading_connection_evaluations
WHERE user_id = $1
  AND origin_article_id = ANY($2::uuid[])
  AND threshold_version = $3
ORDER BY origin_article_id ASC`
	erows, err := r.pool.Query(ctx, evalQ, userID, originIDs, thresholdVersion)
	if err != nil {
		return nil, nil, fmt.Errorf("ListReadingConnections evaluations: %w", err)
	}
	defer erows.Close()
	var evaluated []uuid.UUID
	for erows.Next() {
		var id uuid.UUID
		if err := erows.Scan(&id); err != nil {
			return nil, nil, fmt.Errorf("ListReadingConnections evaluations scan: %w", err)
		}
		evaluated = append(evaluated, id)
	}
	if err := erows.Err(); err != nil {
		return nil, nil, fmt.Errorf("ListReadingConnections evaluations rows: %w", err)
	}
	return conns, evaluated, nil
}
