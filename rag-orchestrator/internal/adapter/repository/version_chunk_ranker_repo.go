package repository

import (
	"context"
	"fmt"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/port"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
)

type versionChunkRankerRepository struct {
	pool *pgxpool.Pool
}

// NewVersionChunkRankerRepository creates a repository that ranks chunks for a
// single document version by cosine similarity to a query embedding.
func NewVersionChunkRankerRepository(pool *pgxpool.Pool) port.VersionChunkRanker {
	return &versionChunkRankerRepository{pool: pool}
}

var _ port.VersionChunkRanker = (*versionChunkRankerRepository)(nil)

func (r *versionChunkRankerRepository) getExecutor(ctx context.Context) dbExecutor {
	tx := ExtractTx(ctx)
	if tx != nil {
		return tx
	}
	return r.pool
}

// RankChunksByVersion returns all embedded chunks for versionID ordered by
// cosine distance ascending (with ordinal as a deterministic tie-breaker).
//
// The embedding column is deliberately omitted from SELECT/Scan: decoding a
// NULL vector into pgvector.Vector panics and callers only need the distance.
func (r *versionChunkRankerRepository) RankChunksByVersion(
	ctx context.Context,
	versionID uuid.UUID,
	queryVector []float32,
) ([]port.RankedVersionChunk, error) {
	if versionID == uuid.Nil {
		return nil, fmt.Errorf("versionChunkRankerRepository.RankChunksByVersion: version_id is required")
	}
	if len(queryVector) == 0 {
		return nil, fmt.Errorf("versionChunkRankerRepository.RankChunksByVersion: query vector is required")
	}

	const query = `
		SELECT
			id,
			version_id,
			ordinal,
			content,
			created_at,
			(embedding <=> $2) AS distance
		FROM rag_chunks
		WHERE version_id = $1
		  AND embedding IS NOT NULL
		ORDER BY distance ASC, ordinal ASC
	`

	rows, err := r.getExecutor(ctx).Query(ctx, query, versionID, pgvector.NewVector(queryVector))
	if err != nil {
		return nil, fmt.Errorf("failed to rank chunks by version: %w", err)
	}
	defer rows.Close()

	var results []port.RankedVersionChunk
	for rows.Next() {
		var c domain.RagChunk
		var distance float32
		if err := rows.Scan(&c.ID, &c.VersionID, &c.Ordinal, &c.Content, &c.CreatedAt, &distance); err != nil {
			return nil, fmt.Errorf("failed to scan ranked version chunk: %w", err)
		}
		results = append(results, port.RankedVersionChunk{
			Chunk: c,
			Score: 1.0 - distance,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ranked version chunk rows error: %w", err)
	}

	return results, nil
}
