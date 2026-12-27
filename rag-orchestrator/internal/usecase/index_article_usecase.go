package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"rag-orchestrator/internal/domain"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
)

type IndexArticleUsecase interface {
	// Upsert indexes a text unless the index holds one that was saved later; a nil savedAt means nobody recorded the time.
	Upsert(ctx context.Context, articleID, userID, title, url, body string, savedAt *time.Time) (UpsertOutcome, error)
	// Delete removes an article (soft delete logic).
	Delete(ctx context.Context, articleID string) error
	// BackfillOwners batch updates document user_id where currently NULL.
	BackfillOwners(ctx context.Context, items []OwnerBackfillItem) (OwnerBackfillResult, error)
}

type UpsertOutcome string

const (
	UpsertIndexed UpsertOutcome = "indexed"
	UpsertDropped UpsertOutcome = "dropped"
)

const (
	DropOlderThanHeld   = "older_than_held"
	DropHeldTimeUnknown = "held_time_unknown"
	DropSaveTimeMissing = "save_time_missing"
	DropNothingToSearch = "no_searchable_text"
)

func DropReasons() []string {
	return []string{DropOlderThanHeld, DropHeldTimeUnknown, DropSaveTimeMissing, DropNothingToSearch}
}

// DroppedTextRecorder is called by Upsert itself, so that no caller can lose a text without a trace.
type DroppedTextRecorder interface {
	RecordDroppedText(ctx context.Context, articleID, reason string, savedAt *time.Time, heldAt time.Time)
}

type OwnerBackfillItem struct {
	ArticleID string `json:"article_id"`
	UserID    string `json:"user_id"`
}

type OwnerBackfillResult struct {
	Updated    int64 `json:"updated"`
	AlreadySet int64 `json:"already_set"`
	NotFound   int64 `json:"not_found"`
}

type indexArticleUsecase struct {
	docRepo   domain.RagDocumentRepository
	chunkRepo domain.RagChunkRepository
	txManager domain.TransactionManager
	hasher    domain.SourceHashPolicy
	chunker   domain.Chunker
	encoder   domain.VectorEncoder
	dropped   DroppedTextRecorder
}

func NewIndexArticleUsecase(
	docRepo domain.RagDocumentRepository,
	chunkRepo domain.RagChunkRepository,
	txManager domain.TransactionManager,
	hasher domain.SourceHashPolicy,
	chunker domain.Chunker,
	encoder domain.VectorEncoder,
	dropped DroppedTextRecorder,
) IndexArticleUsecase {
	if dropped == nil {
		panic("index usecase: DroppedTextRecorder is required")
	}
	return &indexArticleUsecase{
		docRepo:   docRepo,
		chunkRepo: chunkRepo,
		txManager: txManager,
		hasher:    hasher,
		chunker:   chunker,
		encoder:   encoder,
		dropped:   dropped,
	}
}

// ErrBlankArticleID is returned when Upsert is called with an article ID
// that is empty or whitespace-only. rag_documents.article_id is a
// non-nullable but otherwise unconstrained text column, so an empty
// string is a value the DB will happily accept — and dedupe every blank
// caller onto, since it's UNIQUE. Enforced here, not only at the HTTP
// handler, because JobWorker.processBackfillArticle and
// DirectIndexer.IndexArticle also call Upsert directly, bypassing any
// handler-level check.
var (
	ErrBlankArticleID = errors.New("indexArticleUsecase: article_id is required")
	ErrBlankUserID    = errors.New("indexArticleUsecase: user_id is required")
	ErrOwnerConflict  = errors.New("indexArticleUsecase: document owned by another user")
)

type arrivingText struct {
	articleID       string
	owner           uuid.UUID
	title           string
	url             string
	body            string
	sourceHash      string
	chunkerVersion  string
	embedderVersion string
	savedAt         *time.Time
}

type textDecision int

const (
	keepHeld textDecision = iota
	moveHeldTime
	takeArriving
	dropArriving
	dropUnsearchable
)

func (a *arrivingText) sameTextAs(held *domain.RagDocumentVersion) bool {
	return held.SourceHash == a.sourceHash && held.URL == a.url && held.Title == a.title
}

func (a *arrivingText) decide(held *domain.RagDocumentVersion) textDecision {
	switch {
	case held == nil:
		return takeArriving
	case !a.sameTextAs(held):
		if a.savedAt == nil || a.savedAt.Before(held.TextTime()) {
			return dropArriving
		}
		return takeArriving
	// A chunker change invalidates the chunks and an embedder change the vectors, so the save time does not matter.
	case held.ChunkerVersion != a.chunkerVersion || held.EmbedderVersion != a.embedderVersion:
		return takeArriving
	case a.savedAt != nil && a.savedAt.After(held.TextTime()):
		return moveHeldTime
	default:
		return keepHeld
	}
}

func (a *arrivingText) timeInPlaceOf(held *domain.RagDocumentVersion) *time.Time {
	if held == nil || !a.sameTextAs(held) {
		return a.savedAt
	}
	latest := held.TextTime()
	if a.savedAt != nil && a.savedAt.After(latest) {
		latest = *a.savedAt
	}
	return &latest
}

func (a *arrivingText) dropReason(held *domain.RagDocumentVersion) string {
	switch {
	case a.savedAt == nil:
		return DropSaveTimeMissing
	case held.TextSavedAt == nil:
		return DropHeldTimeUnknown
	default:
		return DropOlderThanHeld
	}
}

// Upsert embeds with no transaction open: one held across the 10-60s encoder call hit idle-in-transaction timeouts (25P03).
func (u *indexArticleUsecase) Upsert(ctx context.Context, articleID, userID, title, url, body string, savedAt *time.Time) (UpsertOutcome, error) {
	if strings.TrimSpace(articleID) == "" {
		return "", ErrBlankArticleID
	}

	if strings.TrimSpace(userID) == "" {
		return "", ErrBlankUserID
	}
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return "", ErrInvalidUserID
	}

	text := &arrivingText{
		articleID:      articleID,
		owner:          parsedUserID,
		title:          title,
		url:            url,
		body:           body,
		sourceHash:     u.hasher.Compute(title, body),
		chunkerVersion: string(u.chunker.Version()),
	}
	if u.encoder != nil {
		text.embedderVersion = u.encoder.Version()
	}
	if savedAt != nil {
		// PostgreSQL stores microseconds, so a finer time would look later than its own stored copy.
		stored := savedAt.Truncate(time.Microsecond)
		text.savedAt = &stored
	}

	doc, held, err := u.loadCurrent(ctx, articleID)
	if err != nil {
		return "", err
	}
	if doc != nil && doc.UserID != nil && *doc.UserID != parsedUserID {
		return "", ErrOwnerConflict
	}

	next := text.decide(held)
	settled := doc != nil && doc.UserID != nil && (next == keepHeld || next == dropArriving)
	var entry *indexEntry
	for !settled {
		if next == takeArriving {
			if entry, err = u.prepare(ctx, text); err != nil {
				return "", err
			}
		}
		if next, held, err = u.write(ctx, text, entry); err != nil {
			return "", err
		}
		// Without an entry, another text took the place of the unchanged one before the lock, so this one needs embedding after all.
		settled = next != takeArriving || entry != nil
	}

	var reason string
	switch next {
	case dropArriving:
		reason = text.dropReason(held)
	case dropUnsearchable:
		reason = DropNothingToSearch
	default:
		return UpsertIndexed, nil
	}
	u.dropped.RecordDroppedText(ctx, articleID, reason, text.savedAt, held.TextTime())
	return UpsertDropped, nil
}

type indexEntry struct {
	versionID uuid.UUID
	createdAt time.Time
	chunks    []domain.Chunk
	ragChunks []domain.RagChunk
}

func (u *indexArticleUsecase) prepare(ctx context.Context, text *arrivingText) (*indexEntry, error) {
	chunks, err := u.chunker.Chunk(text.body)
	if err != nil {
		return nil, fmt.Errorf("failed to chunk body: %w", err)
	}

	entry := &indexEntry{versionID: uuid.New(), createdAt: time.Now(), chunks: chunks}
	contents := make([]string, 0, len(chunks))
	for _, c := range chunks {
		entry.ragChunks = append(entry.ragChunks, domain.RagChunk{
			ID:        uuid.New(),
			VersionID: entry.versionID,
			Ordinal:   c.Ordinal,
			Content:   c.Content,
			CreatedAt: entry.createdAt,
		})
		contents = append(contents, c.Content)
	}
	if u.encoder == nil || len(contents) == 0 {
		return entry, nil
	}

	embeddings, err := u.encoder.Encode(ctx, contents)
	if err != nil {
		return nil, fmt.Errorf("failed to encode chunks: %w", err)
	}
	// A short slice without an error is a silent encoder failure, and would store chunks without embeddings.
	if len(embeddings) != len(contents) {
		return nil, fmt.Errorf("embeddings count mismatch: got %d, want %d", len(embeddings), len(contents))
	}
	for i := range embeddings {
		// A wrong model behind the embedder URL would otherwise surface as a raw pgvector error inside the write transaction.
		if len(embeddings[i]) != domain.EmbeddingDimension {
			return nil, fmt.Errorf("embedding dimension mismatch from embedder %q: got %d, want %d",
				text.embedderVersion, len(embeddings[i]), domain.EmbeddingDimension)
		}
		entry.ragChunks[i].Embedding = pgvector.NewVector(embeddings[i])
	}
	return entry, nil
}

// write decides again under the lock of the document row; it stores nothing when the text must be taken but entry is nil.
func (u *indexArticleUsecase) write(ctx context.Context, text *arrivingText, entry *indexEntry) (next textDecision, held *domain.RagDocumentVersion, err error) {
	err = u.txManager.RunInTx(ctx, func(ctx context.Context) error {
		now := time.Now()
		doc, err := u.docRepo.LockOrCreateDocument(ctx, &domain.RagDocument{
			ID:        uuid.New(),
			ArticleID: text.articleID,
			UserID:    &text.owner,
			CreatedAt: now,
			UpdatedAt: now,
		})
		if err != nil {
			return fmt.Errorf("failed to lock document: %w", err)
		}
		if doc.UserID == nil {
			if err := u.docRepo.SetDocumentOwner(ctx, doc.ID, text.owner); err != nil {
				return fmt.Errorf("failed to set document owner: %w", err)
			}
		} else if *doc.UserID != text.owner {
			return ErrOwnerConflict
		}

		if held, err = u.heldVersion(ctx, doc); err != nil {
			return err
		}
		next = text.decide(held)
		switch {
		case next == moveHeldTime:
			if err := u.docRepo.SetTextSavedAt(ctx, held.ID, *text.savedAt); err != nil {
				return fmt.Errorf("failed to move the save time: %w", err)
			}
		case next == takeArriving && entry != nil:
			// A text without chunks would take an article out of the search that can be found today.
			if held != nil && len(entry.chunks) == 0 {
				searchable, err := u.chunkRepo.GetChunksByVersionID(ctx, held.ID)
				if err != nil {
					return fmt.Errorf("failed to fetch held chunks: %w", err)
				}
				if len(searchable) > 0 {
					next = dropUnsearchable
					return nil
				}
			}
			return u.replace(ctx, doc, held, text, entry)
		}
		return nil
	})
	return next, held, err
}

func (u *indexArticleUsecase) replace(ctx context.Context, doc *domain.RagDocument, held *domain.RagDocumentVersion, text *arrivingText, entry *indexEntry) error {
	newVer := &domain.RagDocumentVersion{
		ID:              entry.versionID,
		DocumentID:      doc.ID,
		VersionNumber:   1,
		Title:           text.title,
		URL:             text.url,
		SourceHash:      text.sourceHash,
		ChunkerVersion:  text.chunkerVersion,
		EmbedderVersion: text.embedderVersion,
		CreatedAt:       entry.createdAt,
		TextSavedAt:     text.timeInPlaceOf(held),
	}
	if held != nil {
		newVer.VersionNumber = held.VersionNumber + 1
	}
	if err := u.docRepo.CreateVersion(ctx, newVer); err != nil {
		return fmt.Errorf("failed to create version: %w", err)
	}

	if err := u.chunkRepo.BulkInsertChunks(ctx, entry.ragChunks); err != nil {
		return fmt.Errorf("failed to insert chunks: %w", err)
	}

	chunkEvents, err := u.chunkEvents(ctx, held, entry)
	if err != nil {
		return err
	}
	if err := u.chunkRepo.InsertEvents(ctx, chunkEvents); err != nil {
		return fmt.Errorf("failed to insert events: %w", err)
	}

	if err := u.docRepo.UpdateCurrentVersion(ctx, doc.ID, entry.versionID); err != nil {
		return fmt.Errorf("failed to update current version: %w", err)
	}

	if held != nil {
		if err := u.docRepo.DeleteObsoleteVersions(ctx, doc.ID, entry.versionID); err != nil {
			return fmt.Errorf("failed to delete obsolete versions: %w", err)
		}
	}
	return nil
}

func (u *indexArticleUsecase) chunkEvents(ctx context.Context, held *domain.RagDocumentVersion, entry *indexEntry) ([]domain.RagChunkEvent, error) {
	var chunkEvents []domain.RagChunkEvent

	if held == nil {
		for _, rc := range entry.ragChunks {
			chunkEvents = append(chunkEvents, domain.RagChunkEvent{
				ID:        uuid.New(),
				VersionID: entry.versionID,
				ChunkID:   chunkIDPtr(rc.ID),
				Ordinal:   rc.Ordinal,
				EventType: "added",
				CreatedAt: entry.createdAt,
			})
		}
		return chunkEvents, nil
	}

	oldRagChunks, err := u.chunkRepo.GetChunksByVersionID(ctx, held.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch old chunks: %w", err)
	}

	var oldChunks []domain.Chunk
	oldChunkMap := make(map[int]uuid.UUID) // Ordinal -> ID
	for _, rc := range oldRagChunks {
		oldChunks = append(oldChunks, domain.Chunk{
			Ordinal: rc.Ordinal,
			Content: rc.Content,
			Hash:    computeHash(rc.Content),
		})
		oldChunkMap[rc.Ordinal] = rc.ID
	}

	ordinalToIdx := make(map[int]int, len(entry.ragChunks))
	for i, rc := range entry.ragChunks {
		ordinalToIdx[rc.Ordinal] = i
	}

	for _, de := range domain.DiffChunks(oldChunks, entry.chunks) {
		rce := domain.RagChunkEvent{
			ID:        uuid.New(),
			VersionID: entry.versionID,
			CreatedAt: entry.createdAt,
			EventType: string(de.Type),
		}

		switch de.Type {
		case domain.ChunkEventAdded, domain.ChunkEventUpdated, domain.ChunkEventUnchanged:
			idx, ok := ordinalToIdx[de.NewChunk.Ordinal]
			if !ok {
				// Ordinal may be non-contiguous; skip rather than panic on slice index.
				continue
			}
			rce.ChunkID = chunkIDPtr(entry.ragChunks[idx].ID)
			rce.Ordinal = de.NewChunk.Ordinal
		case domain.ChunkEventDeleted:
			if oldID, ok := oldChunkMap[de.OldChunk.Ordinal]; ok {
				rce.ChunkID = chunkIDPtr(oldID)
			}
			rce.Ordinal = de.OldChunk.Ordinal
		}

		chunkEvents = append(chunkEvents, rce)
	}
	return chunkEvents, nil
}

func (u *indexArticleUsecase) Delete(ctx context.Context, articleID string) error {
	return u.txManager.RunInTx(ctx, func(ctx context.Context) error {
		doc, err := u.docRepo.GetByArticleID(ctx, articleID)
		if err != nil {
			return fmt.Errorf("failed to get document: %w", err)
		}
		if doc == nil || doc.CurrentVersionID == nil {
			return nil // Already checked/deleted or not found
		}

		latestVer, err := u.docRepo.GetLatestVersion(ctx, doc.ID)
		if err != nil {
			return fmt.Errorf("failed to get latest version: %w", err)
		}
		// Idempotent: already tombstoned — do not stack empty tombstone versions.
		if latestVer != nil && latestVer.ChunkerVersion == "tombstone" {
			return nil
		}

		oldRagChunks, err := u.chunkRepo.GetChunksByVersionID(ctx, latestVer.ID)
		if err != nil {
			return fmt.Errorf("failed to fetch old chunks: %w", err)
		}

		now := time.Now()
		newVersionID := uuid.New()

		// Create Tombstone Version (version with empty hash/content)
		newVer := &domain.RagDocumentVersion{
			ID:              newVersionID,
			DocumentID:      doc.ID,
			VersionNumber:   latestVer.VersionNumber + 1,
			SourceHash:      "", // Empty denotes deleted? Or specific value.
			ChunkerVersion:  "tombstone",
			EmbedderVersion: "tombstone",
			CreatedAt:       now,
		}
		if err := u.docRepo.CreateVersion(ctx, newVer); err != nil {
			return fmt.Errorf("failed to create tombstone version: %w", err)
		}

		// Create 'deleted' events for all old chunks
		var events []domain.RagChunkEvent
		for _, rc := range oldRagChunks {
			events = append(events, domain.RagChunkEvent{
				ID:        uuid.New(),
				VersionID: newVersionID,
				ChunkID:   chunkIDPtr(rc.ID),
				Ordinal:   rc.Ordinal,
				EventType: "deleted",
				CreatedAt: now,
			})
		}

		if err := u.chunkRepo.InsertEvents(ctx, events); err != nil {
			return fmt.Errorf("failed to insert delete events: %w", err)
		}

		// Update current version
		if err := u.docRepo.UpdateCurrentVersion(ctx, doc.ID, newVersionID); err != nil {
			return fmt.Errorf("failed to update current version: %w", err)
		}

		if err := u.docRepo.DeleteObsoleteVersions(ctx, doc.ID, newVersionID); err != nil {
			return fmt.Errorf("failed to delete obsolete versions: %w", err)
		}

		return nil
	})
}

func (u *indexArticleUsecase) loadCurrent(ctx context.Context, articleID string) (*domain.RagDocument, *domain.RagDocumentVersion, error) {
	doc, err := u.docRepo.GetByArticleID(ctx, articleID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get document: %w", err)
	}
	if doc == nil {
		return nil, nil, nil
	}
	held, err := u.heldVersion(ctx, doc)
	return doc, held, err
}

func (u *indexArticleUsecase) heldVersion(ctx context.Context, doc *domain.RagDocument) (*domain.RagDocumentVersion, error) {
	if doc.CurrentVersionID == nil {
		return nil, nil
	}
	held, err := u.docRepo.GetLatestVersion(ctx, doc.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get latest version: %w", err)
	}
	return held, nil
}

// Helper to get pointer to UUID
func chunkIDPtr(id uuid.UUID) *uuid.UUID {
	return &id
}

func computeHash(content string) string {
	hashBytes := sha256.Sum256([]byte(content))
	return hex.EncodeToString(hashBytes[:])
}

// BackfillOwners sets user_id for a batch of articles if user_id is currently NULL.
// Idempotent operation: returning updated, already_set, and not_found counts.
func (u *indexArticleUsecase) BackfillOwners(ctx context.Context, items []OwnerBackfillItem) (OwnerBackfillResult, error) {
	var result OwnerBackfillResult
	for _, item := range items {
		if strings.TrimSpace(item.ArticleID) == "" {
			return result, fmt.Errorf("%w: missing article_id in backfill item", ErrBlankArticleID)
		}
		if strings.TrimSpace(item.UserID) == "" {
			return result, fmt.Errorf("%w: missing user_id in backfill item", ErrBlankUserID)
		}
		parsedUserID, err := uuid.Parse(strings.TrimSpace(item.UserID))
		if err != nil {
			return result, fmt.Errorf("%w: invalid user_id %q for article %s: %w", ErrInvalidUserID, item.UserID, item.ArticleID, err)
		}

		updated, alreadySet, err := u.docRepo.BackfillOwnerIfNull(ctx, item.ArticleID, parsedUserID)
		if err != nil {
			return result, fmt.Errorf("failed to backfill owner for article %s: %w", item.ArticleID, err)
		}
		if updated {
			result.Updated++
		} else if alreadySet {
			result.AlreadySet++
		} else {
			result.NotFound++
		}
	}
	return result, nil
}
