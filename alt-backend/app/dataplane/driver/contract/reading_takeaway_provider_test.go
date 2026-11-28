//go:build contract

package contract

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"alt/domain"
	"alt/orchestrator/port/reading_connection_port"
	"alt/orchestrator/port/reading_curation_port"
)

// Fixed ids the alt-butterfly-facade pact uses for the takeaway and connection
// interactions.
var (
	pactAnnotationID   = uuid.MustParse("22222222-2222-4222-8222-222222222222")
	pactOriginArticle  = uuid.MustParse("33333333-3333-4333-8333-333333333333")
	pactTargetArticle  = uuid.MustParse("44444444-4444-4444-8444-444444444444")
	pactTakeawayClock  = time.Date(2026, 11, 28, 0, 5, 0, 0, time.UTC)
	pactTakeawayCreate = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	pactConnectionRead = time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
)

// Provider states for the takeaway and connection procedures. The states
// that name a precondition of the data set the stub mode; "reading
// connections are disabled" selects a handler whose gate is closed.
const (
	stateTakeawaysEligible      = "takeaways"
	stateTakeawaysPaged         = "takeaways_paged"
	stateTakeawayOwnedQuestion  = "takeaway_question"
	stateTakeawayOwnedInsight   = "takeaway_insight"
	stateTakeawayNotOwned       = "takeaway_not_owned"
	stateConnectionsProposed    = "connections_proposed"
	stateConnectionsDisabled    = "connections_disabled"
	stateConnectionToJudge      = "connection_to_judge"
	takeawayPagedRowCount       = 31
	pactConnectionsThresholdVer = 1
)

func pactTakeaway(stance domain.AnnotationStance, article uuid.UUID, id uuid.UUID) domain.ArticleAnnotation {
	return domain.ArticleAnnotation{
		AnnotationID: id,
		ArticleID:    article,
		Stance:       stance,
		Note:         "A takeaway worth revisiting",
		CreatedAt:    pactTakeawayCreate,
	}
}

func (p *pactReadingState) ListTakeaways(_ context.Context, _ uuid.UUID, q reading_curation_port.TakeawayQuery) ([]domain.ArticleAnnotation, error) {
	switch p.getMode() {
	case stateTakeawaysEligible, stateTakeawayOwnedQuestion:
		return []domain.ArticleAnnotation{pactTakeaway(domain.StanceQuestion, pactOriginArticle, pactAnnotationID)}, nil
	case stateTakeawaysPaged:
		rows := make([]domain.ArticleAnnotation, 0, takeawayPagedRowCount)
		for i := 0; i < takeawayPagedRowCount; i++ {
			id := uuid.MustParse(fmt.Sprintf("22222222-2222-4222-8222-%012d", i+1))
			art := uuid.MustParse(fmt.Sprintf("33333333-3333-4333-8333-%012d", i+1))
			rows = append(rows, pactTakeaway(domain.StanceQuestion, art, id))
		}
		if int64(len(rows)) > int64(q.Limit) {
			rows = rows[:q.Limit]
		}
		return rows, nil
	case stateConnectionsProposed:
		return []domain.ArticleAnnotation{pactTakeaway(domain.StanceInsight, pactTargetArticle, pactAnnotationID)}, nil
	default:
		return nil, nil
	}
}

func (p *pactReadingState) GetAnnotationsByIDs(_ context.Context, _ uuid.UUID, _ []uuid.UUID) ([]domain.ArticleAnnotation, error) {
	switch p.getMode() {
	case stateTakeawayOwnedQuestion:
		return []domain.ArticleAnnotation{pactTakeaway(domain.StanceQuestion, pactOriginArticle, pactAnnotationID)}, nil
	case stateTakeawayOwnedInsight:
		return []domain.ArticleAnnotation{pactTakeaway(domain.StanceInsight, pactOriginArticle, pactAnnotationID)}, nil
	default:
		return nil, nil
	}
}

func (p *pactReadingState) ListThemeIDsForArticles(_ context.Context, _ uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := make(map[uuid.UUID][]string, len(ids))
	for _, id := range ids {
		out[id] = []string{"theme-1"}
	}
	return out, nil
}

func (p *pactReadingState) ListReadingConnections(_ context.Context, _ uuid.UUID, _ []uuid.UUID, _ int) (domain.ReadingConnectionsSnapshot, error) {
	switch p.getMode() {
	case stateConnectionsProposed:
		return domain.ReadingConnectionsSnapshot{
			EvaluatedOriginArticleIDs: []uuid.UUID{pactOriginArticle},
			Connections: []domain.ReadingConnection{{
				OriginArticleID: pactOriginArticle, TargetArticleID: pactTargetArticle,
				ThresholdVersion: pactConnectionsThresholdVer, Similarity: 0.8, Representation: "first_chunk", Rank: 1,
				ProposedAt: pactConnectionRead,
				// proto3 JSON omits a zero enum, but the consumer pact lists the key.
				Judgment: domain.ConnectionJudgmentConnected,
			}},
		}, nil
	case stateConnectionToJudge:
		return domain.ReadingConnectionsSnapshot{
			Connections: []domain.ReadingConnection{{
				OriginArticleID: pactOriginArticle, TargetArticleID: pactTargetArticle,
				ThresholdVersion: pactConnectionsThresholdVer, Similarity: 0.8, Representation: "first_chunk", Rank: 1,
				ProposedAt: pactConnectionRead,
			}},
		}, nil
	default:
		return domain.ReadingConnectionsSnapshot{}, nil
	}
}

func (p *pactReadingState) ListRecentReads(_ context.Context, _ uuid.UUID, _, _ time.Time, _ int32) ([]domain.ReadingSourceEntry, error) {
	return []domain.ReadingSourceEntry{{ArticleID: pactTargetArticle, FirstReadAt: pactConnectionRead, ReadRuleVersion: 1}}, nil
}

// FindSimilarAmong is never reached by the pact states: connections are served
// from the read model, so a call here is a regression the verification should
// surface.
func (p *pactReadingState) FindSimilarAmong(_ context.Context, _, _ string, _ []string, _ string) (reading_connection_port.CandidateSimilarityResult, error) {
	return reading_connection_port.CandidateSimilarityResult{}, fmt.Errorf("pact provider state must not trigger a similarity computation")
}
