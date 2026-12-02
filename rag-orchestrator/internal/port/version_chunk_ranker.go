package port

import (
	"context"

	"rag-orchestrator/internal/domain"

	"github.com/google/uuid"
)

// RankedVersionChunk pairs a chunk from a single document version with its
// cosine similarity score against a query vector.
type RankedVersionChunk struct {
	Chunk domain.RagChunk
	Score float32
}

// VersionChunkRanker ranks embedded chunks within one document version by
// similarity to a query vector.
type VersionChunkRanker interface {
	RankChunksByVersion(ctx context.Context, versionID uuid.UUID, queryVector []float32) ([]RankedVersionChunk, error)
}
