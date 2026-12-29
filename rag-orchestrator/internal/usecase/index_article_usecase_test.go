package usecase_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/usecase"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// --- Mocks ---

type MockRagDocumentRepository struct {
	mock.Mock
}

func (m *MockRagDocumentRepository) GetByArticleID(ctx context.Context, articleID string) (*domain.RagDocument, error) {
	args := m.Called(ctx, articleID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.RagDocument), args.Error(1)
}

func (m *MockRagDocumentRepository) LockOrCreateDocument(ctx context.Context, doc *domain.RagDocument) (*domain.RagDocument, error) {
	args := m.Called(ctx, doc)
	return args.Get(0).(*domain.RagDocument), args.Error(1)
}

func (m *MockRagDocumentRepository) SetTextSavedAt(ctx context.Context, versionID uuid.UUID, savedAt time.Time) error {
	args := m.Called(ctx, versionID, savedAt)
	return args.Error(0)
}

func (m *MockRagDocumentRepository) UpdateCurrentVersion(ctx context.Context, docID uuid.UUID, versionID uuid.UUID) error {
	args := m.Called(ctx, docID, versionID)
	return args.Error(0)
}

func (m *MockRagDocumentRepository) GetLatestVersion(ctx context.Context, docID uuid.UUID) (*domain.RagDocumentVersion, error) {
	args := m.Called(ctx, docID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.RagDocumentVersion), args.Error(1)
}

func (m *MockRagDocumentRepository) GetVersionByID(ctx context.Context, versionID uuid.UUID) (*domain.RagDocumentVersion, error) {
	args := m.Called(ctx, versionID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*domain.RagDocumentVersion), args.Error(1)
}

func (m *MockRagDocumentRepository) CreateVersion(ctx context.Context, version *domain.RagDocumentVersion) error {
	args := m.Called(ctx, version)
	return args.Error(0)
}

func (m *MockRagDocumentRepository) SetDocumentOwner(ctx context.Context, docID uuid.UUID, userID uuid.UUID) error {
	args := m.Called(ctx, docID, userID)
	return args.Error(0)
}

func (m *MockRagDocumentRepository) BackfillOwnerIfNull(ctx context.Context, articleID string, userID uuid.UUID) (bool, bool, error) {
	args := m.Called(ctx, articleID, userID)
	return args.Bool(0), args.Bool(1), args.Error(2)
}

func (m *MockRagDocumentRepository) DeleteObsoleteVersions(ctx context.Context, docID uuid.UUID, keepVersionID uuid.UUID) error {
	args := m.Called(ctx, docID, keepVersionID)
	return args.Error(0)
}

type MockRagChunkRepository struct {
	mock.Mock
}

func (m *MockRagChunkRepository) BulkInsertChunks(ctx context.Context, chunks []domain.RagChunk) error {
	args := m.Called(ctx, chunks)
	return args.Error(0)
}

func (m *MockRagChunkRepository) GetChunksByVersionID(ctx context.Context, versionID uuid.UUID) ([]domain.RagChunk, error) {
	args := m.Called(ctx, versionID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]domain.RagChunk), args.Error(1)
}

func (m *MockRagChunkRepository) InsertEvents(ctx context.Context, events []domain.RagChunkEvent) error {
	args := m.Called(ctx, events)
	return args.Error(0)
}

func (m *MockRagChunkRepository) Search(ctx context.Context, queryVector []float32, limit int, userID uuid.UUID) ([]domain.SearchResult, error) {
	args := m.Called(ctx, queryVector, limit, userID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]domain.SearchResult), args.Error(1)
}

func (m *MockRagChunkRepository) SearchWithinArticles(ctx context.Context, queryVector []float32, articleIDs []string, limit int, userID uuid.UUID, openedArticleID string) ([]domain.SearchResult, error) {
	args := m.Called(ctx, queryVector, articleIDs, limit, userID, openedArticleID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]domain.SearchResult), args.Error(1)
}

type MockTransactionManager struct {
	mock.Mock
	// callOrder, when non-nil, records a "tx_begin" marker the instant
	// RunInTx starts (before fn runs), so tests can assert ordering against
	// other recorded calls (e.g. the encoder) without a real DB transaction.
	callOrder *[]string
}

func (m *MockTransactionManager) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if m.callOrder != nil {
		*m.callOrder = append(*m.callOrder, "tx_begin")
	}
	// Directly execute the function
	return fn(ctx)
}

type MockDroppedTextRecorder struct {
	mock.Mock
}

func (m *MockDroppedTextRecorder) RecordDroppedText(ctx context.Context, articleID, reason string, savedAt *time.Time, heldAt time.Time) {
	m.Called(ctx, articleID, reason, savedAt, heldAt)
}

// --- Tests ---

func TestIndexArticle_Upsert_Idempotency(t *testing.T) {
	// Setup
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)

	// Real Domain policies for logic logic
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "article-123"
	title := "Test Title"
	body := "Test Body"
	testUserID := uuid.New().String()
	testUUID := uuid.MustParse(testUserID)

	sourceHash := hasher.Compute(title, body)
	docID := uuid.New()
	verID := uuid.New()

	// Mocks expectation
	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(&domain.RagDocument{
		ID:               docID,
		ArticleID:        articleID,
		UserID:           &testUUID,
		CurrentVersionID: &verID,
	}, nil)

	mockDocRepo.On("GetLatestVersion", ctx, docID).Return(&domain.RagDocumentVersion{
		ID:             verID,
		DocumentID:     docID,
		SourceHash:     sourceHash, // Same hash
		Title:          title,
		ChunkerVersion: string(chunker.Version()), // Same chunker version
	}, nil)

	// Execute
	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, nil)

	// Assert
	require.NoError(t, err)
	mockDocRepo.AssertExpectations(t)
	mockChunkRepo.AssertExpectations(t) // Should not be called
}

func TestIndexArticle_Upsert_NewArticle(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "new-article"
	title := "New Title"
	body := "Paragraph 1.\n\nParagraph 2."
	testUserID := uuid.New().String()
	testUUID := uuid.MustParse(testUserID)

	// Expectations
	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(nil, nil) // Not found

	// Lock or create document
	mockDocRepo.On("LockOrCreateDocument", ctx, mock.MatchedBy(func(d *domain.RagDocument) bool {
		return d.ArticleID == articleID && d.UserID != nil && *d.UserID == testUUID
	})).Return(&domain.RagDocument{ID: uuid.New(), UserID: &testUUID}, nil)

	// Create Version
	mockDocRepo.On("CreateVersion", ctx, mock.MatchedBy(func(v *domain.RagDocumentVersion) bool {
		return v.VersionNumber == 1
	})).Return(nil)

	// Insert Chunks
	// Note: Short paragraphs (< 80 chars) are merged by Chunker v8
	mockChunkRepo.On("BulkInsertChunks", ctx, mock.MatchedBy(func(chunks []domain.RagChunk) bool {
		return len(chunks) == 1 // Merged into 1 chunk due to MinChunkLength
	})).Return(nil)

	// Insert Events
	mockChunkRepo.On("InsertEvents", ctx, mock.MatchedBy(func(events []domain.RagChunkEvent) bool {
		return len(events) == 1 && events[0].EventType == "added"
	})).Return(nil)

	// Update Current Version
	mockDocRepo.On("UpdateCurrentVersion", ctx, mock.Anything, mock.Anything).Return(nil)

	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, nil)
	require.NoError(t, err)
	mockDocRepo.AssertExpectations(t)
	mockChunkRepo.AssertExpectations(t)
}

func TestIndexArticle_Upsert_ReindexOnChunkerVersionChange(t *testing.T) {
	// When SourceHash/Title/URL match but ChunkerVersion is an older
	// generation, the article must be re-indexed with the current chunker.
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "reindex-article"
	title := "Reindex Title"
	body := "Body text for reindex."
	testUserID := uuid.New().String()
	testUUID := uuid.MustParse(testUserID)

	sourceHash := hasher.Compute(title, body)
	docID := uuid.New()
	verID := uuid.New()

	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(&domain.RagDocument{
		ID:               docID,
		ArticleID:        articleID,
		UserID:           &testUUID,
		CurrentVersionID: &verID,
	}, nil)
	mockDocRepo.On("LockOrCreateDocument", ctx, mock.Anything).Return(&domain.RagDocument{ID: docID, UserID: &testUUID, CurrentVersionID: &verID}, nil)

	// Latest version has same hash but an older chunker version
	mockDocRepo.On("GetLatestVersion", ctx, docID).Return(&domain.RagDocumentVersion{
		ID:             verID,
		DocumentID:     docID,
		VersionNumber:  1,
		SourceHash:     sourceHash, // Same content hash
		Title:          title,
		ChunkerVersion: string(domain.ChunkerVersionV9), // OLD version
	}, nil)

	// Because chunker version differs, re-indexing should happen:
	mockChunkRepo.On("GetChunksByVersionID", ctx, verID).Return([]domain.RagChunk{
		{Ordinal: 0, Content: "Body text for reindex.", ID: uuid.New()},
	}, nil)
	mockDocRepo.On("CreateVersion", ctx, mock.MatchedBy(func(v *domain.RagDocumentVersion) bool {
		return v.VersionNumber == 2 && v.ChunkerVersion == string(chunker.Version())
	})).Return(nil)
	mockChunkRepo.On("BulkInsertChunks", ctx, mock.Anything).Return(nil)
	mockChunkRepo.On("InsertEvents", ctx, mock.Anything).Return(nil)
	mockDocRepo.On("UpdateCurrentVersion", ctx, docID, mock.Anything).Return(nil)
	mockDocRepo.On("DeleteObsoleteVersions", ctx, docID, mock.Anything).Return(nil)

	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, nil)
	require.NoError(t, err)

	// Verify that CreateVersion was called (i.e., not skipped by idempotency)
	mockDocRepo.AssertCalled(t, "CreateVersion", ctx, mock.Anything)
	mockChunkRepo.AssertCalled(t, "BulkInsertChunks", ctx, mock.Anything)
	mockDocRepo.AssertCalled(t, "DeleteObsoleteVersions", ctx, docID, mock.Anything)
}

func TestIndexArticle_Upsert_HTMLBodyProducesCleanChunks(t *testing.T) {
	// When body contains HTML, chunks should have stripped text (via sanitizer in chunker V9).
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "html-article"
	title := "HTML Article"
	body := `<div><p>記事の本文テキストです。十分な長さを持つ文章で、HTMLタグが除去されていることを確認します。</p>` +
		`<script>alert('xss')</script>` +
		`<p>2番目の段落の本文です。こちらも十分な長さを持っています。チャンク分割の確認用テキストです。</p></div>`
	testUserID := uuid.New().String()
	testUUID := uuid.MustParse(testUserID)

	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(nil, nil)
	mockDocRepo.On("LockOrCreateDocument", ctx, mock.MatchedBy(func(d *domain.RagDocument) bool {
		return d.ArticleID == articleID && d.UserID != nil && *d.UserID == testUUID
	})).Return(&domain.RagDocument{ID: uuid.New(), UserID: &testUUID}, nil)
	mockDocRepo.On("CreateVersion", ctx, mock.Anything).Return(nil)

	// Capture the chunks to verify they are HTML-free
	var capturedChunks []domain.RagChunk
	mockChunkRepo.On("BulkInsertChunks", ctx, mock.MatchedBy(func(chunks []domain.RagChunk) bool {
		capturedChunks = chunks
		return true
	})).Return(nil)
	mockChunkRepo.On("InsertEvents", ctx, mock.Anything).Return(nil)
	mockDocRepo.On("UpdateCurrentVersion", ctx, mock.Anything, mock.Anything).Return(nil)

	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, nil)
	require.NoError(t, err)

	// All chunks must be HTML-free
	for _, chunk := range capturedChunks {
		assert.NotContains(t, chunk.Content, "<div>")
		assert.NotContains(t, chunk.Content, "<p>")
		assert.NotContains(t, chunk.Content, "<script>")
		assert.NotContains(t, chunk.Content, "alert")
		assert.Contains(t, chunk.Content, "記事の本文テキスト")
	}
}

func TestIndexArticle_Upsert_Update(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "update-article"
	title := "Update Title"
	// Old body: single merged chunk (short paragraphs merged)
	// New body: different content -> triggers update
	// Note: Chunker v8 merges short paragraphs (< 80 chars)
	body := "Start.\n\nMiddle.\n\nEnd."
	testUserID := uuid.New().String()
	testUUID := uuid.MustParse(testUserID)

	docID := uuid.New()
	verID := uuid.New()

	// Expectations
	// 1. Get Doc -> Found
	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(&domain.RagDocument{
		ID:               docID,
		ArticleID:        articleID,
		UserID:           &testUUID,
		CurrentVersionID: &verID,
	}, nil)
	mockDocRepo.On("LockOrCreateDocument", ctx, mock.Anything).Return(&domain.RagDocument{ID: docID, UserID: &testUUID, CurrentVersionID: &verID}, nil)

	// 2. Get Latest Version
	mockDocRepo.On("GetLatestVersion", ctx, docID).Return(&domain.RagDocumentVersion{
		ID:            verID,
		VersionNumber: 1,
		SourceHash:    "old-hash",
	}, nil)

	// 3. Get Old Chunks (for Diff)
	// Old: single merged chunk
	mockChunkRepo.On("GetChunksByVersionID", ctx, verID).Return([]domain.RagChunk{
		{Ordinal: 0, Content: "Start.\n\nEnd.", ID: uuid.New()},
	}, nil)

	// 4. Create Version (v2)
	mockDocRepo.On("CreateVersion", ctx, mock.MatchedBy(func(v *domain.RagDocumentVersion) bool {
		return v.VersionNumber == 2
	})).Return(nil)

	// 5. Insert New Chunks (1 merged chunk)
	mockChunkRepo.On("BulkInsertChunks", ctx, mock.MatchedBy(func(chunks []domain.RagChunk) bool {
		return len(chunks) == 1 // Merged into 1 chunk due to MinChunkLength
	})).Return(nil)

	// 6. Insert Events
	// New content differs from old -> 1 "updated" event
	mockChunkRepo.On("InsertEvents", ctx, mock.MatchedBy(func(events []domain.RagChunkEvent) bool {
		return len(events) == 1
	})).Return(nil)

	// 7. Update Current Version
	mockDocRepo.On("UpdateCurrentVersion", ctx, docID, mock.Anything).Return(nil)
	mockDocRepo.On("DeleteObsoleteVersions", ctx, docID, mock.Anything).Return(nil)

	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, new(time.Now()))
	require.NoError(t, err)
	mockDocRepo.AssertExpectations(t)
	mockChunkRepo.AssertExpectations(t)
}

// TestIndexArticle_Upsert_EncodeHappensBeforeTransactionBegins guards against
// regressing to holding a DB transaction open across the embedder network
// call (SQLSTATE 25P03 idle-in-transaction timeouts on the largest
// articles). Encode must complete before the write transaction begins.
func TestIndexArticle_Upsert_EncodeHappensBeforeTransactionBegins(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockEncoder := new(MockVectorEncoder)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	var order []string
	mockTxManager := &MockTransactionManager{callOrder: &order}

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, mockEncoder, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "encode-order-article"
	title := "Encode Order Title"
	body := "Paragraph 1.\n\nParagraph 2."
	testUserID := uuid.New().String()
	testUUID := uuid.MustParse(testUserID)

	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(nil, nil)
	mockDocRepo.On("LockOrCreateDocument", ctx, mock.MatchedBy(func(d *domain.RagDocument) bool {
		return d.ArticleID == articleID && d.UserID != nil && *d.UserID == testUUID
	})).Return(&domain.RagDocument{ID: uuid.New(), UserID: &testUUID}, nil)
	mockDocRepo.On("CreateVersion", ctx, mock.Anything).Return(nil)
	mockChunkRepo.On("BulkInsertChunks", ctx, mock.Anything).Return(nil)
	mockChunkRepo.On("InsertEvents", ctx, mock.Anything).Return(nil)
	mockDocRepo.On("UpdateCurrentVersion", ctx, mock.Anything, mock.Anything).Return(nil)

	mockEncoder.On("Encode", ctx, mock.Anything).Run(func(args mock.Arguments) {
		order = append(order, "encode")
	}).Return([][]float32{embeddingOfWidth(domain.EmbeddingDimension)}, nil)

	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, nil)
	require.NoError(t, err)

	assert.Equal(t, []string{"encode", "tx_begin"}, order,
		"Encode must run before the write transaction begins")
}

// TestIndexArticle_Upsert_EmbedderVersionChangeForcesReindex covers the model
// swap: content, url, title and chunker are all unchanged, only the embedder
// behind the URL is a different model. The stored vectors belong to a vector
// space that no longer exists, so the article must be re-embedded — the
// embedding-side analogue of the chunker re-index trigger. Without it a
// model swap leaves every row stranded on its old (or cleared) embedding and
// silently drops out of vector search.
func TestIndexArticle_Upsert_EmbedderVersionChangeForcesReindex(t *testing.T) {
	cases := []struct {
		name          string
		storedVersion string
		wantReindex   bool
	}{
		{name: "previous model", storedVersion: "embeddinggemma", wantReindex: true},
		// rag_document_versions.embedder_version is NOT NULL, so "unrecorded"
		// reads back as the empty string.
		{name: "unrecorded", storedVersion: "", wantReindex: true},
		{name: "current model", storedVersion: "mock-v1", wantReindex: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockDocRepo := new(MockRagDocumentRepository)
			mockChunkRepo := new(MockRagChunkRepository)
			mockTxManager := new(MockTransactionManager)
			mockEncoder := new(MockVectorEncoder) // Version() reports "mock-v1"
			hasher := domain.NewSourceHashPolicy()
			chunker := domain.NewChunker()

			uc := usecase.NewIndexArticleUsecase(
				mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, mockEncoder, new(MockDroppedTextRecorder),
			)

			ctx := context.Background()
			articleID := "embedder-version-article"
			title := "Embedder Version Title"
			body := "Body content long enough to survive the chunker's minimum length rule."
			docID := uuid.New()
			verID := uuid.New()
			testUserID := uuid.New().String()
			testUUID := uuid.MustParse(testUserID)

			mockDocRepo.On("GetByArticleID", ctx, articleID).Return(&domain.RagDocument{
				ID:               docID,
				ArticleID:        articleID,
				UserID:           &testUUID,
				CurrentVersionID: &verID,
			}, nil)
			mockDocRepo.On("LockOrCreateDocument", ctx, mock.Anything).Return(&domain.RagDocument{ID: docID, UserID: &testUUID, CurrentVersionID: &verID}, nil).Maybe()
			// Everything except the embedder version already matches.
			mockDocRepo.On("GetLatestVersion", ctx, docID).Return(&domain.RagDocumentVersion{
				ID:              verID,
				DocumentID:      docID,
				VersionNumber:   1,
				SourceHash:      hasher.Compute(title, body),
				Title:           title,
				ChunkerVersion:  string(chunker.Version()),
				EmbedderVersion: tc.storedVersion,
			}, nil)

			mockEncoder.On("Encode", ctx, mock.Anything).
				Return([][]float32{embeddingOfWidth(domain.EmbeddingDimension)}, nil).Maybe()
			mockChunkRepo.On("GetChunksByVersionID", ctx, verID).Return([]domain.RagChunk{}, nil).Maybe()
			mockDocRepo.On("CreateVersion", ctx, mock.Anything).Return(nil).Maybe()
			mockChunkRepo.On("BulkInsertChunks", ctx, mock.Anything).Return(nil).Maybe()
			mockChunkRepo.On("InsertEvents", ctx, mock.Anything).Return(nil).Maybe()
			mockDocRepo.On("UpdateCurrentVersion", ctx, docID, mock.Anything).Return(nil).Maybe()
			mockDocRepo.On("DeleteObsoleteVersions", ctx, docID, mock.Anything).Return(nil).Maybe()

			_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, nil)
			require.NoError(t, err)

			if tc.wantReindex {
				mockEncoder.AssertCalled(t, "Encode", ctx, mock.Anything)
				mockDocRepo.AssertCalled(t, "CreateVersion", ctx, mock.MatchedBy(func(v *domain.RagDocumentVersion) bool {
					return v.EmbedderVersion == "mock-v1"
				}))
				mockChunkRepo.AssertCalled(t, "BulkInsertChunks", ctx, mock.Anything)
				mockDocRepo.AssertCalled(t, "DeleteObsoleteVersions", ctx, docID, mock.Anything)
			} else {
				mockEncoder.AssertNotCalled(t, "Encode", mock.Anything, mock.Anything)
				mockDocRepo.AssertNotCalled(t, "CreateVersion", mock.Anything, mock.Anything)
				mockChunkRepo.AssertNotCalled(t, "BulkInsertChunks", mock.Anything, mock.Anything)
				mockDocRepo.AssertNotCalled(t, "DeleteObsoleteVersions", mock.Anything, mock.Anything, mock.Anything)
			}
		})
	}
}

// embeddingOfWidth builds a vector of the given width for encoder mocks.
func embeddingOfWidth(width int) []float32 {
	v := make([]float32, width)
	for i := range v {
		v[i] = 0.1
	}
	return v
}

// TestIndexArticle_Upsert_RejectsWrongEmbeddingWidth pins the write path
// against a wrong-model / wrong-endpoint embedder. Without the width check the
// failure surfaces either as a raw pgvector "expected 1024 dimensions" error
// from inside the write transaction, or — when the wrong model happens to
// share the width — not at all, silently poisoning the vector space
// (ADR-000943: an embedder substitution must be the same model).
func TestIndexArticle_Upsert_RejectsWrongEmbeddingWidth(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockEncoder := new(MockVectorEncoder)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	var order []string
	mockTxManager := &MockTransactionManager{callOrder: &order}

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, mockEncoder, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "wrong-width-article"
	title := "Wrong Width Title"
	body := "Paragraph 1.\n\nParagraph 2."
	testUserID := uuid.New().String()

	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(nil, nil)
	// A 768-wide vector is what the previous embeddinggemma deployment returned.
	mockEncoder.On("Encode", ctx, mock.Anything).Return([][]float32{embeddingOfWidth(768)}, nil)

	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "embedding dimension mismatch")
	assert.Empty(t, order, "the write transaction must never begin on a dimension mismatch")

	mockDocRepo.AssertNotCalled(t, "LockOrCreateDocument", mock.Anything, mock.Anything)
	mockChunkRepo.AssertNotCalled(t, "BulkInsertChunks", mock.Anything, mock.Anything)
}

// TestIndexArticle_Upsert_EncodeErrorAttemptsNoWrites is the failure-mode
// regression: if the embedder call fails, no transaction may be opened and
// no repository write may be attempted (trivially true once the tx hasn't
// started yet).
func TestIndexArticle_Upsert_EncodeErrorAttemptsNoWrites(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockEncoder := new(MockVectorEncoder)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	var order []string
	mockTxManager := &MockTransactionManager{callOrder: &order}

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, mockEncoder, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "encode-error-article"
	title := "Encode Error Title"
	body := "Paragraph 1.\n\nParagraph 2."
	testUserID := uuid.New().String()

	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(nil, nil)
	mockEncoder.On("Encode", ctx, mock.Anything).Return(nil, errors.New("embedder unreachable"))

	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to encode chunks")
	assert.Empty(t, order, "the write transaction must never begin when embedding fails")

	mockDocRepo.AssertNotCalled(t, "LockOrCreateDocument", mock.Anything, mock.Anything)
	mockDocRepo.AssertNotCalled(t, "CreateVersion", mock.Anything, mock.Anything)
	mockDocRepo.AssertNotCalled(t, "UpdateCurrentVersion", mock.Anything, mock.Anything, mock.Anything)
	mockChunkRepo.AssertNotCalled(t, "BulkInsertChunks", mock.Anything, mock.Anything)
	mockChunkRepo.AssertNotCalled(t, "InsertEvents", mock.Anything, mock.Anything)
}

// TestIndexArticle_Upsert_ConcurrentUpsertReCheckedInsideTx simulates two
// concurrent Upsert calls racing on the same article: the pre-check
// (outside the tx) observes stale state and decides to proceed with
// chunking/embedding, but by the time the write transaction begins, a
// concurrent writer has already committed the exact same version. The
// re-check inside the tx must catch this and turn the write into a no-op,
// so idempotency holds under concurrent upserts even though the outer
// pre-check went stale.
func TestIndexArticle_Upsert_ConcurrentUpsertReCheckedInsideTx(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	ctx := context.Background()
	articleID := "concurrent-article"
	title := "Concurrent Title"
	body := "Concurrent body content for the re-check test."
	sourceHash := hasher.Compute(title, body)

	savedAt := time.Now()
	docID := uuid.New()
	verID := uuid.New()
	testUserID := uuid.New().String()
	testUUID := uuid.MustParse(testUserID)

	mockDocRepo.On("GetByArticleID", ctx, articleID).Return(&domain.RagDocument{
		ID:               docID,
		ArticleID:        articleID,
		UserID:           &testUUID,
		CurrentVersionID: &verID,
	}, nil)
	mockDocRepo.On("LockOrCreateDocument", ctx, mock.Anything).Return(&domain.RagDocument{ID: docID, UserID: &testUUID, CurrentVersionID: &verID}, nil)

	// Pre-check (1st call, outside the tx): stale version -> proceed.
	mockDocRepo.On("GetLatestVersion", ctx, docID).Return(&domain.RagDocumentVersion{
		ID:             verID,
		DocumentID:     docID,
		VersionNumber:  1,
		SourceHash:     "stale-hash",
		Title:          title,
		ChunkerVersion: string(chunker.Version()),
	}, nil).Once()

	// Re-check (2nd call, inside the tx): a concurrent writer already
	// committed this exact content -> must be treated as a no-op.
	mockDocRepo.On("GetLatestVersion", ctx, docID).Return(&domain.RagDocumentVersion{
		ID:             verID,
		DocumentID:     docID,
		VersionNumber:  2,
		CreatedAt:      savedAt,
		SourceHash:     sourceHash,
		Title:          title,
		URL:            "",
		ChunkerVersion: string(chunker.Version()),
	}, nil)

	_, err := uc.Upsert(ctx, articleID, testUserID, title, "", body, &savedAt)
	require.NoError(t, err)

	mockDocRepo.AssertNotCalled(t, "CreateVersion", mock.Anything, mock.Anything)
	mockDocRepo.AssertNotCalled(t, "UpdateCurrentVersion", mock.Anything, mock.Anything, mock.Anything)
	mockChunkRepo.AssertNotCalled(t, "GetChunksByVersionID", mock.Anything, mock.Anything)
	mockChunkRepo.AssertNotCalled(t, "BulkInsertChunks", mock.Anything, mock.Anything)
	mockChunkRepo.AssertNotCalled(t, "InsertEvents", mock.Anything, mock.Anything)
}

// TestIndexArticle_Upsert_RejectsBlankArticleID is the RED case for
// rag-null-embedding-panic's second defect: the HTTP handler's blank
// article_id guard only protects the HTTP entry point.
func TestIndexArticle_Upsert_RejectsBlankArticleID(t *testing.T) {
	for _, articleID := range []string{"", "   ", "\t\n"} {
		t.Run(fmt.Sprintf("articleID=%q", articleID), func(t *testing.T) {
			mockDocRepo := new(MockRagDocumentRepository)
			mockChunkRepo := new(MockRagChunkRepository)
			mockTxManager := new(MockTransactionManager)
			hasher := domain.NewSourceHashPolicy()
			chunker := domain.NewChunker()

			uc := usecase.NewIndexArticleUsecase(
				mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
			)

			_, err := uc.Upsert(context.Background(), articleID, uuid.New().String(), "Title", "https://example.com", "Body", nil)

			require.ErrorIs(t, err, usecase.ErrBlankArticleID)
			mockDocRepo.AssertNotCalled(t, "GetByArticleID", mock.Anything, mock.Anything)
			mockDocRepo.AssertNotCalled(t, "LockOrCreateDocument", mock.Anything, mock.Anything)
			mockChunkRepo.AssertNotCalled(t, "BulkInsertChunks", mock.Anything, mock.Anything)
		})
	}
}

func TestIndexArticle_Upsert_EmptyUserID_ReturnsError(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	// Blank user_id must fail immediately without loading document
	_, err := uc.Upsert(context.Background(), "art-1", "", "Title", "https://example.com", "Body", nil)
	require.ErrorIs(t, err, usecase.ErrBlankUserID)

	// Whitespace user_id must also fail
	_, err = uc.Upsert(context.Background(), "art-1", "   ", "Title", "https://example.com", "Body", nil)
	require.ErrorIs(t, err, usecase.ErrBlankUserID)
}

func TestIndexArticle_Upsert_BlankUserID_WhenDocumentExistsWithNullOwner_ReturnsError(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	// Even if a legacy document exists in the database with null user_id,
	// an upsert with blank user_id must be rejected with ErrBlankUserID
	_, err := uc.Upsert(context.Background(), "art-legacy", "", "Title", "https://example.com", "Body", nil)
	require.ErrorIs(t, err, usecase.ErrBlankUserID)
	mockDocRepo.AssertNotCalled(t, "GetByArticleID", mock.Anything, mock.Anything)
}

func TestIndexArticle_Upsert_InvalidUserID_ReturnsError(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	_, err := uc.Upsert(context.Background(), "art-1", "not-a-uuid", "Title", "https://example.com", "Body", nil)
	assert.ErrorIs(t, err, usecase.ErrInvalidUserID)
}

func TestIndexArticle_Upsert_OwnerConflict_ReturnsError(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	existingOwner := uuid.New()
	callerUser := uuid.New().String()
	docID := uuid.New()
	verID := uuid.New()

	mockDocRepo.On("GetByArticleID", mock.Anything, "art-1").Return(&domain.RagDocument{
		ID:               docID,
		ArticleID:        "art-1",
		UserID:           &existingOwner,
		CurrentVersionID: &verID,
	}, nil)
	mockDocRepo.On("GetLatestVersion", mock.Anything, docID).Return(&domain.RagDocumentVersion{
		ID: verID,
	}, nil)

	_, err := uc.Upsert(context.Background(), "art-1", callerUser, "Title", "https://example.com", "Body", nil)
	assert.ErrorIs(t, err, usecase.ErrOwnerConflict)
}

func TestIndexArticle_Upsert_UnownedDocument_ClaimsOwner(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	callerUUID := uuid.New()
	callerUser := callerUUID.String()
	docID := uuid.New()
	verID := uuid.New()
	sourceHash := hasher.Compute("Title", "Body")

	// Doc has nil UserID
	mockDocRepo.On("GetByArticleID", mock.Anything, "art-1").Return(&domain.RagDocument{
		ID:               docID,
		ArticleID:        "art-1",
		UserID:           nil,
		CurrentVersionID: &verID,
	}, nil)
	mockDocRepo.On("LockOrCreateDocument", mock.Anything, mock.Anything).Return(&domain.RagDocument{ID: docID, UserID: nil, CurrentVersionID: &verID}, nil)

	mockDocRepo.On("SetDocumentOwner", mock.Anything, docID, callerUUID).Return(nil)

	mockDocRepo.On("GetLatestVersion", mock.Anything, docID).Return(&domain.RagDocumentVersion{
		ID:             verID,
		DocumentID:     docID,
		SourceHash:     sourceHash,
		Title:          "Title",
		URL:            "https://example.com",
		ChunkerVersion: string(chunker.Version()),
	}, nil)

	_, err := uc.Upsert(context.Background(), "art-1", callerUser, "Title", "https://example.com", "Body", nil)
	require.NoError(t, err)
	mockDocRepo.AssertCalled(t, "SetDocumentOwner", mock.Anything, docID, callerUUID)
}

func TestIndexArticle_BackfillOwners_Batch(t *testing.T) {
	mockDocRepo := new(MockRagDocumentRepository)
	mockChunkRepo := new(MockRagChunkRepository)
	mockTxManager := new(MockTransactionManager)
	hasher := domain.NewSourceHashPolicy()
	chunker := domain.NewChunker()

	uc := usecase.NewIndexArticleUsecase(
		mockDocRepo, mockChunkRepo, mockTxManager, hasher, chunker, nil, new(MockDroppedTextRecorder),
	)

	u1 := uuid.New()
	u2 := uuid.New()
	u3 := uuid.New()

	mockDocRepo.On("BackfillOwnerIfNull", mock.Anything, "art-1", u1).Return(true, false, nil)
	mockDocRepo.On("BackfillOwnerIfNull", mock.Anything, "art-2", u2).Return(false, true, nil)
	mockDocRepo.On("BackfillOwnerIfNull", mock.Anything, "art-3", u3).Return(false, false, nil)

	items := []usecase.OwnerBackfillItem{
		{ArticleID: "art-1", UserID: u1.String()},
		{ArticleID: "art-2", UserID: u2.String()},
		{ArticleID: "art-3", UserID: u3.String()},
	}

	res, err := uc.BackfillOwners(context.Background(), items)
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.Updated)
	assert.Equal(t, int64(1), res.AlreadySet)
	assert.Equal(t, int64(1), res.NotFound)
}

func TestNewIndexArticleUsecase_RequiresDroppedTextRecorder(t *testing.T) {
	require.Panics(t, func() {
		usecase.NewIndexArticleUsecase(new(MockRagDocumentRepository), new(MockRagChunkRepository), new(MockTransactionManager),
			domain.NewSourceHashPolicy(), domain.NewChunker(), nil, nil)
	})
}
