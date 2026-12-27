package usecase

import (
	"testing"
	"time"

	"rag-orchestrator/internal/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuestionPeriod(t *testing.T) {
	jst := time.FixedZone("JST", 9*60*60)
	day := func(month time.Month, d int) time.Time { return time.Date(2026, month, d, 0, 0, 0, 0, jst) }
	// Wednesday 01:30 in Japan, still Tuesday in UTC.
	now := time.Date(2026, 12, 16, 1, 30, 0, 0, jst).UTC()

	for question, want := range map[string]domain.Period{
		"今日のニュースは？":                                {From: day(12, 16), To: now},
		"昨日の半導体の話題を教えて":                            {From: day(12, 15), To: day(12, 16)},
		"一昨日の発表は？":                                 {From: day(12, 14), To: day(12, 15)},
		"今週のAIニュース":                                {From: day(12, 14), To: now},
		"先週のAIニュース":                                {From: day(12, 7), To: day(12, 14)},
		"今月のRustの動き":                               {From: day(12, 1), To: now},
		"先月のセキュリティ事故は？":                            {From: day(11, 1), To: day(12, 1)},
		"先週からの円相場":                                 {From: day(12, 7), To: now},
		"過去3日間の動き":                                 {From: now.AddDate(0, 0, -3), To: now},
		"直近２週間のまとめ":                                {From: now.AddDate(0, 0, -14), To: now},
		"ここ1か月の動向":                                 {From: now.AddDate(0, -1, 0), To: now},
		"What happened with Go yesterday?":         {From: day(12, 15), To: day(12, 16)},
		"AI news last week":                        {From: day(12, 7), To: day(12, 14)},
		"What changed since last month?":           {From: day(11, 1), To: now},
		"kernel releases in the past 10 days":      {From: now.AddDate(0, 0, -10), To: now},
		"Summarize the last 2 weeks of chip news.": {From: now.AddDate(0, 0, -14), To: now},
	} {
		got := questionPeriod(question, IntentTemporal, now)
		if assert.NotNil(t, got, question) {
			assert.True(t, want.From.Equal(got.From), "%s: from %s, want %s", question, got.From, want.From)
			assert.True(t, want.To.Equal(got.To), "%s: to %s, want %s", question, got.To, want.To)
		}
	}

	for _, question := range []string{
		"最近のAIニュース",
		"最新の動向は？",
		"latest AI news",
		"先週と今週の違いは？",
		"先週より円安になった理由",
		"先月に比べてどう変わった？",
		"昨日までの経緯",
		"第3週の予定",
		"過去の事例は？",
		"USA Today の記事",
		"2026年11月の法改正",
	} {
		assert.Nil(t, questionPeriod(question, IntentTemporal, now), question)
	}
}

func TestQuestionPeriod_OnlyForQuestionsAboutWhatHappenedInIt(t *testing.T) {
	now := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)

	for _, intent := range []IntentType{IntentTemporal, IntentGeneral, IntentSynthesis, IntentTopicDeepDive} {
		require.NotNil(t, questionPeriod("先週のAIニュース", intent, now), intent)
	}
	// Causes, comparisons and fact checks need articles from outside the period.
	for _, intent := range []IntentType{IntentCausalExplanation, IntentComparison, IntentFactCheck, IntentArticleScoped} {
		assert.Nil(t, questionPeriod("先週の株安の原因は？", intent, now), intent)
	}
}
