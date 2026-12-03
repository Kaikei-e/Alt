package usecase

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	detailedTitleArticleID      = "00000000-0000-4000-8000-000000000071"
	detailedTitleArticleHeading = "A detailed look at Linux kernel patches"
	nonDetailedArticleQuestion  = "修正済みカーネルを適用するコマンドは？"
	detailedArticleQuestion     = "修正済みカーネルの適用手順を詳しく教えて"
)

func buildArticleEnvelope(title, articleID, question string) string {
	return "Regarding the article: " + title + " [articleId: " + articleID + "]\n\nQuestion:\n" + question
}

func TestDeriveAcceptanceProfile_ArticleTitleDetailedWordDoesNotForceDetail(t *testing.T) {
	envelope := buildArticleEnvelope(detailedTitleArticleHeading, detailedTitleArticleID, nonDetailedArticleQuestion)
	parsed := ParseQueryIntent(envelope)
	require.Equal(t, IntentArticleScoped, parsed.IntentType)
	require.Equal(t, nonDetailedArticleQuestion, parsed.UserQuestion)

	promptData := &promptBuildResult{
		intentType:    IntentArticleScoped,
		subIntentType: SubIntentNone,
		plannerOutput: nil,
	}

	profile := deriveAcceptanceProfile(AnswerWithRAGInput{Query: envelope}, promptData)

	assert.Equal(t, "default", profile.name, "article title words like 'detailed' must not promote a non-detailed question to the detail profile")
}

func TestDeriveAcceptanceProfile_ArticleQuestionRequestingDetailSelectsDetail(t *testing.T) {
	envelope := buildArticleEnvelope(detailedTitleArticleHeading, detailedTitleArticleID, detailedArticleQuestion)
	parsed := ParseQueryIntent(envelope)
	require.Equal(t, IntentArticleScoped, parsed.IntentType)
	require.Equal(t, detailedArticleQuestion, parsed.UserQuestion)

	promptData := &promptBuildResult{
		intentType:    IntentArticleScoped,
		subIntentType: SubIntentNone,
		plannerOutput: nil,
	}

	profile := deriveAcceptanceProfile(AnswerWithRAGInput{Query: envelope}, promptData)

	assert.Equal(t, "detail", profile.name, "explicit detail signal in the user question must still select the detail profile")
}

func TestShouldRetryGeneratedAnswer_DetailedTitleNonDetailedQuestionDoesNotRetry(t *testing.T) {
	u := &answerWithRAGUsecase{maxTokens: 512}
	envelope := buildArticleEnvelope(detailedTitleArticleHeading, detailedTitleArticleID, nonDetailedArticleQuestion)
	promptData := &promptBuildResult{
		intentType:    IntentArticleScoped,
		subIntentType: SubIntentNone,
	}
	answer := &LLMAnswer{
		Answer: strings.Repeat("あ", 150),
		Citations: []LLMCitation{
			{ChunkID: "chunk-1"},
			{ChunkID: "chunk-2"},
		},
	}
	require.Equal(t, 150, utf8.RuneCountInString(answer.Answer))

	t.Run("derived_profile", func(t *testing.T) {
		profile := deriveAcceptanceProfile(AnswerWithRAGInput{Query: envelope}, promptData)
		assert.False(t, u.shouldRetryGeneratedAnswer(envelope, answer, promptData, nil, profile))
	})

	t.Run("default_profile_with_min_runes", func(t *testing.T) {
		profile := answerAcceptanceProfile{
			name:                "default",
			maxRetries:          1,
			acceptMinRunes:      240,
			minCitations:        0,
			strictLongForm:      false,
			rejectTruncatedJSON: false,
		}
		assert.False(t, u.shouldRetryGeneratedAnswer(envelope, answer, promptData, nil, profile))
	})
}

func TestBuildCorrectiveRetryInput_ArticleScopedDefaultProfileUsesAnswerFirstHint(t *testing.T) {
	u := &answerWithRAGUsecase{maxTokens: 512}
	envelope := buildArticleEnvelope(detailedTitleArticleHeading, detailedTitleArticleID, nonDetailedArticleQuestion)
	promptData := &promptBuildResult{
		intentType:    IntentArticleScoped,
		subIntentType: SubIntentNone,
		maxTokens:     512,
	}
	profile := answerAcceptanceProfile{
		name:       "default",
		maxRetries: 1,
	}

	got := u.buildCorrectiveRetryInput(AnswerWithRAGInput{Query: envelope}, promptData, profile, 1)

	assert.Contains(t, got.Query, nonDetailedArticleQuestion)
	assert.NotContains(t, got.Query, "短くまとめず、複数段落で")
	assert.Contains(t, got.Query, "最初の文で質問に直接答え")
	assert.NotContains(t, got.Query, "直接原因、背景要因、影響、未確定点")
}

func TestBuildCorrectiveRetryInput_GeneralDefaultProfileKeepsExistingHint(t *testing.T) {
	u := &answerWithRAGUsecase{maxTokens: 512}
	query := nonDetailedArticleQuestion
	promptData := &promptBuildResult{
		intentType:    IntentGeneral,
		subIntentType: SubIntentNone,
		maxTokens:     512,
	}
	profile := answerAcceptanceProfile{
		name:       "default",
		maxRetries: 1,
	}

	got := u.buildCorrectiveRetryInput(AnswerWithRAGInput{Query: query}, promptData, profile, 1)

	assert.Contains(t, got.Query, query)
	assert.Contains(t, got.Query, "より詳しく、直接原因、背景要因、影響、未確定点を分けて説明してください。")
}
