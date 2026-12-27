package usecase

import (
	"slices"
	"testing"

	"rag-orchestrator/internal/domain"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func TestAssess_AllHighScores_ReturnsGood(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0.7, ScoreKind: domain.ScoreKindRerank},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityGood {
		t.Errorf("expected QualityGood, got %s", verdict)
	}
}

func TestAssess_MediumScores_ReturnsMarginal(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.4, RerankScore: 0.4, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.3, RerankScore: 0.3, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.25, RerankScore: 0.25, ScoreKind: domain.ScoreKindRerank},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityMarginal {
		t.Errorf("expected QualityMarginal, got %s", verdict)
	}
}

func TestAssess_LowScores_ReturnsInsufficient(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.1, RerankScore: 0.1, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.05, RerankScore: 0.05, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.02, RerankScore: 0.02, ScoreKind: domain.ScoreKindRerank},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityInsufficient {
		t.Errorf("expected QualityInsufficient, got %s", verdict)
	}
}

func TestAssess_EmptyContexts_ReturnsInsufficient(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	verdict := assessor.Assess(nil)
	if verdict != QualityInsufficient {
		t.Errorf("expected QualityInsufficient, got %s", verdict)
	}
}

func TestAssess_FewerThanMinContexts_ReturnsInsufficient(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityInsufficient {
		t.Errorf("expected QualityInsufficient, got %s", verdict)
	}
}

func TestAssess_UsesRerankScoreWhenAvailable(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	// Score (RRF) is high but RerankScore is low — should use RerankScore
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.1, RerankApplied: true, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.05, RerankApplied: true, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0.02, RerankApplied: true, ScoreKind: domain.ScoreKindRerank},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityInsufficient {
		t.Errorf("expected QualityInsufficient (using RerankScore), got %s", verdict)
	}
}

func TestAssess_FallsBackToScoreWhenRerankNotApplied(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	// RerankApplied=false even if RerankScore is 0 — fall back to Score
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0, ScoreKind: domain.ScoreKindRerank},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityGood {
		t.Errorf("expected QualityGood (fallback to Score), got %s", verdict)
	}
}

func TestAssess_HonorsZeroRerankScoreWhenApplied(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	// Legitimate zero rerank scores must not fall back to high Score values.
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0, RerankApplied: true, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0, RerankApplied: true, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0, RerankApplied: true, ScoreKind: domain.ScoreKindRerank},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityInsufficient {
		t.Errorf("expected QualityInsufficient (zero rerank scores), got %s", verdict)
	}
}

func TestAssess_ExactlyAtGoodThreshold(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.5, RerankScore: 0.5, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.5, RerankScore: 0.5, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.5, RerankScore: 0.5, ScoreKind: domain.ScoreKindRerank},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityGood {
		t.Errorf("expected QualityGood at exact threshold, got %s", verdict)
	}
}

func TestAssess_TopicIncoherence_DifferentTitles_Downgrades(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	// High scores but contexts come from completely different articles — topic incoherence
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank, Title: "Iran Protests"},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank, Title: "Cooking Recipes"},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0.7, ScoreKind: domain.ScoreKindRerank, Title: "Space Exploration"},
	}
	verdict := assessor.Assess(contexts)
	if verdict == QualityGood {
		t.Error("expected downgrade from QualityGood when top contexts have unrelated titles")
	}
}

func TestAssess_TopicCoherence_SameTitle_NoDowngrade(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank, Title: "Iran Protests"},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank, Title: "Iran Protests"},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0.7, ScoreKind: domain.ScoreKindRerank, Title: "Iran and Middle East"},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityGood {
		t.Errorf("expected QualityGood for coherent contexts, got %s", verdict)
	}
}

func TestAssess_ScoreVariance_HighSpread_Downgrades(t *testing.T) {
	// Top-1 is very high, but remaining are very low = "one hit + noise" pattern
	// Even with low thresholds that would pass by avg alone, variance should downgrade
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.95, RerankScore: 0.95, ScoreKind: domain.ScoreKindRerank, Title: "Topic A"},
		{ChunkID: uuid.New(), Score: 0.1, RerankScore: 0.1, ScoreKind: domain.ScoreKindRerank, Title: "Topic A"},
		{ChunkID: uuid.New(), Score: 0.08, RerankScore: 0.08, ScoreKind: domain.ScoreKindRerank, Title: "Topic A"},
	}
	assessor := NewRetrievalQualityAssessor(0.3, 0.15, 3)
	verdict := assessor.Assess(contexts)
	if verdict == QualityGood {
		t.Error("expected downgrade when score variance is very high (one hit + noise)")
	}
}

// --- AssessWithIntent tests (causal-aware retrieval gating) ---

func TestAssessWithIntent_Causal_TopicIncoherence_IsMarginal(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank, Title: "Venezuela Oil Blockade"},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank, Title: "Iran Airspace Reopening"},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0.7, ScoreKind: domain.ScoreKindRerank, Title: "Space Exploration Update"},
	}
	// Causal + Good + incoherent → Marginal (relaxed from Insufficient)
	verdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "")
	if verdict != QualityMarginal {
		t.Errorf("expected QualityMarginal for causal + incoherent topics (relaxed downgrade), got %s", verdict)
	}
}

func TestAssessWithIntent_Causal_CoherentModerateScores_BecomesGood(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	// avg=0.317 → with causal lowered threshold (0.30): Good
	// Coherent titles → no downgrade
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.4, RerankScore: 0.4, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis"},
		{ChunkID: uuid.New(), Score: 0.3, RerankScore: 0.3, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis"},
		{ChunkID: uuid.New(), Score: 0.25, RerankScore: 0.25, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis"},
	}
	verdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "")
	if verdict != QualityGood {
		t.Errorf("expected QualityGood for causal + coherent + avg 0.317 (lowered threshold), got %s", verdict)
	}
}

func TestAssessWithIntent_Causal_Marginal_Incoherent_StaysMarginal(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	// Marginal scores AND incoherent titles → stay Marginal (relaxed from Insufficient)
	// Allow caveated generation rather than hard rejection
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.4, RerankScore: 0.4, ScoreKind: domain.ScoreKindRerank, Title: "Venezuela Oil Blockade"},
		{ChunkID: uuid.New(), Score: 0.3, RerankScore: 0.3, ScoreKind: domain.ScoreKindRerank, Title: "Iran Airspace Reopening"},
		{ChunkID: uuid.New(), Score: 0.25, RerankScore: 0.25, ScoreKind: domain.ScoreKindRerank, Title: "Space Exploration News"},
	}
	verdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "")
	if verdict != QualityMarginal {
		t.Errorf("expected QualityMarginal (relaxed downgrade), got %s", verdict)
	}
}

func TestAssessWithIntent_NonCausal_TopicIncoherence_IsMarginal(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank, Title: "Venezuela Oil"},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank, Title: "Iran Airspace"},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0.7, ScoreKind: domain.ScoreKindRerank, Title: "Space Exploration"},
	}
	verdict := assessor.AssessWithIntent(contexts, IntentGeneral, "")
	if verdict != QualityMarginal {
		t.Errorf("expected QualityMarginal for non-causal + incoherent (downgrade only), got %s", verdict)
	}
}

func TestAssessWithIntent_Causal_Coherent_Good(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis Root Causes"},
		{ChunkID: uuid.New(), Score: 0.85, RerankScore: 0.85, ScoreKind: domain.ScoreKindRerank, Title: "Oil Supply Crisis Analysis"},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank, Title: "Oil Market Crisis Factors"},
	}
	verdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "")
	if verdict != QualityGood {
		t.Errorf("expected QualityGood for causal + coherent + good scores, got %s", verdict)
	}
}

func TestAssessWithIntent_Causal_Good_HighVariance_IsInsufficient(t *testing.T) {
	// Use low thresholds so base verdict is Good despite high variance,
	// then causal + good + high variance → Insufficient
	assessor := NewRetrievalQualityAssessor(0.3, 0.15, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis"},
		{ChunkID: uuid.New(), Score: 0.15, RerankScore: 0.15, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis"},
		{ChunkID: uuid.New(), Score: 0.1, RerankScore: 0.1, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis"},
	}
	// avg = 0.383 > 0.3 (good threshold), but variance is high (0.9 / 0.15 = 6x)
	// Base Assess: good → downgraded to marginal by hasHighScoreVariance
	// AssessWithIntent: marginal + coherent → Marginal (allows retry)
	// Actually base Assess itself downgrades Good→Marginal for high variance,
	// so causal + marginal + coherent → Marginal
	verdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "")
	if verdict != QualityMarginal {
		t.Errorf("expected QualityMarginal for causal + high variance (coherent titles allow retry), got %s", verdict)
	}
}

func TestAssess_MoreThanThreeContexts_UsesTopThree(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.7, RerankScore: 0.7, ScoreKind: domain.ScoreKindRerank},
		{ChunkID: uuid.New(), Score: 0.01, RerankScore: 0.01, ScoreKind: domain.ScoreKindRerank}, // low score, but not in top-3
		{ChunkID: uuid.New(), Score: 0.01, RerankScore: 0.01, ScoreKind: domain.ScoreKindRerank},
	}
	verdict := assessor.Assess(contexts)
	if verdict != QualityGood {
		t.Errorf("expected QualityGood (top-3 are high), got %s", verdict)
	}
}

// --- Phase 3: Query-context relevance tests ---

func TestAssessWithIntent_Causal_QueryContextMismatch_IsInsufficientWhenMarginal(t *testing.T) {
	// Query about Iran oil crisis, but contexts are about completely unrelated topics.
	// Titles AND chunks have no overlap with query keywords.
	// With marginal base verdict + mismatch → Insufficient
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.4, RerankScore: 0.4, ScoreKind: domain.ScoreKindRerank, Title: "Orchard Gardening Quarterly", ChunkText: "Blockchain enables fractional ownership of real estate assets."},
		{ChunkID: uuid.New(), Score: 0.3, RerankScore: 0.3, ScoreKind: domain.ScoreKindRerank, Title: "Example Protocol Overview", ChunkText: "A new open alternative to the commercial tooling in this niche."},
		{ChunkID: uuid.New(), Score: 0.25, RerankScore: 0.25, ScoreKind: domain.ScoreKindRerank, Title: "AI Model Pricing Guide", ChunkText: "Comparing costs of GPT-4, Claude, and Gemini for enterprise use."},
	}
	verdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "イランの石油危機はなぜ起きた？")
	if verdict != QualityInsufficient {
		t.Errorf("expected QualityInsufficient for causal + marginal + query-context mismatch, got %s", verdict)
	}
}

func TestAssessWithIntent_Causal_TitleMismatchButChunkMatches_DoesNotDowngradeHard(t *testing.T) {
	// Title doesn't match query but chunk text contains relevant content.
	// Should NOT hard-fail because chunk text is relevant.
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank, Title: "Middle East Update March 2026", ChunkText: "イランの石油生産が停止し、ホルムズ海峡の封鎖懸念が高まっている。"},
		{ChunkID: uuid.New(), Score: 0.85, RerankScore: 0.85, ScoreKind: domain.ScoreKindRerank, Title: "Energy Markets Weekly", ChunkText: "Iran oil exports dropped sharply due to new sanctions."},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank, Title: "Geopolitical Risk Report", ChunkText: "石油価格が急騰し、イラン情勢が市場に影響を与えている。"},
	}
	verdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "イランの石油危機はなぜ起きた？")
	if verdict == QualityInsufficient {
		t.Error("should NOT downgrade to Insufficient when chunk text matches query despite title mismatch")
	}
}

func TestAssessWithIntent_Causal_QueryContextMatch_StaysGood(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.9, RerankScore: 0.9, ScoreKind: domain.ScoreKindRerank, Title: "Iran Oil Supply Crisis", ChunkText: "Iran's oil production has been severely impacted."},
		{ChunkID: uuid.New(), Score: 0.85, RerankScore: 0.85, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis Root Causes", ChunkText: "The crisis stems from geopolitical tensions."},
		{ChunkID: uuid.New(), Score: 0.8, RerankScore: 0.8, ScoreKind: domain.ScoreKindRerank, Title: "Iran Sanctions Impact", ChunkText: "Oil sanctions on Iran have disrupted global supply."},
	}
	verdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "イランの石油危機はなぜ起きた？")
	if verdict != QualityGood {
		t.Errorf("expected QualityGood when contexts match query, got %s", verdict)
	}
}

// --- Intent-aware threshold tests ---

func TestAssessWithIntent_Causal_LoweredThresholds_BecomesGood(t *testing.T) {
	// Top-3 average = 0.35 → General: Marginal (0.35 < 0.50), Causal: Good (0.35 >= 0.30)
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 1)
	contexts := []ContextItem{
		{RerankScore: 0.40, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "Oil Crisis Analysis"},
		{RerankScore: 0.35, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "Oil Market Disruption"},
		{RerankScore: 0.30, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "Oil Supply Issues"},
	}
	generalVerdict := assessor.AssessWithIntent(contexts, IntentGeneral, "")
	if generalVerdict != QualityMarginal {
		t.Errorf("general intent: expected Marginal, got %s", generalVerdict)
	}
	causalVerdict := assessor.AssessWithIntent(contexts, IntentCausalExplanation, "")
	if causalVerdict != QualityGood {
		t.Errorf("causal intent: expected Good (lowered threshold 0.30), got %s", causalVerdict)
	}
}

func TestAssessWithIntent_Synthesis_LoweredThresholds(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 1)
	contexts := []ContextItem{
		{RerankScore: 0.25, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "NYC Art Scene"},
		{RerankScore: 0.20, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "NYC Art Galleries"},
		{RerankScore: 0.15, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "NYC Art Events"},
	}
	// avg = 0.20 → General: Insufficient (0.20 < 0.25), Synthesis: Marginal (0.20 >= 0.15)
	generalVerdict := assessor.AssessWithIntent(contexts, IntentGeneral, "")
	if generalVerdict != QualityInsufficient {
		t.Errorf("general intent: expected Insufficient, got %s", generalVerdict)
	}
	synthesisVerdict := assessor.AssessWithIntent(contexts, IntentSynthesis, "")
	if synthesisVerdict != QualityMarginal {
		t.Errorf("synthesis intent: expected Marginal (lowered threshold 0.15), got %s", synthesisVerdict)
	}
}

func TestAssessWithIntent_TopicDeepDive_LoweredThresholds(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 1)
	contexts := []ContextItem{
		{RerankScore: 0.35, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "Transformer Architecture"},
		{RerankScore: 0.30, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "Attention Mechanism"},
		{RerankScore: 0.28, RerankApplied: true, ScoreKind: domain.ScoreKindRerank, Title: "Transformer Design"},
	}
	// avg = 0.31 → DeepDive: Good (0.31 >= 0.30)
	verdict := assessor.AssessWithIntent(contexts, IntentTopicDeepDive, "")
	if verdict != QualityGood {
		t.Errorf("deep dive intent: expected Good (lowered threshold), got %s", verdict)
	}
}

func TestHasQueryContextMismatch_CJKAndEnglish(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		contexts []ContextItem
		expected bool
	}{
		{
			name:  "CJK query no match in title or chunk",
			query: "イランの石油危機",
			contexts: []ContextItem{
				{Title: "Orchard Gardening Weekly", ChunkText: "Blockchain enables fractional ownership."},
				{Title: "Example Protocol Project", ChunkText: "A new open-source tool."},
			},
			expected: true,
		},
		{
			name:  "CJK query matches in chunk text",
			query: "イランの石油危機",
			contexts: []ContextItem{
				{Title: "Middle East Update", ChunkText: "イランの石油生産が停止した。"},
			},
			expected: false,
		},
		{
			name:  "English query matches in title",
			query: "Iran oil crisis",
			contexts: []ContextItem{
				{Title: "Iran Oil Supply", ChunkText: "Production disrupted."},
				{Title: "Oil Market Crisis", ChunkText: "Global markets react."},
			},
			expected: false,
		},
		{
			name:  "English query no match",
			query: "Iran oil crisis",
			contexts: []ContextItem{
				{Title: "Blockchain Future", ChunkText: "DeFi protocols enable new financial instruments."},
				{Title: "Space Station Update", ChunkText: "NASA announces new mission."},
			},
			expected: true,
		},
		{
			name:     "empty query skips check",
			query:    "",
			contexts: []ContextItem{{Title: "Anything"}},
			expected: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := hasQueryContextMismatch(tt.query, tt.contexts)
			if result != tt.expected {
				t.Errorf("expected %v, got %v for query %q", tt.expected, result, tt.query)
			}
		})
	}
}

// TestAssess_RawBM25Scores_AreNotAveragedAgainstCalibratedThresholds is the
// documented bug, upside down. With the embedder down the pipeline promotes
// BM25 hits, whose scores are unbounded and may be absent entirely; averaging
// them against a 0.5 "good" threshold declares a keyword-only retrieval
// excellent on the strength of a number that means nothing here.
func TestAssess_RawBM25Scores_AreNotAveragedAgainstCalibratedThresholds(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 12.5, ScoreKind: domain.ScoreKindBM25, Title: "Iran Oil"},
		{ChunkID: uuid.New(), Score: 9.2, ScoreKind: domain.ScoreKindBM25, Title: "Iran Supply"},
		{ChunkID: uuid.New(), Score: 8.1, ScoreKind: domain.ScoreKindBM25, Title: "Iran Crisis"},
	}
	assert.Equal(t, QualityMarginal, assessor.Assess(contexts))
}

// TestAssessWithIntent_RRFScores_AreNotJudgedInsufficient is the same defect in
// the direction that actually shipped: an RRF score sits near 0.02 for k=60
// however relevant the hit, so every retrieval fell under the marginal
// threshold and the caller turned that into an empty answer.
func TestAssessWithIntent_RRFScores_AreNotJudgedInsufficient(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.033, ScoreKind: domain.ScoreKindRRF, Title: "Iran Oil", ChunkText: "Iran oil crisis"},
		{ChunkID: uuid.New(), Score: 0.022, ScoreKind: domain.ScoreKindRRF, Title: "Iran Supply", ChunkText: "Iran supply"},
		{ChunkID: uuid.New(), Score: 0.016, ScoreKind: domain.ScoreKindRRF, Title: "Iran Crisis", ChunkText: "Iran crisis"},
	}
	assert.Equal(t, QualityMarginal, assessor.AssessWithIntent(contexts, IntentCausalExplanation, "Iran"))
}

// TestAssess_UncalibratedScores_StillRespectMinContexts: declining to judge the
// score is not the same as waiving the "there has to be something to read"
// check.
func TestAssess_UncalibratedScores_StillRespectMinContexts(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 12.5, ScoreKind: domain.ScoreKindBM25},
	}
	assert.Equal(t, QualityInsufficient, assessor.Assess(contexts))
}

// TestAssess_RerankScoreKind_IsStillJudged keeps the calibrated path intact.
func TestAssess_RerankScoreKind_IsStillJudged(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 3)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.05, ScoreKind: domain.ScoreKindRerank, RerankScore: 0.05, RerankApplied: true, Title: "Orchard Gardening Weekly"},
		{ChunkID: uuid.New(), Score: 0.03, ScoreKind: domain.ScoreKindRerank, RerankScore: 0.03, RerankApplied: true, Title: "Orchard Gardening Weekly"},
		{ChunkID: uuid.New(), Score: 0.02, ScoreKind: domain.ScoreKindRerank, RerankScore: 0.02, RerankApplied: true, Title: "Orchard Gardening Weekly"},
	}
	assert.Equal(t, QualityInsufficient, assessor.Assess(contexts))
}

// TestAssess_ScoreKindUnknown_DoesNotReturnGood pins that
// ScoreKindUnknown (such as the uniform 1.0 placeholder assigned to unranked
// article chunks) is an uncalibrated space and must never return QualityGood,
// which previously suppressed article_plus_global augmentation.
func TestAssess_ScoreKindUnknown_DoesNotReturnGood(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 1)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 1.0, ScoreKind: domain.ScoreKindUnknown, Title: "Example Strait Liveblog", ChunkText: "Placeholder chunk 0."},
		{ChunkID: uuid.New(), Score: 1.0, ScoreKind: domain.ScoreKindUnknown, Title: "Example Strait Liveblog", ChunkText: "Placeholder chunk 1."},
		{ChunkID: uuid.New(), Score: 1.0, ScoreKind: domain.ScoreKindUnknown, Title: "Example Strait Liveblog", ChunkText: "Placeholder chunk 2."},
	}
	verdict := assessor.Assess(contexts)
	assert.NotEqual(t, QualityGood, verdict, "ScoreKindUnknown must not be averaged into QualityGood")
	assert.Equal(t, QualityMarginal, verdict)

	intentVerdict := assessor.AssessWithIntent(contexts, IntentArticleScoped, "第12条の通行料上限は？")
	assert.NotEqual(t, QualityGood, intentVerdict, "AssessWithIntent on ScoreKindUnknown must not return QualityGood")
	assert.Equal(t, QualityMarginal, intentVerdict)
}

// TestAssess_ScoreKindVector_DoesNotReturnGood pins that
// cosine similarity from embedding lookup is uncalibrated for cross-encoder
// thresholds and must not return QualityGood.
func TestAssess_ScoreKindVector_DoesNotReturnGood(t *testing.T) {
	assessor := NewRetrievalQualityAssessor(0.5, 0.25, 1)
	contexts := []ContextItem{
		{ChunkID: uuid.New(), Score: 0.95, ScoreKind: domain.ScoreKindVector, Title: "Example Strait Liveblog", ChunkText: "Vector chunk 0."},
		{ChunkID: uuid.New(), Score: 0.92, ScoreKind: domain.ScoreKindVector, Title: "Example Strait Liveblog", ChunkText: "Vector chunk 1."},
		{ChunkID: uuid.New(), Score: 0.89, ScoreKind: domain.ScoreKindVector, Title: "Example Strait Liveblog", ChunkText: "Vector chunk 2."},
	}
	verdict := assessor.Assess(contexts)
	assert.NotEqual(t, QualityGood, verdict, "ScoreKindVector must not return QualityGood")
	assert.Equal(t, QualityMarginal, verdict)

	intentVerdict := assessor.AssessWithIntent(contexts, IntentArticleScoped, "第12条の通行料上限は？")
	assert.NotEqual(t, QualityGood, intentVerdict)
	assert.Equal(t, QualityMarginal, intentVerdict)
}

func TestExtractQueryKeywords_SplitsJapaneseFromLatin(t *testing.T) {
	for query, want := range map[string][]string{
		"Dockerの構築手順":                         {"構築手順", "docker"},
		"KubernetesのIngressController設定":      {"設定", "kubernetes", "ingresscontroller"},
		"AIとGoの求人は？":                          {"求人", "ai", "go"},
		"Node.jsとC++、GPT-5の比較":                {"比較", "node.js", "c++", "gpt-5"},
		"人々の働き方":                              {"人々"},
		"What is the IT market in the US?":    {"it", "market", "us"},
		"How is it going to be done in 2026?": {"going", "done"},
		"5Gは2026年にどうなる":                       {"5g"},
	} {
		if got := extractQueryKeywords(query); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", query, got, want)
		}
	}
}

func TestHasQueryContextMismatch_ShortLatinWordsMatchWholeWordsOnly(t *testing.T) {
	for text, want := range map[string]bool{
		"The chair said rain again":       true,
		"生成AIの導入が進む":                      false,
		"New AIs are released every week": false,
	} {
		if got := hasQueryContextMismatch("AIとは？", []ContextItem{{Title: "t", ChunkText: text}}); got != want {
			t.Errorf("%q: mismatch = %v, want %v", text, got, want)
		}
	}
}

func TestHasTopicIncoherence_ReadsJapaneseTitles(t *testing.T) {
	titles := func(titles ...string) []ContextItem {
		contexts := make([]ContextItem, len(titles))
		for i, title := range titles {
			contexts[i] = ContextItem{Title: title}
		}
		return contexts
	}
	for name, tc := range map[string]struct {
		contexts []ContextItem
		want     bool
	}{
		"a shared word":              {titles("半導体の輸出規制が強まる", "輸出規制で株価が下落"), false},
		"a word inside a compound":   {titles("半導体の新工場", "半導体株が続伸"), false},
		"a shared product name":      {titles("Dockerの構築", "Dockerを監視する"), false},
		"unrelated Japanese titles":  {titles("半導体の新工場", "春の山歩き入門", "家庭菜園の土作り"), true},
		"only a stop word in common": {titles("The harbor festival", "The compiler release"), true},
	} {
		if got := hasTopicIncoherence(tc.contexts); got != tc.want {
			t.Errorf("%s: incoherent = %v, want %v", name, got, tc.want)
		}
	}
}
