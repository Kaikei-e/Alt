package v2

import (
	"context"

	"github.com/google/uuid"

	"alt/domain"
	"alt/orchestrator/port/reading_curation_port"
)

// fakeTakeawayTestPorts satisfies the takeaway usecases' ports for wiring
// tests that only need the handler to be fully assembled.
type fakeTakeawayTestPorts struct{}

func (fakeTakeawayTestPorts) ListTakeaways(context.Context, uuid.UUID, reading_curation_port.TakeawayQuery) ([]domain.ArticleAnnotation, error) {
	return nil, nil
}

func (fakeTakeawayTestPorts) GetAnnotationsByIDs(context.Context, uuid.UUID, []uuid.UUID) ([]domain.ArticleAnnotation, error) {
	return nil, nil
}

func (fakeTakeawayTestPorts) ListThemeIDsForArticles(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID][]string, error) {
	return nil, nil
}

func (fakeTakeawayTestPorts) LookupArticleSource(context.Context, string, uuid.UUID) (domain.ArticleSource, error) {
	return domain.ArticleSource{}, nil
}
