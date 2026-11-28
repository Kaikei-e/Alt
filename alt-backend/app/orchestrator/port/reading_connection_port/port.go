// Package reading_connection_port defines the candidate-similarity lookup used
// to connect a reading takeaway to related articles. The implementation asks
// rag-orchestrator to score a bounded, caller-supplied candidate set against a
// seed article; it never searches beyond that set.
package reading_connection_port

import (
	"context"
	"errors"
)

// MaxCandidates is the largest candidate set rag-orchestrator accepts per call.
const MaxCandidates = 2000

// Embedding representations rag-orchestrator can compare articles under.
const (
	RepresentationFirstChunk       = "first_chunk"
	RepresentationChunkMean        = "chunk_mean"
	RepresentationNearestChunkPair = "nearest_chunk_pair"
)

var (
	// ErrTooManyCandidates is returned before any call when the candidate set exceeds MaxCandidates.
	ErrTooManyCandidates = errors.New("reading connection: too many candidates")
	// ErrInvalidRequest covers a rejected request: blank ids, unknown representation, or a provider 400.
	ErrInvalidRequest = errors.New("reading connection: invalid request")
	// ErrUnauthorized means rag-orchestrator rejected the service credentials (401).
	ErrUnauthorized = errors.New("reading connection: unauthorized")
	// ErrUnavailable means a transport failure, a 5xx, or an undecodable response; the call may be retried.
	ErrUnavailable = errors.New("reading connection: rag-orchestrator unavailable")
)

// SimilarArticle is one candidate with its cosine similarity to the seed.
type SimilarArticle struct {
	ArticleID  string
	Similarity float64
}

// CandidateSimilarityResult is the scored candidate set, sorted by the provider
// in descending similarity. SeedIndexed false means the seed has no embedding,
// so Results is empty and the caller must not treat that as "nothing related".
type CandidateSimilarityResult struct {
	SeedIndexed                bool
	CandidatesWithoutEmbedding int
	Results                    []SimilarArticle
}

// CandidateSimilarityPort scores candidateIDs against seedArticleID for userID.
type CandidateSimilarityPort interface {
	FindSimilarAmong(ctx context.Context, userID, seedArticleID string, candidateIDs []string, representation string) (CandidateSimilarityResult, error)
}
