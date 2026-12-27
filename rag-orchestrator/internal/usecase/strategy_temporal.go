package usecase

import (
	"context"
	"log/slog"
)

type temporalStrategy struct {
	retrieve RetrieveContextUsecase
	logger   *slog.Logger
}

// NewTemporalStrategy is the general retrieval for temporal queries; a period named in the question arrives as input.Period.
func NewTemporalStrategy(retrieve RetrieveContextUsecase, logger *slog.Logger) RetrievalStrategy {
	return &temporalStrategy{retrieve: retrieve, logger: logger}
}

func (s *temporalStrategy) Name() string { return "temporal" }

func (s *temporalStrategy) Retrieve(ctx context.Context, input RetrieveContextInput, intent QueryIntent) (*RetrieveContextOutput, error) {
	s.logger.Info("temporal_strategy_execute",
		slog.String("query_preview", queryLogPreview(input.Query)))

	return s.retrieve.Execute(ctx, input)
}
