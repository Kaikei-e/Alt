package recap_articles_gateway

import (
	"alt/dataplane/port/recap_articles_port"
	"alt/domain"
	"alt/shared/driver/alt_db"
	"context"
)

// Ensure the gateway satisfies the filtered port interface.
var _ recap_articles_port.RecapArticlesForAIMaterialPort = (*Gateway)(nil)

// Gateway adapts the recap articles port to the Alt DB repository.
type Gateway struct {
	repo *alt_db.AltDBRepository
}

// NewGateway constructs a recap articles gateway.
func NewGateway(repo *alt_db.AltDBRepository) *Gateway {
	return &Gateway{repo: repo}
}

// FetchRecapArticlesForAIMaterial delegates to the underlying repository with host filtering.
func (g *Gateway) FetchRecapArticlesForAIMaterial(ctx context.Context, query domain.RecapArticlesQuery, allowedHosts []string) (*domain.RecapArticlesPage, error) {
	return g.repo.FetchRecapArticles(ctx, query, allowedHosts)
}
