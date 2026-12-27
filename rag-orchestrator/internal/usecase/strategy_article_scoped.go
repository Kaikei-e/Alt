package usecase

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"unicode"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/port"

	"github.com/google/uuid"
)

type articleScopedStrategy struct {
	docRepo              domain.RagDocumentRepository
	chunkRepo            domain.RagChunkRepository
	queryExpander        domain.QueryExpander
	encoder              domain.VectorEncoder
	ranker               port.VersionChunkRanker
	vectorRankingEnabled bool
	dates                domain.PublicationDates
	logger               *slog.Logger
}

// ArticleScopedOption configures the article-scoped strategy.
type ArticleScopedOption func(*articleScopedStrategy)

// WithArticlePublicationDates sets the source of the date the article's
// contexts carry.
func WithArticlePublicationDates(d domain.PublicationDates) ArticleScopedOption {
	return func(s *articleScopedStrategy) {
		s.dates = d
	}
}

// NewArticleScopedStrategy creates a strategy that retrieves all chunks for a specific article.
// queryExpander is optional; when provided, non-English follow-up queries are translated
// to English before BM25 reranking so cross-language matching works correctly.
func NewArticleScopedStrategy(
	docRepo domain.RagDocumentRepository,
	chunkRepo domain.RagChunkRepository,
	logger *slog.Logger,
	queryExpander ...domain.QueryExpander,
) RetrievalStrategy {
	var qe domain.QueryExpander
	if len(queryExpander) > 0 {
		qe = queryExpander[0]
	}
	return &articleScopedStrategy{
		docRepo:       docRepo,
		chunkRepo:     chunkRepo,
		queryExpander: qe,
		logger:        logger,
	}
}

// NewArticleScopedStrategyWithRanker creates an article-scoped strategy that ranks
// every turn's chunks by multilingual embedding similarity against the question,
// falling back to GetChunksByVersionID + BM25 only on runtime embedder/ranker failure.
func NewArticleScopedStrategyWithRanker(
	docRepo domain.RagDocumentRepository,
	chunkRepo domain.RagChunkRepository,
	logger *slog.Logger,
	queryExpander domain.QueryExpander,
	encoder domain.VectorEncoder,
	ranker port.VersionChunkRanker,
	opts ...ArticleScopedOption,
) RetrievalStrategy {
	if encoder == nil {
		panic("NewArticleScopedStrategyWithRanker: encoder must not be nil")
	}
	if ranker == nil {
		panic("NewArticleScopedStrategyWithRanker: ranker must not be nil")
	}
	s := &articleScopedStrategy{
		docRepo:              docRepo,
		chunkRepo:            chunkRepo,
		queryExpander:        queryExpander,
		encoder:              encoder,
		ranker:               ranker,
		vectorRankingEnabled: true,
		logger:               logger,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *articleScopedStrategy) Name() string { return "article_scoped" }

func (s *articleScopedStrategy) Retrieve(ctx context.Context, input RetrieveContextInput, intent QueryIntent) (*RetrieveContextOutput, error) {
	if strings.TrimSpace(input.UserID) == "" {
		return nil, ErrEmptyUserID
	}
	userUUID, err := uuid.Parse(strings.TrimSpace(input.UserID))
	if err != nil {
		return nil, ErrInvalidUserID
	}

	doc, err := s.docRepo.GetByArticleID(ctx, intent.ArticleID)
	if err != nil {
		return nil, fmt.Errorf("get document by article ID %s: %w", intent.ArticleID, err)
	}
	if doc == nil || doc.CurrentVersionID == nil {
		return nil, ErrArticleNotIndexed
	}
	if doc.UserID == nil || *doc.UserID != userUUID {
		return nil, ErrArticleNotIndexed
	}

	version, err := s.docRepo.GetVersionByID(ctx, *doc.CurrentVersionID)
	if err != nil {
		return nil, fmt.Errorf("get version %s: %w", doc.CurrentVersionID.String(), err)
	}
	if version == nil {
		return nil, ErrArticleNotIndexed
	}

	publishedAt := datelineOf(
		lookUpPublicationDates(ctx, s.dates, []string{intent.ArticleID}, s.logger), intent.ArticleID)

	rankTexts := articleRankingTexts(input, intent)
	fallbackFromVector := false
	if s.vectorRankingEnabled {
		if s.encoder == nil || s.ranker == nil {
			panic("articleScopedStrategy: vector ranking enabled without encoder or ranker")
		}
		if contexts, ok := s.rankChunksByVector(ctx, *doc.CurrentVersionID, version, intent.ArticleID, publishedAt, rankTexts); ok {
			s.logger.Info("article_scoped_retrieval",
				slog.String("article_id", intent.ArticleID),
				slog.Int("chunks", len(contexts)),
				slog.String("version_id", doc.CurrentVersionID.String()),
				slog.String("ranking", "vector"),
				slog.Int("ranking_texts", len(rankTexts)))
			return &RetrieveContextOutput{Contexts: contexts}, nil
		}
		fallbackFromVector = true
	}

	chunks, err := s.chunkRepo.GetChunksByVersionID(ctx, *doc.CurrentVersionID)
	if err != nil {
		return nil, fmt.Errorf("get chunks for version %s: %w", doc.CurrentVersionID.String(), err)
	}
	if len(chunks) == 0 {
		return nil, ErrArticleNotIndexed
	}

	s.logger.Info("article_scoped_retrieval",
		slog.String("article_id", intent.ArticleID),
		slog.Int("chunks", len(chunks)),
		slog.String("version_id", doc.CurrentVersionID.String()))

	contexts := make([]ContextItem, len(chunks))
	for i, chunk := range chunks {
		contexts[i] = ContextItem{
			ChunkID:      chunk.ID,
			ChunkOrdinal: chunk.Ordinal,
			ChunkText:    chunk.Content,
			URL:          version.URL,
			Title:        version.Title,
			PublishedAt:  publishedAt,
			// A uniform placeholder, not a measurement: the caller already
			// chose this article, so nothing ranked these chunks. ScoreKind
			// says so rather than letting 1.0 pass for a relevance score.
			Score:           1.0,
			ScoreKind:       domain.ScoreKindUnknown,
			ArticleID:       intent.ArticleID,
			DocumentVersion: version.VersionNumber,
		}
	}

	// Run BM25 when falling back from vector ranking (including turn 1) or on
	// follow-up turns in the legacy non-vector path.
	bm25Query := intent.UserQuestion
	if fallbackFromVector && len(rankTexts) > 0 {
		bm25Query = strings.Join(rankTexts, "\n")
	}
	if (fallbackFromVector || len(input.ConversationHistory) > 0) && bm25Query != "" {
		rerankQuery := s.translateQueryForBM25(ctx, bm25Query, input.ConversationHistory)
		scored := bm25RerankContexts(contexts, rerankQuery)
		if scored {
			// Now these really are lexical scores, so they must not be read as
			// cross-encoder ones by the calibrated gates.
			for i := range contexts {
				contexts[i].ScoreKind = domain.ScoreKindBM25
			}
		}
		s.logger.Info("article_scoped_reranked",
			slog.String("article_id", intent.ArticleID),
			slog.String("query_preview", queryLogPreview(bm25Query)),
			slog.String("rerank_query", rerankQuery),
			slog.Bool("bm25_scored", scored),
			slog.Int("chunks", len(contexts)))
	}

	return &RetrieveContextOutput{Contexts: contexts}, nil
}

// articleRankingTexts returns the distinct texts used to rank an article's
// chunks: the user's verbatim question and, when distinct and not an article
// envelope, the planner's resolved query. The raw "Regarding the article: <title>"
// envelope is never embedded: its title is equally similar to every chunk and
// drowns the question.
func articleRankingTexts(input RetrieveContextInput, intent QueryIntent) []string {
	question := strings.TrimSpace(intent.UserQuestion)
	resolved := strings.TrimSpace(input.Query)
	if resolved == "" || resolved == question || ParseQueryIntent(resolved).IntentType == IntentArticleScoped {
		if question == "" {
			return nil
		}
		return []string{question}
	}
	if question == "" {
		return []string{resolved}
	}
	return []string{question, resolved}
}

func (s *articleScopedStrategy) rankChunksByVector(
	ctx context.Context,
	versionID uuid.UUID,
	version *domain.RagDocumentVersion,
	articleID string,
	publishedAt string,
	texts []string,
) ([]ContextItem, bool) {
	if len(texts) == 0 {
		s.logger.Warn("article_scoped_vector_ranking_fallback",
			slog.String("article_id", articleID),
			slog.String("version_id", versionID.String()),
			slog.String("reason", "empty_query"))
		return nil, false
	}

	vectors, err := s.encoder.Encode(ctx, texts)
	if err != nil {
		s.logger.Warn("article_scoped_vector_ranking_fallback",
			slog.String("article_id", articleID),
			slog.String("version_id", versionID.String()),
			slog.String("reason", "embedder_failed"),
			slog.String("error", err.Error()))
		return nil, false
	}
	if len(vectors) != len(texts) {
		s.logger.Warn("article_scoped_vector_ranking_fallback",
			slog.String("article_id", articleID),
			slog.String("version_id", versionID.String()),
			slog.String("reason", "embedder_returned_empty"))
		return nil, false
	}
	for _, vec := range vectors {
		if len(vec) == 0 {
			s.logger.Warn("article_scoped_vector_ranking_fallback",
				slog.String("article_id", articleID),
				slog.String("version_id", versionID.String()),
				slog.String("reason", "embedder_returned_empty"))
			return nil, false
		}
	}

	var merged []port.RankedVersionChunk
	var byID map[uuid.UUID]int
	for i, vec := range vectors {
		ranked, err := s.ranker.RankChunksByVersion(ctx, versionID, vec)
		if err != nil {
			s.logger.Warn("article_scoped_vector_ranking_fallback",
				slog.String("article_id", articleID),
				slog.String("version_id", versionID.String()),
				slog.String("reason", "ranker_failed"),
				slog.String("error", err.Error()))
			return nil, false
		}
		if len(ranked) == 0 {
			s.logger.Warn("article_scoped_vector_ranking_fallback",
				slog.String("article_id", articleID),
				slog.String("version_id", versionID.String()),
				slog.String("reason", "ranker_returned_empty"))
			return nil, false
		}
		if i == 0 {
			merged = make([]port.RankedVersionChunk, len(ranked))
			copy(merged, ranked)
			if len(vectors) > 1 {
				byID = make(map[uuid.UUID]int, len(ranked))
				for idx, rc := range merged {
					byID[rc.Chunk.ID] = idx
				}
			}
			continue
		}
		for _, rc := range ranked {
			if idx, ok := byID[rc.Chunk.ID]; ok {
				if rc.Score > merged[idx].Score {
					merged[idx].Score = rc.Score
				}
			} else {
				byID[rc.Chunk.ID] = len(merged)
				merged = append(merged, rc)
			}
		}
	}

	sort.Slice(merged, func(i, j int) bool {
		if merged[i].Score != merged[j].Score {
			return merged[i].Score > merged[j].Score
		}
		return merged[i].Chunk.Ordinal < merged[j].Chunk.Ordinal
	})

	contexts := make([]ContextItem, len(merged))
	for i, rc := range merged {
		contexts[i] = ContextItem{
			ChunkID:         rc.Chunk.ID,
			ChunkOrdinal:    rc.Chunk.Ordinal,
			ChunkText:       rc.Chunk.Content,
			URL:             version.URL,
			Title:           version.Title,
			PublishedAt:     publishedAt,
			Score:           rc.Score,
			ScoreKind:       domain.ScoreKindVector,
			ArticleID:       articleID,
			DocumentVersion: version.VersionNumber,
		}
	}
	return contexts, true
}

// translateQueryForBM25 converts a non-English query to English for BM25 matching
// against English article chunks. Uses QueryExpander with conversation history
// to produce an English standalone query.
func (s *articleScopedStrategy) translateQueryForBM25(ctx context.Context, query string, history []domain.Message) string {
	// If query is already primarily English, use as-is
	if isPrimarilyEnglish(query) {
		return query
	}

	// No expander available — use raw query
	if s.queryExpander == nil {
		return query
	}

	// Use ExpandQueryWithHistory: resolves coreferences + translates to English
	// japaneseCount=0, englishCount=1 → single English translation
	expanded, err := s.queryExpander.ExpandQueryWithHistory(ctx, query, history, 0, 1)
	if err != nil {
		s.logger.Warn("article_scoped_query_translation_failed",
			slog.String("query_preview", queryLogPreview(query)),
			slog.String("error", err.Error()))
		return query // fallback to original
	}

	if len(expanded) == 0 {
		return query
	}

	// Combine original + translated for broader BM25 coverage
	return query + " " + strings.Join(expanded, " ")
}

// isPrimarilyEnglish returns true if the text is predominantly ASCII/Latin.
func isPrimarilyEnglish(text string) bool {
	var asciiLetters, cjkChars int
	for _, r := range text {
		if unicode.IsLetter(r) {
			if r < 0x3000 {
				asciiLetters++
			} else {
				cjkChars++
			}
		}
	}
	total := asciiLetters + cjkChars
	if total == 0 {
		return true
	}
	return float64(asciiLetters)/float64(total) > 0.7
}

// bm25RerankContexts scores and sorts contexts by BM25 relevance to the query.
// This is a lightweight in-memory BM25 implementation that avoids external
// service calls (no embedder latency). Suitable for reranking within a single
// article's chunks (typically < 100 chunks).
//
// Returns whether the scores it left behind are real BM25 values. False means
// the chunks kept their uniform placeholder — no term matched, or the query
// tokenized to nothing — and the caller must not relabel their score space.
func bm25RerankContexts(contexts []ContextItem, query string) bool {
	terms := tokenize(query)
	if len(terms) == 0 {
		return false
	}

	n := len(contexts)
	// Calculate document frequency for each term
	df := make(map[string]int, len(terms))
	for _, term := range terms {
		for _, ctx := range contexts {
			if strings.Contains(strings.ToLower(ctx.ChunkText), term) {
				df[term]++
			}
		}
	}

	// BM25 parameters
	const k1 = 1.2
	const b = 0.75

	// Average document length
	var totalLen float64
	for _, ctx := range contexts {
		totalLen += float64(len(ctx.ChunkText))
	}
	avgDL := totalLen / float64(n)

	// Score each context
	for i := range contexts {
		docLen := float64(len(contexts[i].ChunkText))
		var score float64
		lowerText := strings.ToLower(contexts[i].ChunkText)

		for _, term := range terms {
			docFreq := df[term]
			if docFreq == 0 {
				continue
			}
			// Term frequency in this document
			tf := float64(strings.Count(lowerText, term))
			// IDF: log((N - df + 0.5) / (df + 0.5) + 1)
			idf := math.Log((float64(n)-float64(docFreq)+0.5)/(float64(docFreq)+0.5) + 1.0)
			// BM25 TF normalization
			tfNorm := (tf * (k1 + 1)) / (tf + k1*(1-b+b*docLen/avgDL))
			score += idf * tfNorm
		}
		contexts[i].Score = float32(score)
	}

	// If no term matched at all, restore original scores
	var maxScore float32
	for _, ctx := range contexts {
		if ctx.Score > maxScore {
			maxScore = ctx.Score
		}
	}
	if maxScore == 0 {
		for i := range contexts {
			contexts[i].Score = 1.0
		}
		return false
	}

	sort.Slice(contexts, func(i, j int) bool {
		return contexts[i].Score > contexts[j].Score
	})

	// Normalize scores to 0..1 range so quality gate thresholds work correctly.
	for i := range contexts {
		contexts[i].Score /= maxScore
	}
	return true
}

// tokenize splits text into lowercase terms for BM25 scoring.
// Handles both ASCII word boundaries and CJK character-level tokens.
func tokenize(text string) []string {
	lower := strings.ToLower(text)
	seen := make(map[string]bool)
	var terms []string

	// Extract ASCII words
	var word strings.Builder
	for _, r := range lower {
		if unicode.IsLetter(r) && r < 0x3000 { // ASCII/Latin letters
			word.WriteRune(r)
		} else {
			if word.Len() > 1 {
				w := word.String()
				if !seen[w] {
					terms = append(terms, w)
					seen[w] = true
				}
			}
			word.Reset()
			// CJK characters: each character is a token
			if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
				s := string(r)
				if !seen[s] {
					terms = append(terms, s)
					seen[s] = true
				}
			}
		}
	}
	if word.Len() > 1 {
		w := word.String()
		if !seen[w] {
			terms = append(terms, w)
		}
	}
	return terms
}

// selectStrategy returns the strategy for the given intent type.
func (u *answerWithRAGUsecase) selectStrategy(intentType IntentType) RetrievalStrategy {
	if s, ok := u.strategies[intentType]; ok {
		return s
	}
	return u.generalStrategy
}
