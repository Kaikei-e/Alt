package reading_curation_port

import (
	"context"
	"time"

	"github.com/google/uuid"

	"alt/domain"
)

// TakeawayQuery selects one page of a user's takeaways in created_at DESC,
// annotation_id ASC order. CursorCreatedAt nil means the first page. Hidden
// and resolved takeaways are included. A non-empty ArticleIDs restricts the
// rows to those articles.
type TakeawayQuery struct {
	ArticleIDs         []uuid.UUID
	Limit              int32
	CursorCreatedAt    *time.Time
	CursorAnnotationID uuid.UUID
}

// ListTakeawaysPort reads a page of a user's non-deleted takeaways.
type ListTakeawaysPort interface {
	ListTakeaways(ctx context.Context, userID uuid.UUID, q TakeawayQuery) ([]domain.ArticleAnnotation, error)
}

// GetAnnotationsByIDsPort reads the user's own annotations by id. Ids that do
// not exist, are deleted, or belong to another user are simply absent.
type GetAnnotationsByIDsPort interface {
	GetAnnotationsByIDs(ctx context.Context, userID uuid.UUID, annotationIDs []uuid.UUID) ([]domain.ArticleAnnotation, error)
}

// ListThemeIDsForArticlesPort maps articles to the themes that currently
// contain them. Articles without a theme are absent from the map.
type ListThemeIDsForArticlesPort interface {
	ListThemeIDsForArticles(ctx context.Context, userID uuid.UUID, articleIDs []uuid.UUID) (map[uuid.UUID][]string, error)
}
