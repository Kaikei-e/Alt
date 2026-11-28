package rag_gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"alt/orchestrator/port/reading_connection_port"
)

const candidateSimilarityPath = "internal/rag/candidate-similarity"

// maxCandidateSimilarityResponseBytes bounds the body read: 2000 items at
// well under 100 bytes each.
const maxCandidateSimilarityResponseBytes = 1 << 20

// CandidateSimilarityGateway is hand-written rather than generated: the
// operation's response wrapper and its schema are both named
// CandidateSimilarityResponse in the OpenAPI spec, so oapi-codegen emits two
// declarations of the same Go type and the package no longer compiles.
type CandidateSimilarityGateway struct {
	client *Client
}

var _ reading_connection_port.CandidateSimilarityPort = (*CandidateSimilarityGateway)(nil)

// NewCandidateSimilarityGateway takes the same ClientOptions as NewClient, so
// the bearer token, per-request header editors and HTTP client are shared.
func NewCandidateSimilarityGateway(server string, opts ...ClientOption) (*CandidateSimilarityGateway, error) {
	c, err := NewClient(server, opts...)
	if err != nil {
		return nil, fmt.Errorf("create candidate similarity client: %w", err)
	}
	return &CandidateSimilarityGateway{client: c}, nil
}

type candidateSimilarityRequest struct {
	SeedArticleID       string   `json:"seed_article_id"`
	CandidateArticleIDs []string `json:"candidate_article_ids"`
	Representation      string   `json:"representation"`
	UserID              string   `json:"user_id"`
}

type candidateSimilarityResponse struct {
	SeedIndexed                bool `json:"seed_indexed"`
	CandidatesWithoutEmbedding int  `json:"candidates_without_embedding"`
	Results                    []struct {
		ArticleID  string  `json:"article_id"`
		Similarity float64 `json:"similarity"`
	} `json:"results"`
}

// FindSimilarAmong returns the zero result without calling the provider when
// candidateIDs is empty.
func (g *CandidateSimilarityGateway) FindSimilarAmong(ctx context.Context, userID, seedArticleID string, candidateIDs []string, representation string) (reading_connection_port.CandidateSimilarityResult, error) {
	var zero reading_connection_port.CandidateSimilarityResult

	if len(candidateIDs) > reading_connection_port.MaxCandidates {
		return zero, fmt.Errorf("%w: %d > %d", reading_connection_port.ErrTooManyCandidates, len(candidateIDs), reading_connection_port.MaxCandidates)
	}
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(seedArticleID) == "" {
		return zero, fmt.Errorf("%w: user_id and seed_article_id are required", reading_connection_port.ErrInvalidRequest)
	}
	switch representation {
	case reading_connection_port.RepresentationFirstChunk,
		reading_connection_port.RepresentationChunkMean,
		reading_connection_port.RepresentationNearestChunkPair:
	default:
		return zero, fmt.Errorf("%w: unknown representation %q", reading_connection_port.ErrInvalidRequest, representation)
	}
	if len(candidateIDs) == 0 {
		return zero, nil
	}

	payload, err := json.Marshal(candidateSimilarityRequest{
		SeedArticleID:       seedArticleID,
		CandidateArticleIDs: candidateIDs,
		Representation:      representation,
		UserID:              userID,
	})
	if err != nil {
		return zero, fmt.Errorf("marshal candidate similarity request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.client.Server+candidateSimilarityPath, bytes.NewReader(payload))
	if err != nil {
		return zero, fmt.Errorf("build candidate similarity request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for _, edit := range g.client.RequestEditors {
		if err := edit(ctx, req); err != nil {
			return zero, fmt.Errorf("%w: request editor: %w", reading_connection_port.ErrUnavailable, err)
		}
	}

	resp, err := g.client.Client.Do(req)
	if err != nil {
		return zero, fmt.Errorf("%w: %w", reading_connection_port.ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCandidateSimilarityResponseBytes))
	if err != nil {
		return zero, fmt.Errorf("%w: read body: %w", reading_connection_port.ErrUnavailable, err)
	}

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest:
		return zero, fmt.Errorf("%w: provider returned 400: %s", reading_connection_port.ErrInvalidRequest, truncateBody(body))
	case http.StatusUnauthorized:
		return zero, fmt.Errorf("%w: provider returned 401", reading_connection_port.ErrUnauthorized)
	default:
		return zero, fmt.Errorf("%w: provider returned %d", reading_connection_port.ErrUnavailable, resp.StatusCode)
	}

	var decoded candidateSimilarityResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return zero, fmt.Errorf("%w: decode response: %w", reading_connection_port.ErrUnavailable, err)
	}
	results := make([]reading_connection_port.SimilarArticle, 0, len(decoded.Results))
	for _, r := range decoded.Results {
		results = append(results, reading_connection_port.SimilarArticle{ArticleID: r.ArticleID, Similarity: r.Similarity})
	}
	return reading_connection_port.CandidateSimilarityResult{
		SeedIndexed:                decoded.SeedIndexed,
		CandidatesWithoutEmbedding: decoded.CandidatesWithoutEmbedding,
		Results:                    results,
	}, nil
}

func truncateBody(b []byte) string {
	const n = 200
	if len(b) > n {
		return string(b[:n])
	}
	return string(b)
}
