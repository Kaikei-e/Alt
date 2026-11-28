package reading_curation_gateway

import (
	"context"

	"github.com/google/uuid"

	"alt/domain"
	"alt/orchestrator/port/reading_curation_port"
	"alt/shared/driver/sovereign_client"
)

type sovereignCurationClient interface {
	ListReadingAnnotations(ctx context.Context, userID uuid.UUID, articleIDs []uuid.UUID, limit int32) ([]sovereign_client.ReadingAnnotationRow, error)
	QueryReadingAnnotations(ctx context.Context, userID uuid.UUID, q sovereign_client.ReadingAnnotationsQuery) ([]sovereign_client.ReadingAnnotationRow, error)
	ListReadingThemeIDsForArticles(ctx context.Context, userID uuid.UUID, articleIDs []uuid.UUID) (map[uuid.UUID][]string, error)
	ListReadingThemeCurations(ctx context.Context, userID, themeID uuid.UUID, limit int32) ([]sovereign_client.ReadingThemeCurationRow, error)
}

// Gateway maps sovereign driver rows to domain annotation and curation models.
type Gateway struct {
	client sovereignCurationClient
}

var (
	_ reading_curation_port.ListArticleAnnotationsPort  = (*Gateway)(nil)
	_ reading_curation_port.ListThemeCurationsPort      = (*Gateway)(nil)
	_ reading_curation_port.ListTakeawaysPort           = (*Gateway)(nil)
	_ reading_curation_port.GetAnnotationsByIDsPort     = (*Gateway)(nil)
	_ reading_curation_port.ListThemeIDsForArticlesPort = (*Gateway)(nil)
)

func NewGateway(client sovereignCurationClient) *Gateway {
	if client == nil {
		panic("reading_curation_gateway: sovereign client is required")
	}
	return &Gateway{client: client}
}

func annotationFromRow(r sovereign_client.ReadingAnnotationRow) domain.ArticleAnnotation {
	return domain.ArticleAnnotation{
		AnnotationID:   r.AnnotationID,
		ArticleID:      r.ArticleID,
		Stance:         domain.AnnotationStance(r.Stance),
		Excerpt:        r.Excerpt,
		Note:           r.Note,
		CreatedAt:      r.CreatedAt,
		HiddenAt:       r.HiddenAt,
		ResolvedAt:     r.ResolvedAt,
		ResolutionNote: r.ResolutionNote,
	}
}

func annotationsFromRows(rows []sovereign_client.ReadingAnnotationRow) []domain.ArticleAnnotation {
	out := make([]domain.ArticleAnnotation, 0, len(rows))
	for _, r := range rows {
		out = append(out, annotationFromRow(r))
	}
	return out
}

func (g *Gateway) ListArticleAnnotations(ctx context.Context, userID uuid.UUID, articleIDs []uuid.UUID, limit int32) ([]domain.ArticleAnnotation, error) {
	rows, err := g.client.ListReadingAnnotations(ctx, userID, articleIDs, limit)
	if err != nil {
		return nil, err
	}
	return annotationsFromRows(rows), nil
}

func (g *Gateway) ListTakeaways(ctx context.Context, userID uuid.UUID, q reading_curation_port.TakeawayQuery) ([]domain.ArticleAnnotation, error) {
	dq := sovereign_client.ReadingAnnotationsQuery{ArticleIDs: q.ArticleIDs, Limit: q.Limit, CursorCreatedAt: q.CursorCreatedAt}
	if q.CursorCreatedAt != nil {
		dq.CursorAnnotationID = q.CursorAnnotationID.String()
	}
	rows, err := g.client.QueryReadingAnnotations(ctx, userID, dq)
	if err != nil {
		return nil, err
	}
	return annotationsFromRows(rows), nil
}

func (g *Gateway) GetAnnotationsByIDs(ctx context.Context, userID uuid.UUID, annotationIDs []uuid.UUID) ([]domain.ArticleAnnotation, error) {
	if len(annotationIDs) == 0 {
		return nil, nil
	}
	rows, err := g.client.QueryReadingAnnotations(ctx, userID, sovereign_client.ReadingAnnotationsQuery{AnnotationIDs: annotationIDs})
	if err != nil {
		return nil, err
	}
	return annotationsFromRows(rows), nil
}

func (g *Gateway) ListThemeIDsForArticles(ctx context.Context, userID uuid.UUID, articleIDs []uuid.UUID) (map[uuid.UUID][]string, error) {
	return g.client.ListReadingThemeIDsForArticles(ctx, userID, articleIDs)
}

func (g *Gateway) ListThemeCurations(ctx context.Context, userID, themeID uuid.UUID, limit int32) ([]domain.ThemeCuration, error) {
	rows, err := g.client.ListReadingThemeCurations(ctx, userID, themeID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ThemeCuration, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.ThemeCuration{
			CurationID:          r.CurationID,
			ThemeID:             r.ThemeID,
			Kind:                domain.ThemeCurationKind(r.ActionKind),
			TargetHash:          r.TargetHash,
			TargetText:          r.TargetText,
			UserNote:            r.UserNote,
			AugurConversationID: r.AugurConversationID,
			CreatedAt:           r.CreatedAt,
		})
	}
	return out, nil
}
