package usecase_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestAnswerWithRAG_OpenedArticleID_PlannerPathAndFallback(t *testing.T) {
	articleID := uuid.New().String()
	userID := uuid.New().String()
	testLogger := slog.New(slog.DiscardHandler)

	t.Run("sets OpenedArticleID when planner adds article to candidates", func(t *testing.T) {
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		mockQP := new(mockQueryPlannerPort)
		articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   "background",
			Intent:          "topic_deep_dive",
			RetrievalPolicy: "global_only",
			AnswerFormat:    "detail",
		}, nil)

		var seen usecase.RetrieveContextInput
		articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) {
				seen = args.Get(1).(usecase.RetrieveContextInput)
			}).
			Return(&usecase.RetrieveContextOutput{
				Contexts: []usecase.ContextItem{{
					ChunkText: "background chunk",
					Title:     "Example article",
					ArticleID: articleID,
					Score:     1.0,
					ChunkID:   uuid.New(),
				}},
			}, nil)
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).Return(&usecase.RetrieveContextOutput{}, nil)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: answerJSON("answer [1]")}, nil)

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			usecase.NewXMLPromptBuilder(),
			mockLLM,
			usecase.NewOutputValidator(5),
			7, 512, 6000,
			"v1", "en",
			testLogger,
			testPromptBudgetOpt(),
			usecase.WithQueryPlanner(mockQP),
			usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
		)

		_, err := uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:  articleScopedQuery(articleID, "Example article", "background"),
			UserID: userID,
		})
		require.NoError(t, err)
		assert.Equal(t, articleID, seen.OpenedArticleID)
	})

	t.Run("sets OpenedArticleID on constrained fallback and clears it on unrestricted fallback", func(t *testing.T) {
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		mockQP := new(mockQueryPlannerPort)
		articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}

		mockQP.On("PlanQuery", mock.Anything, mock.Anything).Return(&domain.QueryPlan{
			ResolvedQuery:   "summary",
			Intent:          "article_scoped",
			RetrievalPolicy: "article_only",
			AnswerFormat:    "summary",
		}, nil)
		articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, usecase.ErrArticleNotIndexed)

		var calls []usecase.RetrieveContextInput
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) {
				calls = append(calls, args.Get(1).(usecase.RetrieveContextInput))
			}).
			Return(&usecase.RetrieveContextOutput{}, nil)
		mockLLM.On("Chat", mock.Anything, mock.Anything, mock.Anything).
			Return(&domain.LLMResponse{Text: answerJSON("answer")}, nil).Maybe()

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			usecase.NewXMLPromptBuilder(),
			mockLLM,
			usecase.NewOutputValidator(5),
			7, 512, 6000,
			"v1", "en",
			testLogger,
			testPromptBudgetOpt(),
			usecase.WithQueryPlanner(mockQP),
			usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
		)

		_, _ = uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:  articleScopedQuery(articleID, "Example article", "summary"),
			UserID: userID,
		})
		require.Len(t, calls, 2)
		assert.Equal(t, []string{articleID}, calls[0].CandidateArticleIDs)
		assert.Equal(t, articleID, calls[0].OpenedArticleID)
		assert.Nil(t, calls[1].CandidateArticleIDs)
		assert.Empty(t, calls[1].OpenedArticleID)
	})

	t.Run("sets OpenedArticleID on legacy constrained fallback", func(t *testing.T) {
		mockRetrieve := new(mockRetrieveContextUsecase)
		mockLLM := new(mockLLMClient)
		articleStrategy := &mockRetrievalStrategy{name: "article_scoped"}

		articleStrategy.On("Retrieve", mock.Anything, mock.Anything, mock.Anything).
			Return(nil, usecase.ErrArticleNotIndexed)

		var calls []usecase.RetrieveContextInput
		mockRetrieve.On("Execute", mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) {
				calls = append(calls, args.Get(1).(usecase.RetrieveContextInput))
			}).
			Return(&usecase.RetrieveContextOutput{}, errors.New("empty"))

		uc := usecase.NewAnswerWithRAGUsecase(
			mockRetrieve,
			usecase.NewXMLPromptBuilder(),
			mockLLM,
			usecase.NewOutputValidator(5),
			7, 512, 6000,
			"v1", "en",
			testLogger,
			testPromptBudgetOpt(),
			usecase.WithStrategy(usecase.IntentArticleScoped, articleStrategy),
		)

		_, _ = uc.Execute(context.Background(), usecase.AnswerWithRAGInput{
			Query:  articleScopedQuery(articleID, "Example article", "summary"),
			UserID: userID,
		})
		require.Len(t, calls, 2)
		assert.Equal(t, []string{articleID}, calls[0].CandidateArticleIDs)
		assert.Equal(t, articleID, calls[0].OpenedArticleID)
		assert.Empty(t, calls[1].OpenedArticleID)
	})
}
